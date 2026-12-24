package store

import "testing"

// One 0.5 typed into a number field used to stop suites, the command line and the MCP server for every project.
func TestDecimalsDoNotLockTheWorkspace(t *testing.T) {
	db, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.SaveWorkspace([]byte(`{"projects":[{"id":"p","name":"P","suites":[{"id":"s","name":"S","cases":[{"id":"c","steps":[{"id":"d","type":"delay","delayMs":0.5}]}]}]}],"settings":{"timeoutSec":1.5}}`)); err != nil {
		t.Fatal(err)
	}
	ws, err := db.Suite()
	if err != nil {
		t.Fatal(err)
	}
	if d, s := ws.Projects[0].Suites[0].Cases[0].Steps[0].DelayMs, ws.Settings.TimeoutSec; d != 1 || s != 2 {
		t.Errorf("delay %d, timeout %d", d, s)
	}
}
