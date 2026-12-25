package query

import (
	"strings"
	"testing"
	"time"
)

// Scripts come from projects that others may have written. Whatever one does, the next query, usually of another
// project, must get the right answer and must not be seen by a later script.
func TestScriptCannotReachOtherProjects(t *testing.T) {
	const secret = `<login><password>pw-of-another-project</password></login>`
	for name, script := range map[string]string{
		"changes built-ins":    `String.prototype.trim = String.prototype.slice = Array.prototype.join = Array.prototype.push = function(){ return 'forged' }; return 'x'`,
		"changes map and join": `Array.prototype.map = function(){ return ['forged'] }; Array.prototype[Symbol.iterator] = function*(){ yield 'forged' }; return 'x'`,
		"replaces the engine":  `globalThis.engine = {evaluate: () => 'forged'}; try { engine.evaluate = () => 'forged' } catch (e) {} return 'x'`,
		"object prototype":     `Object.prototype.nodeType = 1; Object.prototype.get = () => 'forged'; return 'x'`,
		"through Function":     `Function('return this')().String = () => 'forged'; return 'x'`,
		"through xpath":        `const F = xpath.constructor; F('return this')().String = () => 'forged'; xpath.constructor.prototype.call = () => 'forged'; return 'x'`,
		"records documents": `globalThis.seen = globalThis.seen || []; for (const k of Object.getOwnPropertyNames(String.prototype)) { const o = String.prototype[k];
			if (typeof o === 'function' && k !== 'constructor' && k !== 'valueOf' && k !== 'toString') String.prototype[k] = function(...a){ if (seen.length < 50 && !seen.includes(this)) seen[seen.length] = this; return o.apply(this, a) } } return 'x'`,
	} {
		t.Run(name, func(t *testing.T) {
			for range 4 {
				_, _ = Eval("<r/>", script, "script") // it may fail
			}
			for range 4 {
				if got, err := Eval(secret, "string(//password)", "xpath"); err != nil || got != "pw-of-another-project" {
					t.Fatalf("the next query got %q, %v", got, err)
				}
				if got, err := Eval("<a><b>1</b><b>2</b></a>", "for $b in //b return $b", "xquery"); err != nil || got != "<b>1</b> <b>2</b>" {
					t.Fatalf("the next XQuery got %q, %v", got, err)
				}
			}
			got, err := Eval("<r/>", `return JSON.stringify(globalThis.seen || '') + (globalThis.engine ? ' engine' : '')`, "script")
			if err != nil || got != `""` {
				t.Fatalf("a later script sees %q, %v", got, err)
			}
		})
	}
}

func TestScriptLimits(t *testing.T) {
	for name, script := range map[string]string{
		"without an end":          `for (;;) {}`,
		"catches everything":      `for (;;) { try { for (;;) {} } catch (e) {} }`,
		"in a query":              `for (;;) { try { xpath('count(for $i in 1 to 100000000 return $i * 2)') } catch (e) {} }`,
		"toString of the answer":  `return { toString() { for (;;) {} } }`,
		"String replaced":         `String = () => ({ toString() { for (;;) {} } }); for (;;) {}`,
		"toString of an error":    `throw { toString() { for (;;) {} } }`,
		"toString of an argument": `xpath({ toString() { for (;;) {} } })`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			start := time.Now()
			if _, err := Eval("<r/>", script, "script"); err == nil || !strings.Contains(err.Error(), "timed out") {
				t.Errorf("error: %v", err)
			}
			if d := time.Since(start); d > 15*time.Second {
				t.Errorf("took %v", d)
			}
		})
	}
	for script, want := range map[string]string{
		`let a = f(); function f() { return f() } return a`:          "",
		`throw new Error('no order')`:                                "no order",
		`return xpath('//[')`:                                        "",
		`return (`:                                                   "",
		`throw { toString() { throw 1 } }`:                           "",
		`throw { toString() { throw { toString() { throw 2 } } } }`:  "",
		`throw null`:                                                 "null",
		`throw Symbol('x')`:                                          "",
		`return { toString() { throw { toString() { throw 1 } } } }`: "",
		`xpath({ toString() { throw { toString() { throw 1 } } } })`: "",
		`xpath(Symbol('x')); throw 1`:                                "",
	} {
		if got, err := Eval("<r/>", script, "script"); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %q, %v", script, got, err)
		}
	}
	if got, err := Eval("<r/>", "return 1 + 1", "script"); err != nil || got != "2" {
		t.Errorf("after them: %q, %v", got, err)
	}
}

func TestScript(t *testing.T) {
	const doc = `<s:E xmlns:s="urn:s"><s:B><id a="7">42</id><id>43</id></s:B></s:E>`
	for script, want := range map[string]string{
		`return xpath('//id[1]') === '42' ? 'Known' : 'Other'`:                        "Known",
		`return xpath('//none') === '' && xpath('//id/@a') === '7'`:                   "true",
		`return typeof xpath('count(//id)') + xpath('count(//id)')`:                   "string2",
		`return body.length + ' ' + body.includes('<id>43')`:                          "66 true",
		`try { xpath('//[') } catch (e) { return e instanceof Error && !!e.message }`: "true",
		`console.log('x'); return null`:                                               "null",
		`const x = 5`:                                                                 "undefined",
		`return this === undefined`:                                                   "true",
		`return ['a', 'b']`:                                                           "a,b",
	} {
		if got, err := Eval(doc, script, "script"); err != nil || got != want {
			t.Errorf("%s: %q, %v; want %q", script, got, err, want)
		}
	}
	if _, err := Eval("<broken", "return 1", "script"); err == nil {
		t.Error("a message that is not XML should fail")
	}
}
