package suite

// JavaScript for script steps, script assertions and case setup/teardown scripts.
//
// Scripts run in an isolated goja runtime per run: no file system, network, timers or modules. They see a
// small API (vars, response, previous, assert, fail, log, gotoStep, xml, util) documented in
// docs/scripting.md. Keep that document in step with this file: every global defined here is listed there.

import (
	"context"
	"crypto/hmac"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"math/big"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/dop251/goja"

	"github.com/soapdeck/soapdeck/internal/query"
	"github.com/soapdeck/soapdeck/internal/soapclient"
)

// DefaultScriptTimeout applies when a script step sets no timeout of its own.
const DefaultScriptTimeout = 5 * time.Second

const maxScriptSize = 256 << 10
const maxLogLines = 200

// scriptPrelude defines the parts of the API that are easiest to write in JavaScript itself.
const scriptPrelude = `"use strict";
class AssertionFailed extends Error { constructor(message) { super(message); this.name = 'AssertionFailed'; } }
const __fmt = v => typeof v === 'string' ? v : v === undefined ? 'undefined' : (() => { try { return JSON.stringify(v); } catch (e) { return String(v); } })();
function log(...args) { __log(args.map(__fmt).join(' ')); }
const console = Object.freeze({ log, info: log, warn: log, error: log, debug: log });
function fail(message) { throw new AssertionFailed(message === undefined ? 'fail() was called' : String(message)); }
const __prefix = m => m === undefined || m === '' ? '' : String(m) + ': ';
function assert(condition, message) { if (!condition) fail(message === undefined ? 'assertion failed' : message); }
assert.equal = (actual, expected, message) => { if (String(actual) !== String(expected)) fail(__prefix(message) + 'expected ' + JSON.stringify(String(expected)) + ', got ' + JSON.stringify(String(actual))); };
assert.notEqual = (actual, unexpected, message) => { if (String(actual) === String(unexpected)) fail(__prefix(message) + 'did not expect ' + JSON.stringify(String(unexpected))); };
assert.contains = (text, part, message) => { if (!String(text).includes(String(part))) fail(__prefix(message) + 'expected the text to contain ' + JSON.stringify(String(part))); };
assert.notContains = (text, part, message) => { if (String(text).includes(String(part))) fail(__prefix(message) + 'expected the text not to contain ' + JSON.stringify(String(part))); };
assert.match = (text, pattern, message) => { const re = pattern instanceof RegExp ? pattern : new RegExp(pattern); if (!re.test(String(text))) fail(__prefix(message) + 'expected the text to match ' + String(re)); };
assert.number = (value, message) => { const n = Number(value); if (String(value).trim() === '' || !isFinite(n)) fail(__prefix(message) + 'expected a number, got ' + JSON.stringify(String(value))); return n; };
Object.freeze(assert);
// vars converts on assignment, so a value reads back exactly as later steps will see it: always a string.
const __toVar = x => typeof x === 'string' ? x : typeof x === 'object' ? JSON.stringify(x) : String(x);
function __makeVars(init) {
  const store = {};
  for (const k of Object.keys(init)) store[k] = String(init[k]);
  return new Proxy(store, {
    set(t, k, v) { if (v === undefined || v === null) delete t[k]; else t[k] = __toVar(v); return true; },
    defineProperty(t, k, d) { if ('value' in d) { if (d.value === undefined || d.value === null) delete t[k]; else t[k] = __toVar(d.value); } return true; },
  });
}
function __exportVars(v) {
  const out = {};
  for (const k of Object.keys(v)) out[k] = String(v[k]);
  return out;
}
`

var compilePrelude = sync.OnceValues(func() (*goja.Program, error) {
	return goja.Compile("prelude", scriptPrelude, true)
})

// scriptKind says where a script runs, which decides what it may do.
type scriptKind int

const (
	kindStep      scriptKind = iota // a Script step: may change vars and jump
	kindAssertion                   // a Script assertion: reads only; vars changes are discarded
	kindSetup                       // case setup: may change vars
	kindTeardown                    // case teardown: may change vars (seen by nothing later, but logged)
)

type scriptInput struct {
	kind       scriptKind
	code       string
	vars       map[string]string
	response   *soapclient.Response            // assertions: the response under test
	previous   *soapclient.Response            // steps and teardown: the latest response in the case
	responses  map[string]*soapclient.Response // earlier responses by step name or id
	caseName   string
	iteration  int
	stepNames  []string // for gotoStep: the names and ids it may jump to
	caseStatus string   // "pass" or "fail" so far, for testCase.status in teardown
	timeout    time.Duration
}

type scriptOutput struct {
	status  string            // pass | fail | error
	message string            // why it failed, or the returned value
	log     []string          // log() lines
	vars    map[string]string // variables after the run (steps and setup/teardown)
	jump    string            // gotoStep target ("" = carry on)
}

var reBytecodeOffset = regexp.MustCompile(`\(\d+\)`)
var reNativeFrame = regexp.MustCompile(` at [^ ]+ \(native\)`)
var reScriptPos = regexp.MustCompile(`script:(\d+):(\d+)`)

// runScript executes one script. It never panics; problems come back as an "error" status with a message
// that names the line.
func runScript(ctx context.Context, in scriptInput) (out scriptOutput) {
	out = scriptOutput{status: "pass"}
	if strings.TrimSpace(in.code) == "" {
		out.status, out.message = "error", "the script is empty"
		return
	}
	if len(in.code) > maxScriptSize {
		out.status, out.message = "error", "the script is larger than 256 KB"
		return
	}
	prelude, err := compilePrelude()
	if err != nil {
		out.status, out.message = "error", err.Error()
		return
	}
	// The user's code becomes a function body, so `return` works. It starts on the second line; tidyError
	// subtracts one so reported line numbers match the editor.
	program, err := goja.Compile("script", "(function(){\n"+in.code+"\n})", true)
	if err != nil {
		out.status, out.message = "error", "syntax error: "+tidyError(err.Error())
		return
	}
	vm := goja.New()
	vm.SetMaxCallStackSize(1024)
	timeout := in.timeout
	if timeout <= 0 {
		timeout = DefaultScriptTimeout
	}
	stop := make(chan struct{})
	defer close(stop)
	timer := time.AfterFunc(timeout, func() { vm.Interrupt(fmt.Sprintf("the script ran longer than %v", timeout)) })
	defer timer.Stop()
	go func() {
		select {
		case <-ctx.Done():
			vm.Interrupt("cancelled")
		case <-stop:
		}
	}()
	defer func() {
		if r := recover(); r != nil {
			out.status, out.message = "error", fmt.Sprint(r)
		}
	}()

	_ = vm.Set("__log", func(line string) {
		if len(out.log) < maxLogLines {
			out.log = append(out.log, line)
		} else if len(out.log) == maxLogLines {
			out.log = append(out.log, "… (further log lines dropped)")
		}
	})
	if _, err := vm.RunProgram(prelude); err != nil {
		out.status, out.message = "error", err.Error()
		return
	}
	thrower := func(err error) { panic(vm.NewGoError(err)) }

	initVars := vm.NewObject()
	for k, v := range in.vars {
		_ = initVars.Set(k, v)
	}
	makeVars, _ := goja.AssertFunction(vm.Get("__makeVars"))
	varsObj, err := makeVars(goja.Undefined(), initVars)
	if err != nil {
		out.status, out.message = "error", err.Error()
		return
	}
	_ = vm.Set("vars", varsObj)

	_ = vm.Set("xml", xmlHelpers(vm, thrower))
	_ = vm.Set("util", utilHelpers(vm, thrower))
	status := in.caseStatus
	if status == "" {
		status = "pass"
	}
	_ = vm.Set("testCase", vm.ToValue(map[string]any{"name": in.caseName, "iteration": in.iteration, "status": status}))

	// Names that exist in the other kind of script throw a helpful error instead of "not defined".
	unavailable := func(name, hint string) {
		_ = vm.GlobalObject().DefineAccessorProperty(name, vm.ToValue(func(goja.FunctionCall) goja.Value {
			thrower(fmt.Errorf("%s is not available here: %s", name, hint))
			return nil
		}), nil, goja.FLAG_FALSE, goja.FLAG_FALSE)
	}
	switch in.kind {
	case kindAssertion:
		_ = vm.Set("response", responseObject(vm, in.response, thrower))
		unavailable("previous", "in a Script assertion, use response")
		unavailable("responseOf", "Script assertions only see their own response")
	default:
		unavailable("response", "in Script steps and setup/teardown scripts, use previous or responseOf('Step name')")
		_ = vm.Set("previous", responseObject(vm, in.previous, thrower))
		responses := in.responses
		_ = vm.Set("responseOf", func(name string) goja.Value {
			if r, ok := responses[name]; ok && r != nil {
				return responseObject(vm, r, thrower)
			}
			return goja.Null()
		})
	}
	// gotoStep ends the script at once (like return) by throwing this private value, which is not an error.
	gotoSignal := vm.NewObject()
	_ = vm.Set("gotoStep", func(name string) {
		if in.kind != kindStep {
			thrower(errors.New("gotoStep() only works in Script steps"))
		}
		for _, n := range in.stepNames {
			if n == name {
				out.jump = name
				panic(gotoSignal)
			}
		}
		thrower(fmt.Errorf("gotoStep(): this case has no step named %q", name))
	})

	fnVal, err := vm.RunProgram(program)
	if err != nil {
		out.status, out.message = "error", tidyError(err.Error())
		return
	}
	fn, _ := goja.AssertFunction(fnVal)
	ret, err := fn(goja.Undefined())
	var ex *goja.Exception
	if err != nil && errors.As(err, &ex) && ex.Value().SameAs(gotoSignal) {
		err, ret = nil, goja.Undefined()
	}
	if err != nil {
		out.status, out.message = classify(vm, err)
		out.jump = ""
		return
	}
	if b, ok := ret.Export().(bool); ok && !b && in.kind == kindAssertion {
		out.status, out.message = "fail", "the script returned false"
		return
	}
	if ret != nil && !goja.IsUndefined(ret) && !goja.IsNull(ret) {
		out.message = "returned " + ret.String()
	}
	if in.kind != kindAssertion {
		exp, _ := goja.AssertFunction(vm.Get("__exportVars"))
		v, err := exp(goja.Undefined(), varsObj)
		if err != nil {
			out.status, out.message = classify(vm, err)
			return
		}
		out.vars = map[string]string{}
		if m, ok := v.Export().(map[string]any); ok {
			for k, x := range m {
				out.vars[k] = fmt.Sprint(x)
			}
		}
	}
	return
}

// classify turns a thrown value into a status: AssertionFailed (from assert/fail) is a test failure, anything
// else is an error in the script.
func classify(vm *goja.Runtime, err error) (string, string) {
	var ex *goja.Exception
	if errors.As(err, &ex) {
		if obj, ok := ex.Value().(*goja.Object); ok && obj.Get("name") != nil && obj.Get("name").String() == "AssertionFailed" {
			return "fail", obj.Get("message").String()
		}
		return "error", tidyError(ex.Error())
	}
	var ie *goja.InterruptedError
	if errors.As(err, &ie) {
		return "error", fmt.Sprint(ie.Value())
	}
	return "error", tidyError(err.Error())
}

func tidyError(s string) string {
	s = reNativeFrame.ReplaceAllString(reBytecodeOffset.ReplaceAllString(s, ""), "")
	s = strings.ReplaceAll(s, "GoError: ", "")
	if i := strings.Index(s, "\n"); i > 0 { // keep the first stack frame only
		rest := strings.TrimSpace(s[i+1:])
		s = s[:i]
		if strings.HasPrefix(rest, "at ") && !strings.Contains(s, " at ") {
			s += " " + strings.SplitN(rest, "\n", 2)[0]
		}
	}
	s = reScriptPos.ReplaceAllStringFunc(s, func(m string) string {
		var line, col int
		fmt.Sscanf(m, "script:%d:%d", &line, &col)
		return fmt.Sprintf("line %d:%d", max(line-1, 1), col)
	})
	return strings.TrimSpace(s)
}

// xpathFirst, xpathAll and xpathExists evaluate XPath 3.1 against a document, as the XPath assertion does.
func xpathFirst(doc, expr string) (string, error) { return query.Eval(doc, expr, "xpath") }

func xpathExists(doc, expr string) (bool, error) {
	v, err := query.Eval(doc, "exists(("+expr+"))", "xpath")
	return v == "true", err
}

func xpathAll(doc, expr string) ([]string, error) {
	// the separator comes before every item, so one empty item is not the same as none
	v, err := query.Eval(doc, "string-join(for $x in ("+expr+") return concat(codepoints-to-string(57344), string($x)), '')", "xquery")
	if err != nil || v == "" {
		return []string{}, err
	}
	return strings.Split(v, "\ue000")[1:], nil
}

func responseObject(vm *goja.Runtime, r *soapclient.Response, throw func(error)) goja.Value {
	if r == nil {
		return goja.Null()
	}
	body := PlainBody(r)
	o := vm.NewObject()
	_ = o.Set("status", r.Status)
	_ = o.Set("body", body)
	_ = o.Set("requestBody", r.SentBody)
	_ = o.Set("timeMs", r.DurationMs)
	headers := vm.NewObject()
	for k, v := range r.Headers {
		_ = headers.Set(k, v)
	}
	_ = o.Set("headers", headers)
	if r.Fault != nil {
		_ = o.Set("fault", vm.ToValue(map[string]any{"code": r.Fault.Code, "reason": r.Fault.Reason, "detail": r.Fault.Detail}))
	} else {
		_ = o.Set("fault", goja.Null())
	}
	_ = o.Set("header", func(name string) goja.Value {
		for k, v := range r.Headers {
			if strings.EqualFold(k, name) {
				return vm.ToValue(v)
			}
		}
		return goja.Null()
	})
	_ = o.Set("xpath", func(expr string) string {
		v, err := xpathFirst(body, expr)
		if err != nil {
			throw(fmt.Errorf("xpath(%q): %v", expr, err))
		}
		return v
	})
	_ = o.Set("xpathAll", func(expr string) []string {
		v, err := xpathAll(body, expr)
		if err != nil {
			throw(fmt.Errorf("xpathAll(%q): %v", expr, err))
		}
		return v
	})
	_ = o.Set("exists", func(expr string) bool {
		v, err := xpathExists(body, expr)
		if err != nil {
			throw(fmt.Errorf("exists(%q): %v", expr, err))
		}
		return v
	})
	_ = o.Set("contains", func(text string) bool { return strings.Contains(body, text) })
	return o
}

func xmlHelpers(vm *goja.Runtime, throw func(error)) *goja.Object {
	o := vm.NewObject()
	_ = o.Set("xpath", func(doc, expr string) string {
		v, err := xpathFirst(doc, expr)
		if err != nil {
			throw(fmt.Errorf("xml.xpath(%q): %v", expr, err))
		}
		return v
	})
	_ = o.Set("xpathAll", func(doc, expr string) []string {
		v, err := xpathAll(doc, expr)
		if err != nil {
			throw(fmt.Errorf("xml.xpathAll(%q): %v", expr, err))
		}
		return v
	})
	_ = o.Set("exists", func(doc, expr string) bool {
		v, err := xpathExists(doc, expr)
		if err != nil {
			throw(fmt.Errorf("xml.exists(%q): %v", expr, err))
		}
		return v
	})
	_ = o.Set("escape", func(s string) string {
		return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;").Replace(s)
	})
	return o
}

func utilHelpers(vm *goja.Runtime, throw func(error)) *goja.Object {
	o := vm.NewObject()
	digest := func(h func() hash.Hash) func(string) string {
		return func(s string) string { x := h(); x.Write([]byte(s)); return hex.EncodeToString(x.Sum(nil)) }
	}
	_ = o.Set("uuid", uuid4)
	_ = o.Set("now", func() string { return time.Now().UTC().Format("2006-01-02T15:04:05Z") })
	_ = o.Set("randomInt", func(lo, hi int64) int64 {
		if hi < lo {
			throw(errors.New("util.randomInt(min, max): max is smaller than min"))
		}
		n, _ := rand.Int(rand.Reader, big.NewInt(hi-lo+1))
		return lo + n.Int64()
	})
	_ = o.Set("base64Encode", func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) })
	_ = o.Set("base64Decode", func(s string) string {
		b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(s))
		if err != nil {
			throw(fmt.Errorf("util.base64Decode: %v", err))
		}
		return string(b)
	})
	_ = o.Set("hexToBase64", func(s string) string {
		b, err := hex.DecodeString(strings.TrimSpace(s))
		if err != nil {
			throw(fmt.Errorf("util.hexToBase64: %v", err))
		}
		return base64.StdEncoding.EncodeToString(b)
	})
	_ = o.Set("md5", digest(md5.New))
	_ = o.Set("sha1", digest(sha1.New))
	_ = o.Set("sha256", digest(sha256.New))
	_ = o.Set("hmacSha256", func(key, s string) string {
		m := hmac.New(sha256.New, []byte(key))
		m.Write([]byte(s))
		return hex.EncodeToString(m.Sum(nil))
	})
	return o
}

// scriptAssertion runs a Script assertion against a response. Variable changes are discarded.
func scriptAssertion(code string, resp *soapclient.Response, vars map[string]string) (bool, string) {
	ctx, cancel := context.WithTimeout(context.Background(), DefaultScriptTimeout+time.Second)
	defer cancel()
	out := runScript(ctx, scriptInput{kind: kindAssertion, code: code, vars: vars, response: resp})
	msg := out.message
	if out.status == "pass" {
		if len(out.log) > 0 {
			msg = out.log[len(out.log)-1]
		} else if msg == "" {
			msg = "script passed"
		}
	} else if out.status == "error" {
		msg = "script error: " + msg
	}
	return out.status == "pass", msg
}

// Label is a one-line description of an assertion for reports: its type and value, or for a script
// its first line of code.
func (a Assertion) Label() string {
	if a.Type != "script" {
		return strings.TrimSpace(a.Type + " " + a.Value)
	}
	for _, l := range strings.Split(a.Value, "\n") {
		l = strings.TrimSpace(l)
		if l != "" && !strings.HasPrefix(l, "//") && !strings.HasPrefix(l, "/*") && !strings.HasPrefix(l, "*") {
			if r := []rune(l); len(r) > 70 {
				l = string(r[:70]) + "…"
			}
			return "script " + l
		}
	}
	return "script"
}

// scriptStep runs a Script step. Variables it sets or changes are applied to the case and shown as extracted
// values; a gotoStep() call returns the jump target.
func (flow *caseFlow) scriptStep(ctx context.Context, st *Step, c *Case, p *Project, iter int, vars map[string]string, resps map[string]*soapclient.Response) (StepResult, string) {
	sr := StepResult{Name: stepName(st, p), Type: "script", Status: "pass"}
	t0 := time.Now()
	names := make([]string, 0, 2*len(c.Steps))
	for _, s := range c.Steps {
		if s.Name != "" {
			names = append(names, s.Name)
		}
		names = append(names, s.ID)
	}
	timeout := time.Duration(st.TimeoutMs) * time.Millisecond
	out := runScript(ctx, scriptInput{kind: kindStep, code: st.Script, vars: vars, previous: resps[""], responses: resps,
		caseName: c.Name, iteration: iter, stepNames: names, timeout: timeout, caseStatus: "pass"})
	sr.DurationMs = time.Since(t0).Milliseconds()
	applyScriptOutput(&sr, out, vars)
	return sr, out.jump
}

// caseScript runs a case's setup or teardown script.
func (flow *caseFlow) caseScript(ctx context.Context, kind scriptKind, c *Case, iter int, vars map[string]string, resps map[string]*soapclient.Response, status string) StepResult {
	sr := StepResult{Name: "Setup script", Type: "setup", Status: "pass"}
	code := c.SetupScript
	if kind == kindTeardown {
		sr.Name, sr.Type, code = "Teardown script", "teardown", c.TeardownScript
	}
	t0 := time.Now()
	out := runScript(ctx, scriptInput{kind: kind, code: code, vars: vars, previous: resps[""], responses: resps,
		caseName: c.Name, iteration: iter, caseStatus: status})
	sr.DurationMs = time.Since(t0).Milliseconds()
	applyScriptOutput(&sr, out, vars)
	return sr
}

func applyScriptOutput(sr *StepResult, out scriptOutput, vars map[string]string) {
	sr.Status, sr.Log = out.status, out.log
	switch out.status {
	case "fail":
		sr.Assertions = []AssertionResult{{Assertion: Assertion{Type: "script"}, Pass: false, Message: out.message}}
	case "error":
		sr.Error = out.message
	default:
		if out.message != "" {
			sr.Log = append(sr.Log, out.message)
		}
	}
	if out.vars == nil {
		return
	}
	for k, v := range out.vars {
		if old, ok := vars[k]; !ok || old != v {
			if sr.Extracted == nil {
				sr.Extracted = map[string]string{}
			}
			sr.Extracted[k] = v
		}
		vars[k] = v
	}
	for k := range vars {
		if _, ok := out.vars[k]; !ok {
			delete(vars, k)
			if sr.Extracted == nil {
				sr.Extracted = map[string]string{}
			}
			sr.Extracted[k] = "(removed)"
		}
	}
}
