// Package mcp is SoapDeck's Model Context Protocol server (soapdeck mcp): it lets an AI agent browse
// projects, operations and history, and, when allowed, send requests and run test suites through SoapDeck,
// with the user's connection profiles (mTLS), WS-Security and settings. Secrets never appear in tool
// results: the agent sees ${variables} and placeholders, SoapDeck fills in the real values when sending.
//
// Transport: JSON-RPC 2.0 over stdio, one message per line (the MCP stdio transport).
package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"

	"github.com/soapdeck/soapdeck/internal/store"
)

// Config says where the projects come from and what the agent may do.
type Config struct {
	DataDir    string   // SoapDeck's data folder (the UI's projects and history); "" = none
	Projects   []string // project folders or .soapdeck.json files, added to (and overriding) the data folder's
	AllowSend  bool     // send requests and run suites; off by default
	AllowHosts []string // when set, sends and load_wsdl only reach these hosts (patterns like *.example.com)
	Version    string
}

type Server struct {
	cfg Config
	db  *store.DB

	mu   sync.Mutex
	defs map[string]loadedWSDL // WSDL source + profile -> loaded definitions
}

// New opens the data folder's database, if any.
func New(cfg Config) (*Server, error) {
	s := &Server{cfg: cfg, defs: map[string]loadedWSDL{}}
	if cfg.DataDir != "" {
		if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
			return nil, err
		}
		db, err := store.Open(cfg.DataDir)
		if err != nil {
			return nil, fmt.Errorf("open SoapDeck database: %w", err)
		}
		s.db = db
	}
	return s, nil
}

// LostSecrets is how many of the app's stored secrets cannot be decrypted right now.
func (s *Server) LostSecrets() int {
	if s.db == nil {
		return 0
	}
	return s.db.LostSecrets()
}

func (s *Server) Close() error {
	if s.db != nil {
		return s.db.Close()
	}
	return nil
}

type rpcMsg struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcErr struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResp struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcErr         `json:"error,omitempty"`
}

var supportedVersions = []string{"2025-06-18", "2025-03-26", "2024-11-05"}

// Serve answers messages from r on w until r ends or ctx is cancelled. Requests run one at a time.
func (s *Server) Serve(ctx context.Context, r io.Reader, w io.Writer) error {
	br := bufio.NewReaderSize(r, 1<<20)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	var wmu sync.Mutex
	write := func(v any) {
		wmu.Lock()
		defer wmu.Unlock()
		_ = enc.Encode(v) // Encode ends each message with a newline
	}
	// a read from stdin cannot be interrupted, so it has its own goroutine and Ctrl+C does not wait for it
	type input struct {
		line []byte
		err  error
	}
	lines := make(chan input)
	go func() {
		for {
			line, err := br.ReadBytes('\n')
			select {
			case lines <- input{line, err}:
			case <-ctx.Done():
				return
			}
			if err != nil {
				return
			}
		}
	}()
	for {
		var line []byte
		var err error
		select {
		case in := <-lines:
			line, err = in.line, in.err
		case <-ctx.Done():
			return ctx.Err()
		}
		if len(bytes.TrimSpace(line)) > 0 {
			line = bytes.TrimSpace(line)
			if line[0] == '[' { // batch (older protocol versions)
				var batch []rpcMsg
				if json.Unmarshal(line, &batch) != nil {
					write(rpcResp{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcErr{-32700, "parse error"}})
				} else {
					var out []rpcResp
					for _, m := range batch {
						if resp, ok := s.handle(ctx, m); ok {
							out = append(out, resp)
						}
					}
					if len(out) > 0 {
						write(out)
					}
				}
			} else {
				var m rpcMsg
				if json.Unmarshal(line, &m) != nil {
					write(rpcResp{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcErr{-32700, "parse error"}})
				} else if resp, ok := s.handle(ctx, m); ok {
					write(resp)
				}
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}

// handle answers one message; notifications (no id) get no answer.
func (s *Server) handle(ctx context.Context, m rpcMsg) (rpcResp, bool) {
	if len(m.ID) == 0 || m.Method == "" {
		return rpcResp{}, false // notification, or a response to us (we send no requests)
	}
	resp := rpcResp{JSONRPC: "2.0", ID: m.ID}
	switch m.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(m.Params, &p)
		v := supportedVersions[0]
		for _, sv := range supportedVersions {
			if sv == p.ProtocolVersion {
				v = sv
			}
		}
		resp.Result = map[string]any{
			"protocolVersion": v,
			"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
			"serverInfo":      map[string]any{"name": "soapdeck", "title": "SoapDeck", "version": s.cfg.Version},
			"instructions":    s.instructions(),
		}
	case "ping":
		resp.Result = map[string]any{}
	case "tools/list":
		resp.Result = map[string]any{"tools": s.tools()}
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(m.Params, &p); err != nil {
			resp.Error = &rpcErr{-32602, "invalid params"}
			break
		}
		t := s.tool(p.Name)
		if t == nil {
			resp.Error = &rpcErr{-32602, "unknown tool " + p.Name}
			break
		}
		args := map[string]any{}
		if len(p.Arguments) > 0 && string(p.Arguments) != "null" {
			if err := json.Unmarshal(p.Arguments, &args); err != nil {
				resp.Error = &rpcErr{-32602, "arguments must be an object"}
				break
			}
		}
		out, err := t.run(ctx, args)
		if err != nil {
			err = s.redactError(err)
		}
		resp.Result = toolResult(out, err)
	default:
		resp.Error = &rpcErr{-32601, "method not found: " + m.Method}
	}
	return resp, true
}

// redactError takes stored values out of an error, whichever tool it comes from.
func (s *Server) redactError(err error) error {
	var own ownWords
	if errors.As(err, &own) {
		return err
	}
	v, loadErr := s.load()
	if loadErr != nil { // without the workspace nothing can be recognised; its own errors name files, not values
		return loadErr
	}
	return errors.New(v.redact.text(err.Error()))
}

func toolResult(out any, err error) map[string]any {
	if err != nil {
		return map[string]any{"content": []any{map[string]any{"type": "text", "text": err.Error()}}, "isError": true}
	}
	text, ok := out.(string)
	if !ok { // XML stays readable: no \u003c escapes
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", " ")
		_ = enc.Encode(out)
		text = strings.TrimSpace(buf.String())
	}
	return map[string]any{"content": []any{map[string]any{"type": "text", "text": text}}}
}

func (s *Server) instructions() string {
	var b strings.Builder
	b.WriteString("SoapDeck is a SOAP/WSDL client. Start with list_projects, then list_operations or list_requests. ")
	b.WriteString("describe_operation gives a sample request envelope to fill in. Values like ${name} are variables that SoapDeck fills from the active environment when sending; pass vars to override them. ")
	b.WriteString("Passwords, tokens and private keys are never shown; SoapDeck applies them itself. In results, ${name} and (hidden) also stand where SoapDeck took out a stored value. ")
	if s.cfg.AllowSend {
		b.WriteString("Sending is allowed (send_request, send_raw, run_suite)")
		if len(s.cfg.AllowHosts) > 0 {
			b.WriteString(", only to " + strings.Join(s.cfg.AllowHosts, ", "))
		}
		b.WriteString(". Sends are recorded in SoapDeck's history.")
	} else {
		b.WriteString("Sending is turned off: this server only reads. The user can allow it by starting `soapdeck mcp -allow-send`.")
	}
	return b.String()
}
