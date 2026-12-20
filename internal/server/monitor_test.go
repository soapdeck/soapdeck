package server

import (
	"encoding/json"
	"fmt"
	"github.com/soapdeck/soapdeck/internal/store"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMonitor(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RequestURI() != "/soap?tenant=a" || r.Header.Get("Authorization") != "Bearer test-secret" {
			t.Error("incorrect forwarding")
		}
		w.Header().Set("Set-Cookie", "test-secret")
		fmt.Fprint(w, "<reply/>")
	}))
	defer upstream.Close()
	s, err := New(t.TempDir(), "tok")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	_, raw := call(t, s, "POST", "/api/monitor", `{"target":"`+upstream.URL+`/soap?tenant=a"}`)
	var m monitorStatus
	if err = json.Unmarshal([]byte(raw), &m); err != nil || m.URL == "" {
		t.Fatal(raw)
	}
	req, _ := http.NewRequest("POST", m.URL, strings.NewReader("<call/>"))
	req.Header.Set("Authorization", "Bearer test-secret")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	rows, err := s.DB.ListHistory(store.Query{})
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	e, err := s.DB.GetHistory(rows[0].ID)
	if err != nil || e.ReqBody != "<call/>" || e.RespBody != "<reply/>" || strings.Contains(fmt.Sprint(e), "test-secret") {
		t.Fatalf("record: %+v %v", e, err)
	}
	call(t, s, "DELETE", "/api/monitor", "")
	if _, err = http.Post(m.URL, "text/xml", nil); err == nil {
		t.Fatal("monitor still running")
	}
}
