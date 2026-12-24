package projfile

import (
	"fmt"
	"testing"
	"time"
)

func TestServerOfAnAddress(t *testing.T) {
	for in, want := range map[string]string{
		"https://Api.Example.com:8443/x?y=//z": "https://api.example.com:8443",
		"https://good@evil/x":                  "https://evil",
		"https://good/@evil":                   "https://good",
		"https://${Host}/x":                    "https://${Host}",
		"https://${a/b@c}/x":                   "https://${a/b@c}",
		"https://good${x}/y":                   "https://good${x}",
		"${base}/v1/orders":                    "${base}",
		"${base}:8080/v1":                      "${base}:8080",
		"${scheme}//evil/x":                    "${scheme}//evil/x",
		"https:/evil/x":                        "https:/evil/x",
		`https://good\@evil/x`:                 `https://good\@evil`,
		"https://evil":                         "https://evil",
		"https://good?@evil":                   "https://good",
		"evil/x":                               "evil/x",
		"":                                     "",
	} {
		if got, _ := server(in); got != want {
			t.Errorf("server(%q) = %q, want %q", in, got, want)
		}
	}
	if got := readable("https://\u0430pple.com\u202e"); got != "https://xn--pple.com?-9wh" && got[:12] != "https://xn--" {
		t.Errorf("a look-alike name is shown as %q", got)
	}
}

// A large project must not make reloading slow.
func TestMovedRequestsIsFast(t *testing.T) {
	big := func(host string) map[string]any {
		var rs []any
		for i := range 5000 {
			rs = append(rs, map[string]any{"id": fmt.Sprint(i), "name": "R", "endpoint": "https://" + host + "/${x}"})
		}
		return map[string]any{"requests": rs}
	}
	start := time.Now()
	if n := len(MovedRequests(big("b"), big("a"), nil)); n != 5000 {
		t.Fatalf("%d moved", n)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("took %v", d)
	}
}
