package server

import (
	"os"
	"regexp"
	"testing"
)

// In a script, the second of two functions with the same name silently replaces the first.
func TestFunctionsOfTheUIAreDefinedOnce(t *testing.T) {
	src, err := os.ReadFile("web/app.js")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, m := range regexp.MustCompile(`(?m)^(?:async )?function\*? (\w+)`).FindAllStringSubmatch(string(src), -1) {
		if seen[m[1]] {
			t.Errorf("%s is defined twice", m[1])
		}
		seen[m[1]] = true
	}
	if len(seen) < 100 {
		t.Fatalf("only %d functions found", len(seen))
	}
}
