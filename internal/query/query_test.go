package query

import (
	"fmt"
	"sync"
	"testing"
)

func TestEvaluate(t *testing.T) {
	const body = `<doc xmlns:q="urn:test"><q:n>3</q:n><q:n>7</q:n></doc>`
	for _, tc := range []struct{ mode, expr, want string }{
		{"xquery", `declare namespace x='urn:test'; for $n in //x:n where $n > 4 return <item>{data($n)}</item>`, `<item>7</item>`},
		{"xpath", `count(//*:n)`, `2`},
		{"script", `return xpath('//*:n') === '3' ? 'Yes' : 'No'`, `Yes`},
	} {
		got, err := Eval(body, tc.expr, tc.mode)
		if err != nil || got != tc.want {
			t.Fatalf("%s: %q %v", tc.mode, got, err)
		}
	}
}

// Engines are pooled; concurrent queries must not see each other's documents.
func TestPooledEnginesAreIndependent(t *testing.T) {
	var wg sync.WaitGroup
	errs := make(chan error, 64)
	slots := make(chan struct{}, 8) // a query may take 2 seconds, also while it waits for a processor: 64 at once is too much for a slow machine
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			got, err := Eval(fmt.Sprintf("<r><v>%d</v></r>", i), "string(//v)", "xpath")
			if err != nil || got != fmt.Sprint(i) {
				errs <- fmt.Errorf("query %d got %q, %v", i, got, err)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	if _, err := Eval("<r/>", "//[", "xpath"); err == nil {
		t.Fatal("a bad expression should fail")
	}
	if got, err := Eval("<r><v>ok</v></r>", "//v", "xpath"); err != nil || got != "ok" {
		t.Fatalf("an engine must still work after a failed query: %q %v", got, err)
	}
}
