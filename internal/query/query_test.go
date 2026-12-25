package query

import (
	"fmt"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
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
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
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

// The time limit is for the query itself, not for waiting until a processor is free.
func TestWaitingDoesNotCountAsQueryTime(t *testing.T) {
	doc := "<r>" + strings.Repeat("<v>1</v>", 100) + "</r>" // a short query: far below the limit on a slow machine too
	const expr = "count(//v[. = 1])"
	if _, err := Eval(doc, expr, "xpath"); err != nil { // loads the engine
		t.Fatal(err)
	}
	start := time.Now()
	if _, err := Eval(doc, expr, "xpath"); err != nil {
		t.Fatal(err)
	}
	one := time.Since(start)
	n := min(int(3*time.Second/one)*runtime.GOMAXPROCS(0), 2000) // 3 seconds of work for every processor
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for range n {
		wg.Go(func() {
			if _, err := Eval(doc, expr, "xpath"); err != nil {
				errs <- err
			}
		})
	}
	wg.Wait()
	t.Logf("%d queries, one alone takes %v", n, one)
	if len(errs) > 0 {
		t.Fatalf("%d of %d queries failed (one alone takes %v): %v", len(errs), n, one, <-errs)
	}
}

func TestQueryTimeLimit(t *testing.T) {
	start := time.Now()
	_, err := Eval("<r/>", "count(for $i in 1 to 100000000 return $i * 2)", "xpath")
	if err == nil || !strings.Contains(err.Error(), "timed out") || time.Since(start) > 10*time.Second {
		t.Fatalf("a query without an end: %v after %v", err, time.Since(start))
	}
}
