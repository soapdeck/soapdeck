// Package query evaluates XML expressions in isolated runtimes, without host bindings.
package query

import (
	_ "embed"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"time"

	"github.com/dop251/goja"
)

//go:embed engine.bundle.js
var source string

var compile = sync.OnceValues(func() (*goja.Program, error) {
	return goja.Compile("engine.js", `var console={log(){},warn(){},error(){},trace(){}};`+source, false)
})

func Eval(xml, expression, mode string) (string, error) {
	return evaluate(xml, expression, mode, "")
}

func Replace(xml, expression, fragment string) (string, error) {
	return evaluate(xml, expression, "replace", fragment)
}

// engine is one runtime with the query bundle loaded. Loading the bundle takes tens of milliseconds, so
// healthy engines go back to a pool and the next query reuses them; evaluate itself keeps no state between
// calls. An engine that was interrupted (timeout) is dropped, since it may have stopped half-way.
type engine struct {
	vm   *goja.Runtime
	eval goja.Callable
}

var engines sync.Pool

// running has room for one query per processor. With more at the same time, each would get a part of a processor, and its
// time limit would pass while it waits.
var running = make(chan struct{}, runtime.GOMAXPROCS(0))

func newEngine() (*engine, error) {
	program, err := compile()
	if err != nil {
		return nil, err
	}
	vm := goja.New()
	vm.SetMaxCallStackSize(2048)
	if _, err = vm.RunProgram(program); err != nil {
		return nil, err
	}
	eval, ok := goja.AssertFunction(vm.Get("engine").ToObject(vm).Get("evaluate"))
	if !ok {
		return nil, fmt.Errorf("query engine unavailable")
	}
	return &engine{vm: vm, eval: eval}, nil
}

func evaluate(xml, expression, mode, fragment string) (string, error) {
	if len(xml) > 8<<20 || len(fragment) > 8<<20 || len(expression) > 64<<10 {
		return "", fmt.Errorf("XML or query exceeds size limit")
	}
	running <- struct{}{}
	defer func() { <-running }()
	e, _ := engines.Get().(*engine)
	if e == nil {
		var err error
		if e, err = newEngine(); err != nil {
			return "", err
		}
	}
	e.vm.ClearInterrupt()
	stop := func() { e.vm.Interrupt("query timed out") }
	if mode == "script" {
		// The engine gets a script of ours, which runs the one of the project in a runtime of its own (see runScript).
		script := newScript(expression)
		_ = e.vm.Set("run", script.run)
		defer e.vm.Set("run", goja.Undefined())
		expression = "return run(body, xpath)"
		stop = func() { script.vm.Interrupt("query timed out"); e.vm.Interrupt("query timed out") }
	}
	timer := time.AfterFunc(2*time.Second, stop)
	result, err := e.eval(goja.Undefined(), e.vm.ToValue(xml), e.vm.ToValue(expression), e.vm.ToValue(mode), e.vm.ToValue(fragment))
	if timer.Stop() {
		engines.Put(e) // finished before the deadline: safe to reuse
	}
	if err != nil {
		return "", fmt.Errorf("%s: %w", mode, err)
	}
	return result.String(), nil
}

// script is a dispatch script of a project. It can change every object of the runtime it runs in, and the engines are
// shared by all projects, so it has a runtime of its own, for one run. Only text goes from one to the other.
type script struct {
	vm   *goja.Runtime
	code string
}

func newScript(code string) *script {
	s := &script{vm: goja.New(), code: code}
	s.vm.SetMaxCallStackSize(2048)
	return s
}

// run is called by the engine: run(body, xpath).
func (s *script) run(call goja.FunctionCall, engine *goja.Runtime) goja.Value {
	xpath, _ := goja.AssertFunction(call.Argument(1))
	newError := s.vm.Get("Error")
	_ = s.vm.Set("xpath", func(c goja.FunctionCall) goja.Value {
		v, err := xpath(goja.Undefined(), engine.ToValue(c.Argument(0).String()))
		if err == nil {
			return s.vm.ToValue(v.String())
		}
		e, newErr := s.vm.New(newError, s.vm.ToValue(message(err)))
		if newErr != nil {
			panic(newErr)
		}
		panic(e)
	})
	v, err := s.vm.RunString(`var console={log(){},warn(){},error(){},trace(){}};
(function(xpath){ delete globalThis.xpath; return function(code, body){
  return String(new Function('body', 'xpath', '"use strict";\n' + code)(body, xpath)) } })(xpath)`)
	if err != nil {
		panic(engine.NewGoError(err))
	}
	start, _ := goja.AssertFunction(v)
	if v, err = start(goja.Undefined(), s.vm.ToValue(s.code), s.vm.ToValue(call.Argument(0).String())); err != nil {
		panic(engine.NewGoError(errors.New(message(err))))
	}
	text, ok := v.Export().(string) // not v.String(): the script may have replaced String
	if !ok {
		panic(engine.NewGoError(errors.New("the script did not give a text")))
	}
	return engine.ToValue(text)
}

// message is the text of a JavaScript error, without the place in the engine's code.
func message(err error) string {
	var ie *goja.InterruptedError
	if errors.As(err, &ie) {
		return fmt.Sprint(ie.Value())
	}
	var ex *goja.Exception
	if errors.As(err, &ex) {
		return textOf(ex.Value())
	}
	return err.Error()
}

// textOf turns a thrown value into text. That can run code of the script again, which may throw again or never end.
func textOf(v goja.Value) (s string) {
	defer func() {
		if r := recover(); r != nil {
			s = "the script failed"
			if ie, ok := r.(*goja.InterruptedError); ok {
				s = fmt.Sprint(ie.Value())
			}
		}
	}()
	return v.String()
}
