// Package query evaluates XML expressions in isolated runtimes, without host bindings.
package query

import (
	_ "embed"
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
	timer := time.AfterFunc(2*time.Second, func() { e.vm.Interrupt("query timed out") })
	result, err := e.eval(goja.Undefined(), e.vm.ToValue(xml), e.vm.ToValue(expression), e.vm.ToValue(mode), e.vm.ToValue(fragment))
	if timer.Stop() {
		engines.Put(e) // finished before the deadline: safe to reuse
	}
	if err != nil {
		return "", fmt.Errorf("%s: %w", mode, err)
	}
	return result.String(), nil
}
