package soapui

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/soapdeck/soapdeck/internal/mock"
	"github.com/soapdeck/soapdeck/internal/projfile"
	"github.com/soapdeck/soapdeck/internal/soapclient"
	"github.com/soapdeck/soapdeck/internal/wsdl"
)

// TestRealProjects imports every *-soapui-project.xml in $SOAPDECK_SOAPUI_DIR (skipped when unset): each must
// convert, its cached WSDL must load offline from the written project folder, and every imported request must
// point at an operation of that WSDL. Real projects often hold credentials, so they are never committed.
func TestRealProjects(t *testing.T) {
	dir := os.Getenv("SOAPDECK_SOAPUI_DIR")
	if dir == "" {
		t.Skip("set SOAPDECK_SOAPUI_DIR to a folder of SoapUI projects")
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*-soapui-project.xml"))
	if len(files) == 0 {
		t.Fatalf("no SoapUI projects in %s", dir)
	}
	for _, f := range files {
		t.Run(filepath.Base(f), func(t *testing.T) {
			b, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			res, err := Convert(b)
			if err != nil {
				t.Fatalf("convert: %v", err)
			}
			for _, w := range res.Warnings {
				t.Logf("warning: %s", w)
			}
			for _, m := range res.Projects {
				out := t.TempDir()
				if err := projfile.WriteDir(out, m); err != nil {
					t.Fatal(err)
				}
				back, err := projfile.Read(out)
				if err != nil {
					t.Fatal(err)
				}
				src, _ := back.Project["source"].(string)
				d, err := wsdl.Load(src, nil)
				if err != nil {
					t.Errorf("%s: load cached WSDL: %v", m.Project["name"], err)
					continue
				}
				sch, err := wsdl.LoadSchema(src, nil, true)
				if err != nil {
					t.Fatalf("schema: %v", err)
				}
				ops, keys := map[string]bool{}, map[string]bool{}
				bad := 0
				for _, s := range d.Services {
					for _, p := range s.Ports {
						for _, o := range p.Operations {
							ops[p.Binding+"|"+o.Name] = true
							keys[s.Name+"/"+p.Name+"/"+o.Name] = true
							// SoapDeck's own samples must pass its schema compliance check
							for i, env := range []string{o.Request, o.Response} {
								if env == "" {
									continue
								}
								errs, err := sch.Validate(p.Binding, o.Name, env, i == 0)
								if len(errs) == 1 && strings.HasSuffix(errs[0], "missing element any element") {
									errs = nil // a required xs:any is a comment in samples (as in SoapUI), real responses fill it
								}
								if (err != nil || len(errs) > 0) && bad < 5 {
									bad++
									t.Errorf("%s/%s sample (request=%v) does not comply: %v %v", p.Binding, o.Name, i == 0, err, errs)
								}
							}
						}
					}
				}
				reqs, _ := back.Project["requests"].([]any)
				var miss []string
				for _, r := range reqs {
					rm := r.(map[string]any)
					if k, _ := rm["opKey"].(string); k != "" {
						if !keys[k] {
							miss = append(miss, rm["name"].(string)+" → "+k)
						}
						continue
					}
					h, _ := rm["opHint"].(map[string]any)
					if h == nil {
						miss = append(miss, rm["name"].(string)+" (no opKey or opHint)")
						continue
					}
					if !ops[h["binding"].(string)+"|"+h["operation"].(string)] {
						miss = append(miss, rm["name"].(string)+" → "+h["binding"].(string)+"/"+h["operation"].(string))
					}
				}
				if len(miss) > 0 {
					t.Errorf("%s: requests without a matching operation:\n  %s\n  WSDL has: %v", m.Project["name"], strings.Join(miss, "\n  "), keysB(ops))
				}
				more, _ := back.Project["mocks"].([]any)
				for _, x := range append([]any{back.Project["mock"]}, more...) {
					if x != nil {
						checkMock(t, x, d)
					}
				}
				t.Logf("%s: %d requests, %d operations, %d suites", m.Project["name"], len(reqs), len(ops), lenAny(back.Project["suites"]))
			}
		})
	}
}

func keysB(m map[string]bool) []string {
	var k []string
	for x := range m {
		k = append(k, x)
	}
	return k
}

func lenAny(v any) int { a, _ := v.([]any); return len(a) }

// checkMock starts an imported mock service on a free port and calls each operation that has imported responses
// with its sample request: the first imported response must answer.
func checkMock(t *testing.T, raw any, d *wsdl.Definitions) {
	t.Helper()
	b, _ := json.Marshal(raw)
	var pm mock.ProjectMock
	_ = json.Unmarshal(b, &pm)
	cfg, err := mock.FromProject("t", b, d)
	if err != nil {
		t.Errorf("mock: %v", err)
		return
	}
	cfg.Port = 0
	mg := mock.NewManager()
	st, err := mg.Start(cfg)
	if err != nil {
		t.Errorf("start mock: %v", err)
		return
	}
	defer mg.StopAll()
	for _, s := range d.Services {
		for _, p := range s.Ports {
			for _, o := range p.Operations {
				key := s.Name + "/" + p.Name + "/" + o.Name
				op, ok := pm.Ops[key]
				if !ok || len(op.Responses) == 0 {
					continue
				}
				resp, err := soapclient.Send(context.Background(), soapclient.Request{Endpoint: st.URL, Action: o.Action, SOAPVersion: p.SOAPVersion, Body: o.Request})
				want := op.Responses[0]
				if want.Status == 0 {
					want.Status = 200
				}
				if err != nil || resp.Status != want.Status {
					t.Errorf("mock %s: %v %+v", key, err, resp)
					continue
				}
				t.Logf("mock %s answered %d with response %q (%d bytes)", key, resp.Status, want.Name, len(resp.Body))
			}
		}
	}
}
