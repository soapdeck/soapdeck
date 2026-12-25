package mock

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/soapdeck/soapdeck/internal/jsonx"
	"github.com/soapdeck/soapdeck/internal/soapclient"
	"github.com/soapdeck/soapdeck/internal/wsdl"
)

// ProjectMock is a project's mock settings as the UI stores them (project.mock in the workspace).
type ProjectMock struct {
	Bind    string                    `json:"bind"`
	Port    int                       `json:"port"`
	Path    string                    `json:"path"`
	PortKey string                    `json:"portKey"` // service/port the mock imitates
	TLS     TLSOptions                `json:"tls"`
	Ops     map[string]ProjectOp      `json:"ops"` // by service/port/operation
	Sign    *mockSign                 `json:"sign,omitempty"`
	Decrypt *soapclient.DecryptConfig `json:"decrypt,omitempty"`
}

type ProjectOp struct {
	Dispatch        string     `json:"dispatch"`
	Expression      string     `json:"expression"`
	DefaultResponse string     `json:"defaultResponse"`
	Responses       []Response `json:"responses"`
}

// mockSign is the UI's reply-signing form: Enabled switches signing, Encrypt encryption.
type mockSign struct {
	soapclient.Security
	Enabled bool `json:"enabled"`
}

// FromProject builds the mock configuration the UI would start, from the stored settings and the loaded WSDL;
// operations without saved responses answer with the WSDL's sample response, as in the UI.
func FromProject(id string, raw json.RawMessage, d *wsdl.Definitions) (Config, error) {
	pm := ProjectMock{Bind: "127.0.0.1", Path: "/"}
	if len(raw) > 0 && string(raw) != "null" {
		if err := jsonx.Unmarshal(raw, &pm); err != nil {
			return Config{}, fmt.Errorf("mock settings: %w", err)
		}
	}
	var port *wsdl.Port
	var keys []string
	for si := range d.Services {
		for pi := range d.Services[si].Ports {
			key := d.Services[si].Name + "/" + d.Services[si].Ports[pi].Name
			keys = append(keys, key)
			if port == nil && (pm.PortKey == "" || pm.PortKey == key) {
				port, pm.PortKey = &d.Services[si].Ports[pi], key
			}
		}
	}
	if port == nil && len(keys) == 1 { // renamed in the WSDL, and there is no other one to choose
		for si := range d.Services {
			for pi := range d.Services[si].Ports {
				port, pm.PortKey = &d.Services[si].Ports[pi], keys[0]
			}
		}
	}
	if port == nil {
		return Config{}, fmt.Errorf("port %q not found in the WSDL (has %s)", pm.PortKey, strings.Join(keys, ", "))
	}
	cfg := Config{ID: id, Bind: pm.Bind, Port: pm.Port, Path: pm.Path, TLS: pm.TLS}
	for _, op := range port.Operations {
		key := pm.PortKey + "/" + op.Name
		st, ok := pm.Ops[key]
		if !ok || len(st.Responses) == 0 {
			status := 200
			if op.OneWay {
				status = 202
			}
			st = ProjectOp{Dispatch: "match", Responses: []Response{{Name: "Response 1", Body: op.Response, Status: status}}}
		}
		for i := range st.Responses {
			if st.Responses[i].Status == 0 {
				st.Responses[i].Status = 200
			}
		}
		cfg.Routes = append(cfg.Routes, Route{OpKey: key, Action: op.Action, InputNS: op.InputNS, InputName: op.InputName, Dispatch: st.Dispatch, Expression: st.Expression, DefaultResponse: st.DefaultResponse, Responses: st.Responses})
	}
	// same derivation as the UI's mock tab
	if m := pm.Sign; m != nil {
		sg := m.Enabled && (m.SignBody || m.SignTimestamp)
		en := m.Encrypt
		if sg || en {
			s := m.Security
			s.Sign, s.Timestamp, s.SignBody, s.SignTimestamp = sg, m.Enabled && m.SignTimestamp, sg && m.SignBody, sg && m.SignTimestamp
			s.Encrypt, s.EncryptBody, s.EncryptFirst = en, en, false
			cfg.Sign = &s
		}
	}
	if pm.Decrypt != nil && pm.Decrypt.Enabled {
		cfg.Decrypt = pm.Decrypt
	}
	return cfg, nil
}
