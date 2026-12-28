// Package suite runs test suites (sequences of saved SOAP requests with assertions, variable extraction and
// data-driven iterations) and produces JUnit/JSON reports. It is shared by the UI and the CLI.
package suite

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/soapdeck/soapdeck/internal/jsonx"
	"github.com/soapdeck/soapdeck/internal/soapclient"
)

type KV struct {
	K string `json:"k"`
	V string `json:"v"`
}

type Workspace struct {
	Workspaces      []WorkspaceRef `json:"workspaces,omitempty"` // named sets of projects; projects name theirs in Project.Workspace
	ActiveWorkspace string         `json:"activeWorkspace,omitempty"`
	Projects        []Project      `json:"projects"`
	Profiles        []Profile      `json:"profiles"`
	Envs            []Env          `json:"envs"`
	ActiveEnv       string         `json:"activeEnv"`
	Settings        Settings       `json:"settings"`
	LostSecrets     int            `json:"-"` // stored secrets that cannot be decrypted right now; they read as empty
}

// Settings are the app-wide preferences. The request defaults apply to every send, including suites and load tests.
type Settings struct {
	UserAgent       string `json:"userAgent"`       // "" = SoapDeck/<version>
	TimeoutSec      int    `json:"timeoutSec"`      // used when the connection profile sets none; 0 = 60
	FollowRedirects *bool  `json:"followRedirects"` // nil = follow
	Headers         []KV   `json:"headers"`         // sent with every request; a request's own header of the same name wins
}

type Profile struct {
	ID         string               `json:"id"`
	Name       string               `json:"name"`
	TLS        soapclient.TLSConfig `json:"tls"`
	Proxy      string               `json:"proxy"`
	TimeoutSec int                  `json:"timeoutSec"`
}

type Env struct {
	ID   string            `json:"id"`
	Name string            `json:"name"`
	Vars map[string]string `json:"vars"`
}

type Project struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	ProfileID string `json:"profileId"`
	Workspace string `json:"workspace,omitempty"` // id of its workspace ("" = the default one)
	Source    string `json:"source"`              // the WSDL (path, URL or pasted XML); empty for raw-request projects
	// SourceReview: an imported project whose Source uses ${variables} and was not approved in the app yet
	SourceReview bool              `json:"sourceReview,omitempty"`
	Requests     []SavedRequest    `json:"requests"`
	Suites       []Suite           `json:"suites"`
	Mock         json.RawMessage   `json:"mock,omitempty"`  // mock service settings (see mock.ProjectMock)
	Mocks        []json.RawMessage `json:"mocks,omitempty"` // more mock services, each with an id and a name
	Description  string            `json:"description,omitempty"`
}

type SavedRequest struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	// ProfileID overrides the project's connection profile for this request: "" = inherit, "-" = none.
	ProfileID string `json:"profileId,omitempty"`
	OpKey     string `json:"opKey,omitempty"` // service/port/operation of the WSDL
	// OpHint is the binding and operation of an imported request whose WSDL has not been opened in the UI yet
	OpHint *struct {
		Binding   string `json:"binding"`
		Operation string `json:"operation"`
	} `json:"opHint,omitempty"`
	Endpoint           string                    `json:"endpoint"`
	Transport          soapclient.RequestOptions `json:"transport"`
	ValidateBeforeSend bool                      `json:"validateBeforeSend"`
	Action             string                    `json:"action"`
	SOAPVersion        string                    `json:"soapVersion"`
	Body               string                    `json:"body"`
	Headers            []KV                      `json:"headers"`
	Auth               soapclient.Auth           `json:"auth"`
	Security           soapclient.Security       `json:"security"`
	Verify             soapclient.VerifyConfig   `json:"verify"`
	Decrypt            soapclient.DecryptConfig  `json:"decrypt"`
	Attachments        []soapclient.Attachment   `json:"attachments"`
	Packaging          string                    `json:"packaging"`
	MTOMThreshold      int                       `json:"mtomThreshold"`
	Assertions         []Assertion               `json:"assertions"`
}

type Suite struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Vars        []KV   `json:"vars"`
	Cases       []Case `json:"cases"`
}

type Case struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Description    string `json:"description,omitempty"`
	Disabled       bool   `json:"disabled"`
	ContinueOnFail bool   `json:"continueOnFail"`
	KeepSession    bool   `json:"keepSession"`
	TimeoutMs      int    `json:"timeoutMs"`
	DiscardOK      bool   `json:"discardOk"`
	Data           string `json:"data"` // CSV with header row: the case runs once per row
	Steps          []Step `json:"steps"`
	// SetupScript runs before the first step (a failure skips the steps); TeardownScript runs after the last
	// one, even when a step failed. Both are JavaScript (see docs/scripting.md).
	SetupScript    string `json:"setupScript,omitempty"`
	TeardownScript string `json:"teardownScript,omitempty"`
}

type Extract struct {
	Var  string `json:"var"`
	From string `json:"from"` // xpath | regex | header | status
	Expr string `json:"expr"`
}

type Step struct {
	TimeoutMs   int         `json:"timeoutMs"`
	Insert      []Insertion `json:"insert"`
	ID          string      `json:"id"`
	Name        string      `json:"name"`
	Description string      `json:"description,omitempty"`
	Type        string      `json:"type"` // request | delay | set | goto | call | callback | script
	CaseID      string      `json:"caseId"`
	Branches    []Branch    `json:"branches"`
	Disabled    bool        `json:"disabled"`
	RequestID   string      `json:"requestId"`
	DelayMs     int         `json:"delayMs"`
	Set         []KV        `json:"set"`
	Extract     []Extract   `json:"extract"`
	Assertions  []Assertion `json:"assertions"`       // in addition to the request's own
	Script      string      `json:"script,omitempty"` // JavaScript of a script step (see docs/scripting.md)
}

type Insertion struct {
	Var  string `json:"var"`
	Path string `json:"path"`
}

type Branch struct {
	Mode   string `json:"mode"`
	Source string `json:"source"` // step name or ID; blank means last response
	XPath  string `json:"xpath"`  // XPath boolean expression; otherwise compare two strings
	Left   string `json:"left"`
	Right  string `json:"right"`
	Target string `json:"target"`
}

func LoadWorkspace(path string) (*Workspace, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var ws Workspace
	if err := jsonx.Unmarshal(b, &ws); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &ws, nil
}

// WorkspaceRef names a workspace: a set of projects and environments shown together in the UI.
type WorkspaceRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// WorkspaceName is the name of the workspace the project belongs to ("" when there is only one).
func (w *Workspace) WorkspaceName(p *Project) string {
	if len(w.Workspaces) < 2 {
		return ""
	}
	id := p.Workspace
	if id == "" {
		id = "default"
	}
	for _, x := range w.Workspaces {
		if x.ID == id {
			return x.Name
		}
	}
	return ""
}

// Project finds a project by id or name; "Workspace/Project" picks among projects of the same name.
func (w *Workspace) Project(idOrName string) *Project {
	for i := range w.Projects {
		if w.Projects[i].ID == idOrName || w.Projects[i].Name == idOrName {
			return &w.Projects[i]
		}
	}
	for i := range w.Projects {
		if wn := w.WorkspaceName(&w.Projects[i]); wn != "" && wn+"/"+w.Projects[i].Name == idOrName {
			return &w.Projects[i]
		}
	}
	return nil
}

func (w *Workspace) Env(idOrName string) *Env {
	if idOrName == "" {
		idOrName = w.ActiveEnv
	}
	for i := range w.Envs {
		if w.Envs[i].ID == idOrName || w.Envs[i].Name == idOrName {
			return &w.Envs[i]
		}
	}
	return nil
}

func (p *Project) Suite(idOrName string) *Suite {
	for i := range p.Suites {
		if p.Suites[i].ID == idOrName || p.Suites[i].Name == idOrName {
			return &p.Suites[i]
		}
	}
	return nil
}

// BuildRequest turns a saved request plus its project's connection profile into a sendable request.
func (w *Workspace) BuildRequest(p *Project, r *SavedRequest) soapclient.Request {
	req := soapclient.Request{Endpoint: r.Endpoint, Action: r.Action, SOAPVersion: r.SOAPVersion, Body: r.Body, Transport: r.Transport,
		Headers: map[string]string{}, Auth: r.Auth, Security: r.Security, Verify: r.Verify, Decrypt: r.Decrypt,
		Attachments: r.Attachments, Packaging: r.Packaging, MTOMThreshold: r.MTOMThreshold, TimeoutSec: 60}
	st := w.Settings
	if st.TimeoutSec > 0 {
		req.TimeoutSec = st.TimeoutSec
	}
	req.FollowRedirects = st.FollowRedirects
	if ua := strings.TrimSpace(st.UserAgent); ua != "" {
		req.Headers["User-Agent"] = ua
	}
	for _, h := range st.Headers {
		if h.K != "" {
			req.Headers[h.K] = h.V
		}
	}
	for _, h := range r.Headers {
		if h.K != "" {
			req.Headers[h.K] = h.V
		}
	}
	pid := p.ProfileID
	if r.ProfileID != "" {
		pid = r.ProfileID // "-" matches no profile: plain system trust, no client certificate
	}
	for i := range w.Profiles {
		if w.Profiles[i].ID == pid {
			pr := w.Profiles[i]
			req.TLS, req.Proxy = pr.TLS, pr.Proxy
			if pr.TimeoutSec > 0 {
				req.TimeoutSec = pr.TimeoutSec
			}
		}
	}
	if req.SOAPVersion == "" {
		req.SOAPVersion = "1.1"
	}
	return req
}
