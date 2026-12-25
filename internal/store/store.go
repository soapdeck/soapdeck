// Package store keeps SoapDeck's data in a local SQLite database (pure Go, no CGO): the workspace
// (projects, saved requests, suites, environments, connection profiles) and the history of sent requests.
package store

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	_ "modernc.org/sqlite"

	"github.com/soapdeck/soapdeck/internal/jsonx"
	"github.com/soapdeck/soapdeck/internal/projfile"
	"github.com/soapdeck/soapdeck/internal/secrets"
	"github.com/soapdeck/soapdeck/internal/suite"
)

const (
	DBFile         = "soapdeck.db"
	maxHistoryRows = 5000
	maxHistoryByte = 256 << 20 // total size of stored bodies
	maxBodyStored  = 2 << 20   // per request / response body
)

type DB struct {
	db   *sql.DB
	dir  string
	box  *secrets.Box
	lost atomic.Int64 // secret values that cannot be decrypted with the keys found on this computer
}

// Open opens (creating if needed) dir/soapdeck.db and imports a legacy workspace.json once.
func Open(dir string) (*DB, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	dsn := "file:" + filepath.ToSlash(filepath.Join(dir, DBFile)) + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(1)&_pragma=secure_delete(1)"
	sdb, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	sdb.SetMaxOpenConns(1)
	d := &DB{db: sdb, dir: dir}
	if err := d.migrate(); err != nil {
		sdb.Close()
		return nil, err
	}
	if err := d.openBox(); err != nil {
		sdb.Close()
		return nil, err
	}
	_ = os.Chmod(filepath.Join(dir, DBFile), 0o600)
	if err := d.importLegacy(); err != nil {
		sdb.Close()
		return nil, err
	}
	if err := d.sealOnce(); err != nil {
		sdb.Close()
		return nil, err
	}
	return d, nil
}

var sealedValue = regexp.MustCompile(`"(enc:v1:[A-Za-z0-9+/]+)"`)

// openBox gets the keys for the secrets and finds out which of the stored secrets they open. The others read as
// empty; SaveWorkspace keeps them, because the key may only be out of reach for now (a locked keyring).
func (d *DB) openBox() error {
	rs, err := d.db.Query(`SELECT v FROM meta WHERE k='workspace' UNION ALL SELECT body FROM requests WHERE body LIKE '%"enc:v1:%'`)
	if err != nil {
		return err
	}
	defer rs.Close()
	var sealed []string
	for rs.Next() {
		var doc string
		if err := rs.Scan(&doc); err != nil {
			return err
		}
		for _, m := range sealedValue.FindAllStringSubmatch(doc, -1) {
			sealed = append(sealed, m[1])
		}
	}
	if err := rs.Err(); err != nil {
		return err
	}
	rs.Close()
	history, err := d.Meta(historySealed)
	if err != nil {
		return err
	}
	if d.box, err = secrets.Open(d.dir, len(sealed) > 0 || history != ""); err != nil {
		return err
	}
	for _, s := range sealed {
		if _, err := d.box.Unseal(s); err != nil {
			d.lost.Add(1)
		}
	}
	return nil
}

// sealOnce encrypts what earlier versions stored in plain text: at first everything, and before 1.0.7 the secrets in
// addresses, messages, variables and some headers. Then it clears the unused parts of the database file, where deleted
// and replaced values stay readable.
func (d *DB) sealOnce() error {
	const version = "v2"
	v, err := d.Meta("secrets")
	if err != nil || v == version {
		return err
	}
	b, err := d.Workspace()
	if err != nil {
		return err
	}
	if string(b) != "{}" {
		if err := d.SaveWorkspace(b); err != nil {
			return err
		}
	}
	if err := d.sealOldHistory(); err != nil {
		return err
	}
	if _, err := d.db.Exec(`VACUUM; PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		log.Printf("the database could not be cleaned up, SoapDeck will try again at the next start: %v", err)
		return nil
	}
	return d.SetMeta("secrets", version)
}

func (d *DB) sealOldHistory() error {
	var ids []int64
	rs, err := d.db.Query(`SELECT id FROM history`)
	if err != nil {
		return err
	}
	for rs.Next() {
		var id int64
		if err := rs.Scan(&id); err != nil {
			rs.Close()
			return err
		}
		ids = append(ids, id)
	}
	rs.Close()
	for _, id := range ids {
		var endpoint, body, reqH, respH string
		if err := d.db.QueryRow(`SELECT endpoint,req_body,req_headers,resp_headers FROM history WHERE id=?`, id).Scan(&endpoint, &body, &reqH, &respH); err != nil {
			return err
		}
		if secrets.Sealed(body) || secrets.Sealed(reqH) {
			continue
		}
		clean := func(headers string) string {
			var h map[string]string
			_ = json.Unmarshal([]byte(headers), &h)
			return scrub(h)
		}
		if body, err = d.sealHistory(body); err != nil { // it may have variables filled in: nothing tells
			return err
		}
		if reqH, err = d.sealHistory(clean(reqH)); err != nil {
			return err
		}
		if _, err := d.db.Exec(`UPDATE history SET endpoint=?,req_body=?,req_headers=?,resp_headers=? WHERE id=?`,
			secrets.StripText("endpoint", endpoint), body, reqH, clean(respH), id); err != nil {
			return err
		}
	}
	return nil
}

// SecretsBackend says where the key that encrypts secrets lives: dpapi, keychain, secret-service or file.
func (d *DB) SecretsBackend() string { return d.box.Backend() }

// LostSecrets is how many stored secrets cannot be decrypted right now: the keyring is locked, or the database
// came from another machine or user account. They read as empty and are kept until they are entered again.
func (d *DB) LostSecrets() int { return int(d.lost.Load()) }

// DropLostSecrets deletes the stored secrets that cannot be decrypted.
func (d *DB) DropLostSecrets() error {
	b, err := d.sealedWorkspace()
	if err != nil {
		return err
	}
	if b, err = d.box.DropLost(b); err != nil {
		return err
	}
	if err := d.writeWorkspace(b, nil, ""); err != nil {
		return err
	}
	d.lost.Store(0)
	return nil
}

func (d *DB) Close() error { return d.db.Close() }

// Meta returns a small stored value ("" when unset). Keys live apart from the workspace rows (prefix "x:").
func (d *DB) Meta(k string) (string, error) {
	var v string
	err := d.db.QueryRow(`SELECT v FROM meta WHERE k=?`, "x:"+k).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return v, err
}

// SetMeta stores a small value under k.
func (d *DB) SetMeta(k, v string) error {
	_, err := d.db.Exec(`INSERT INTO meta(k, v) VALUES(?, ?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, "x:"+k, v)
	return err
}

func (d *DB) migrate() error {
	_, err := d.db.Exec(`
CREATE TABLE IF NOT EXISTS meta(k TEXT PRIMARY KEY, v TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS codegen_templates(
  id TEXT PRIMARY KEY, name TEXT NOT NULL COLLATE NOCASE UNIQUE, description TEXT NOT NULL,
  syntax TEXT NOT NULL, extension TEXT NOT NULL, template TEXT NOT NULL, enabled INTEGER NOT NULL,
  created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP, updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP);
CREATE TABLE IF NOT EXISTS requests(
  project_id TEXT NOT NULL, id TEXT NOT NULL, pos INTEGER NOT NULL, name TEXT NOT NULL,
  body TEXT NOT NULL, hash TEXT NOT NULL, updated TEXT NOT NULL,
  PRIMARY KEY(project_id, id));
CREATE TABLE IF NOT EXISTS history(
  id INTEGER PRIMARY KEY AUTOINCREMENT, ts TEXT NOT NULL,
  project_id TEXT NOT NULL DEFAULT '', request_id TEXT NOT NULL DEFAULT '', request_name TEXT NOT NULL DEFAULT '',
  endpoint TEXT NOT NULL DEFAULT '', action TEXT NOT NULL DEFAULT '', soap_version TEXT NOT NULL DEFAULT '',
  status INTEGER NOT NULL DEFAULT 0, duration_ms INTEGER NOT NULL DEFAULT 0, fault INTEGER NOT NULL DEFAULT 0,
  error TEXT NOT NULL DEFAULT '',
  req_body TEXT NOT NULL DEFAULT '', req_headers TEXT NOT NULL DEFAULT '{}',
  resp_headers TEXT NOT NULL DEFAULT '{}', resp_body TEXT NOT NULL DEFAULT '',
  truncated INTEGER NOT NULL DEFAULT 0, bytes INTEGER NOT NULL DEFAULT 0);
CREATE INDEX IF NOT EXISTS history_req ON history(request_id, id DESC);
CREATE INDEX IF NOT EXISTS history_proj ON history(project_id, id DESC);
PRAGMA user_version = 1;`)
	return err
}

func (d *DB) importLegacy() error {
	var n int
	if err := d.db.QueryRow(`SELECT COUNT(*) FROM meta WHERE k='workspace'`).Scan(&n); err != nil || n > 0 {
		return err
	}
	legacy := filepath.Join(d.dir, "workspace.json")
	b, err := os.ReadFile(legacy)
	if err != nil {
		return nil // fresh install
	}
	if !json.Valid(b) {
		return fmt.Errorf("%s is not valid JSON; fix or remove it", legacy)
	}
	if err := d.SaveWorkspace(b); err != nil {
		return err
	}
	return os.Rename(legacy, legacy+".migrated") // kept as a backup
}

type raw = map[string]json.RawMessage

func rawID(m json.RawMessage) (id, name string) {
	var x struct{ ID, Name string }
	_ = json.Unmarshal(m, &x)
	return x.ID, x.Name
}

func hashOf(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

// SaveWorkspace stores the workspace JSON: everything except the saved requests goes to one meta row,
// and every saved request gets its own row, so unchanged requests are not rewritten.
func (d *DB) SaveWorkspace(b []byte) error { return d.SaveWorkspaceFrom(b, nil, "") }

// ErrOutdated says that the stored workspace is not the version a save was based on.
var ErrOutdated = errors.New("the workspace was changed in another window")

// WorkspaceRev names the version of the stored workspace. It changes with every save.
func (d *DB) WorkspaceRev() (string, error) { return d.Meta(revKey) }

const revKey = "workspace-rev"

// SaveWorkspaceFrom stores the workspace as version rev, if the stored one is one of the versions in from; otherwise it
// fails with ErrOutdated. Without from it always stores it. Without rev it picks a name.
func (d *DB) SaveWorkspaceFrom(b []byte, from []string, rev string) error {
	b, err := d.box.SealJSON(b) // secrets never reach the database in plain text
	if err != nil {
		return err
	}
	kept := 0
	if d.box.HasLost() {
		stored, err := d.sealedWorkspace()
		if err != nil {
			return err
		}
		if b, kept, err = d.box.KeepLost(b, stored); err != nil {
			return err
		}
	}
	if err := d.writeWorkspace(b, from, rev); err != nil {
		return err
	}
	d.lost.Store(int64(kept))
	return nil
}

// beginSave starts a transaction that stores version rev in place of one of those in from (nil: any).
func (d *DB) beginSave(from []string, rev string) (_ *sql.Tx, err error) {
	if rev == "" {
		rev = rand.Text()
	}
	tx, err := d.db.Begin()
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()
	// a write first, which locks the database, so that no other save gets between the check and the rest
	var was string
	if _, err = tx.Exec(`INSERT INTO meta(k,v) VALUES(?,'') ON CONFLICT(k) DO NOTHING`, "x:"+revKey); err != nil {
		return nil, err
	}
	if err = tx.QueryRow(`SELECT v FROM meta WHERE k=?`, "x:"+revKey).Scan(&was); err != nil {
		return nil, err
	}
	if from != nil && !slices.Contains(from, was) {
		return nil, ErrOutdated
	}
	_, err = tx.Exec(`UPDATE meta SET v=? WHERE k=?`, rev, "x:"+revKey)
	return tx, err
}

const putRequest = `INSERT INTO requests(project_id,id,pos,name,body,hash,updated) VALUES(?,?,?,?,?,?,?)
ON CONFLICT(project_id,id) DO UPDATE SET pos=excluded.pos,name=excluded.name,body=excluded.body,hash=excluded.hash,updated=excluded.updated`

// writeWorkspace stores a workspace whose secrets are sealed. See SaveWorkspaceFrom for from and rev.
func (d *DB) writeWorkspace(b []byte, from []string, rev string) error {
	var top raw
	if err := json.Unmarshal(b, &top); err != nil {
		return err
	}
	var projects []raw
	if p, ok := top["projects"]; ok {
		if err := json.Unmarshal(p, &projects); err != nil {
			return err
		}
	}
	type rrow struct {
		project, id, name string
		pos               int
		body              json.RawMessage
	}
	var rows []rrow
	for _, p := range projects {
		pid, _ := rawID(mustMarshal(p))
		var reqs []json.RawMessage
		if r, ok := p["requests"]; ok {
			if err := json.Unmarshal(r, &reqs); err != nil {
				return err
			}
		}
		for i, r := range reqs {
			id, name := rawID(r)
			if id == "" {
				return errors.New("a saved request has no id")
			}
			rows = append(rows, rrow{pid, id, name, i, r})
		}
		p["requests"] = json.RawMessage("[]")
	}
	if projects != nil {
		top["projects"] = mustMarshal(projects)
	}
	meta, err := json.Marshal(top)
	if err != nil {
		return err
	}

	tx, err := d.beginSave(from, rev)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO meta(k,v) VALUES('workspace',?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, string(meta)); err != nil {
		return err
	}
	old := map[string]string{}
	rs, err := tx.Query(`SELECT project_id, id, hash FROM requests`)
	if err != nil {
		return err
	}
	for rs.Next() {
		var p, id, h string
		if err := rs.Scan(&p, &id, &h); err != nil {
			rs.Close()
			return err
		}
		old[p+"\x00"+id] = h
	}
	rs.Close()
	now := time.Now().UTC().Format(time.RFC3339)
	keep := map[string]bool{}
	for _, r := range rows {
		key := r.project + "\x00" + r.id
		keep[key] = true
		h := hashOf(r.body)
		if oh, ok := old[key]; ok && oh == h {
			if _, err := tx.Exec(`UPDATE requests SET pos=?, name=? WHERE project_id=? AND id=?`, r.pos, r.name, r.project, r.id); err != nil {
				return err
			}
			continue
		}
		if _, err := tx.Exec(putRequest, r.project, r.id, r.pos, r.name, string(r.body), h, now); err != nil {
			return err
		}
	}
	for key := range old {
		if !keep[key] {
			p, id, _ := strings.Cut(key, "\x00")
			if _, err := tx.Exec(`DELETE FROM requests WHERE project_id=? AND id=?`, p, id); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

func mustMarshal(v any) json.RawMessage { b, _ := json.Marshal(v); return b }

// Workspace returns the workspace JSON with the saved requests put back into their projects.
func (d *DB) Workspace() ([]byte, error) {
	b, err := d.sealedWorkspace()
	if err != nil {
		return nil, err
	}
	b, lost, err := d.box.OpenJSON(b)
	d.lost.Store(int64(lost))
	return b, err
}

// sealedWorkspace returns the workspace JSON as it is stored, with its secrets encrypted.
func (d *DB) sealedWorkspace() ([]byte, error) {
	var meta string
	err := d.db.QueryRow(`SELECT v FROM meta WHERE k='workspace'`).Scan(&meta)
	if errors.Is(err, sql.ErrNoRows) {
		return []byte("{}"), nil
	}
	if err != nil {
		return nil, err
	}
	var top raw
	if err := json.Unmarshal([]byte(meta), &top); err != nil {
		return nil, err
	}
	var projects []raw
	if p, ok := top["projects"]; ok {
		if err := json.Unmarshal(p, &projects); err != nil {
			return nil, err
		}
	}
	rs, err := d.db.Query(`SELECT project_id, body FROM requests ORDER BY project_id, pos`)
	if err != nil {
		return nil, err
	}
	defer rs.Close()
	by := map[string][]json.RawMessage{}
	for rs.Next() {
		var p, body string
		if err := rs.Scan(&p, &body); err != nil {
			return nil, err
		}
		by[p] = append(by[p], json.RawMessage(body))
	}
	for _, p := range projects {
		pid, _ := rawID(mustMarshal(p))
		reqs := by[pid]
		if reqs == nil {
			reqs = []json.RawMessage{}
		}
		p["requests"] = mustMarshal(reqs)
	}
	if projects != nil {
		top["projects"] = mustMarshal(projects)
	}
	return json.Marshal(top)
}

// LoadWorkspace reads a workspace for the command line tools: the file if it exists, else the database next to it.
// A project folder or bundle (see package projfile) is loaded as a workspace holding just that project.
func LoadWorkspace(path string) (*suite.Workspace, error) {
	if projfile.IsProjectPath(path) {
		b, err := projfile.WorkspaceJSON(path)
		if err != nil {
			return nil, err
		}
		var ws suite.Workspace
		if err := jsonx.Unmarshal(b, &ws); err != nil {
			return nil, err
		}
		return &ws, nil
	}
	if _, err := os.Stat(path); err == nil {
		return suite.LoadWorkspace(path)
	}
	dir := filepath.Dir(path)
	if _, err := os.Stat(filepath.Join(dir, DBFile)); err != nil {
		return suite.LoadWorkspace(path) // report the missing file
	}
	d, err := Open(dir)
	if err != nil {
		return nil, err
	}
	defer d.Close()
	return d.Suite()
}

// Suite returns the stored workspace as the typed model used by the runners.
func (d *DB) Suite() (*suite.Workspace, error) {
	b, err := d.Workspace()
	if err != nil {
		return nil, err
	}
	var ws suite.Workspace
	if err := jsonx.Unmarshal(b, &ws); err != nil {
		return nil, err
	}
	ws.LostSecrets = d.LostSecrets()
	return &ws, nil
}

// ---- history ----

type Entry struct {
	ID          int64             `json:"id"`
	Time        string            `json:"time"`
	ProjectID   string            `json:"projectId"`
	RequestID   string            `json:"requestId"`
	RequestName string            `json:"requestName"`
	Endpoint    string            `json:"endpoint"`
	Action      string            `json:"action"`
	SOAPVersion string            `json:"soapVersion"`
	Status      int               `json:"status"`
	DurationMs  int64             `json:"durationMs"`
	Fault       bool              `json:"fault"`
	Error       string            `json:"error,omitempty"`
	ReqBody     string            `json:"reqBody,omitempty"`
	ReqHeaders  map[string]string `json:"reqHeaders,omitempty"`
	RespHeaders map[string]string `json:"respHeaders,omitempty"`
	RespBody    string            `json:"respBody,omitempty"`
	Truncated   bool              `json:"truncated,omitempty"`
	Locked      bool              `json:"locked,omitempty"` // the request cannot be decrypted right now
	Filled      bool              `json:"-"`                // variables were filled in, so the request is encrypted
}

func clip(s string) (string, bool) {
	if len(s) <= maxBodyStored {
		return s, false
	}
	return s[:maxBodyStored], true
}

// scrub returns headers for the database, without the ones that carry credentials.
func scrub(h map[string]string) string {
	out := map[string]string{}
	for k, v := range h {
		if !secrets.SecretHeader(k, v) {
			out[k] = v
		}
	}
	b, _ := json.Marshal(out)
	return string(b)
}

// AddHistory records a sent request and what came back, then trims old rows.
func (d *DB) AddHistory(e Entry) error {
	_, keep := d.HistorySettings()
	return d.AddHistoryKeep(e, keep)
}

// HistorySettings returns whether sends are recorded and how many are kept (0: the default), as set in the interface.
func (d *DB) HistorySettings() (on bool, keep int) {
	var off, n sql.NullString
	_ = d.db.QueryRow(`SELECT json_extract(v,'$.settings.history') = 0, json_extract(v,'$.settings.historyKeep') FROM meta WHERE k='workspace'`).Scan(&off, &n)
	k, _ := strconv.ParseFloat(n.String, 64)
	return off.String != "1", int(k)
}

// AddHistoryKeep is AddHistory keeping at most keep entries (0 = the default of 5000).
func (d *DB) AddHistoryKeep(e Entry, keep int) error {
	if keep <= 0 || keep > 100000 {
		keep = maxHistoryRows
	}
	if e.Time == "" {
		e.Time = time.Now().Format(time.RFC3339)
	}
	rb, t1 := clip(secrets.HidePasswords(e.ReqBody))
	pb, t2 := clip(e.RespBody)
	trunc := t1 || t2
	if bare := secrets.StripText("endpoint", e.Endpoint); bare != e.Endpoint {
		e.Error, e.Endpoint = strings.ReplaceAll(e.Error, e.Endpoint, bare), bare
	}
	rh := scrub(e.ReqHeaders)
	if e.Filled || secrets.Holds("body", rb) {
		var err error
		if rb, err = d.sealHistory(rb); err == nil {
			rh, err = d.sealHistory(rh)
		}
		if err != nil {
			return err
		}
	}
	_, err := d.db.Exec(`INSERT INTO history(ts,project_id,request_id,request_name,endpoint,action,soap_version,status,duration_ms,fault,error,req_body,req_headers,resp_headers,resp_body,truncated,bytes)
VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		e.Time, e.ProjectID, e.RequestID, e.RequestName, e.Endpoint, e.Action, e.SOAPVersion, e.Status, e.DurationMs, b2i(e.Fault), e.Error,
		rb, rh, scrub(e.RespHeaders), pb, b2i(trunc), len(rb)+len(pb))
	if err != nil {
		return err
	}
	_, _ = d.db.Exec(`DELETE FROM history WHERE id NOT IN (SELECT id FROM history ORDER BY id DESC LIMIT ?)`, keep)
	for i := 0; i < 20; i++ { // cap the total size
		var sum int64
		if d.db.QueryRow(`SELECT COALESCE(SUM(bytes),0) FROM history`).Scan(&sum) != nil || sum <= maxHistoryByte {
			break
		}
		_, _ = d.db.Exec(`DELETE FROM history WHERE id IN (SELECT id FROM history ORDER BY id LIMIT 100)`)
	}
	return nil
}

const historySealed = "historySealed" // meta key: the history has encrypted requests

func (d *DB) sealHistory(s string) (string, error) {
	if v, err := d.Meta(historySealed); err != nil || v == "" {
		if err := d.SetMeta(historySealed, "1"); err != nil {
			return "", err
		}
	}
	return d.box.Seal(s)
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

type Query struct {
	RequestID string
	ProjectID string
	Text      string
	Limit     int
	Offset    int
}

// ListHistory returns newest first, without the bodies.
func (d *DB) ListHistory(q Query) ([]Entry, error) {
	if q.Limit <= 0 || q.Limit > 500 {
		q.Limit = 100
	}
	where, args := []string{"1=1"}, []any{}
	if q.RequestID != "" {
		where, args = append(where, "request_id=?"), append(args, q.RequestID)
	}
	if q.ProjectID != "" {
		where, args = append(where, "project_id=?"), append(args, q.ProjectID)
	}
	if t := strings.TrimSpace(q.Text); t != "" {
		like := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(t) + "%"
		where = append(where, `(endpoint LIKE ? ESCAPE '\' OR request_name LIKE ? ESCAPE '\' OR action LIKE ? ESCAPE '\' OR error LIKE ? ESCAPE '\' OR resp_body LIKE ? ESCAPE '\')`)
		args = append(args, like, like, like, like, like)
	}
	args = append(args, q.Limit, q.Offset)
	rs, err := d.db.Query(`SELECT id,ts,project_id,request_id,request_name,endpoint,action,soap_version,status,duration_ms,fault,error FROM history WHERE `+
		strings.Join(where, " AND ")+` ORDER BY id DESC LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rs.Close()
	out := []Entry{}
	for rs.Next() {
		var e Entry
		var f int
		if err := rs.Scan(&e.ID, &e.Time, &e.ProjectID, &e.RequestID, &e.RequestName, &e.Endpoint, &e.Action, &e.SOAPVersion, &e.Status, &e.DurationMs, &f, &e.Error); err != nil {
			return nil, err
		}
		e.Fault = f != 0
		out = append(out, e)
	}
	return out, rs.Err()
}

// GetHistory returns one entry with its bodies.
func (d *DB) GetHistory(id int64) (*Entry, error) {
	var e Entry
	var f, t int
	var rh, ph string
	err := d.db.QueryRow(`SELECT id,ts,project_id,request_id,request_name,endpoint,action,soap_version,status,duration_ms,fault,error,req_body,req_headers,resp_headers,resp_body,truncated FROM history WHERE id=?`, id).
		Scan(&e.ID, &e.Time, &e.ProjectID, &e.RequestID, &e.RequestName, &e.Endpoint, &e.Action, &e.SOAPVersion, &e.Status, &e.DurationMs, &f, &e.Error, &e.ReqBody, &rh, &ph, &e.RespBody, &t)
	if err != nil {
		return nil, err
	}
	e.Fault, e.Truncated = f != 0, t != 0
	if e.ReqBody, err = d.box.Unseal(e.ReqBody); err == nil {
		rh, err = d.box.Unseal(rh)
	}
	e.Locked = err != nil
	_ = json.Unmarshal([]byte(rh), &e.ReqHeaders)
	_ = json.Unmarshal([]byte(ph), &e.RespHeaders)
	return &e, nil
}

// DeleteHistory removes one entry (id > 0), or every entry of a request, or everything.
func (d *DB) DeleteHistory(id int64, requestID string) error {
	var err error
	switch {
	case id > 0:
		_, err = d.db.Exec(`DELETE FROM history WHERE id=?`, id)
	case requestID != "":
		_, err = d.db.Exec(`DELETE FROM history WHERE request_id=?`, requestID)
	default:
		_, err = d.db.Exec(`DELETE FROM history`)
	}
	return err
}
