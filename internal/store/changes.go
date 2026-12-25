package store

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"
)

// Changes is what a window sends to save its work: only what differs from the version it knows.
type Changes struct {
	// Workspace holds everything outside the projects, and the projects that changed with their changed requests.
	Workspace json.RawMessage `json:"workspace"`
	Projects  []string        `json:"projects"` // the ids of all projects, in order
	// Requests holds, for each project in Workspace, the ids of all its requests in order.
	Requests map[string][]string `json:"requests"`
	// Same names the projects in Workspace of which only requests changed: they hold nothing but id and requests.
	Same []string `json:"same"`
}

// ErrChanges says that a set of changes makes no sense.
var ErrChanges = errors.New("the changes do not fit together")

// SaveChanges stores changes as version rev, see SaveWorkspaceFrom. If they leave out something the stored workspace does
// not have, it fails with ErrOutdated. relink names the changed projects that are saved to a folder; all is true when the
// connection profiles changed, which every folder can hold.
func (d *DB) SaveChanges(c Changes, from []string, rev string) (relink []string, all bool, err error) {
	doc, err := d.box.SealJSON(c.Workspace)
	if err != nil {
		return nil, false, err
	}
	lost := d.box.HasLost()
	if lost {
		stored, err := d.sealedWorkspace()
		if err != nil {
			return nil, false, err
		}
		if doc, _, err = d.box.KeepLost(doc, stored); err != nil {
			return nil, false, err
		}
	}
	if relink, all, err = d.writeChanges(doc, c, from, rev); err != nil {
		return nil, false, err
	}
	if lost { // how many are left
		_, err = d.Workspace()
	}
	return relink, all, err
}

func unique(ids []string) bool {
	seen := map[string]bool{}
	for _, id := range ids {
		if id == "" || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

func (d *DB) writeChanges(doc []byte, c Changes, from []string, rev string) (relink []string, all bool, err error) {
	var top raw
	if err := json.Unmarshal(doc, &top); err != nil || top == nil {
		return nil, false, ErrChanges
	}
	var changed []raw
	if p, ok := top["projects"]; ok {
		if err := json.Unmarshal(p, &changed); err != nil {
			return nil, false, err
		}
	}
	if !unique(c.Projects) {
		return nil, false, ErrChanges
	}
	own, ids := map[string]raw{}, make([]string, len(changed)) // own: the projects' own fields
	requests := make([][]json.RawMessage, len(changed))
	for i, p := range changed {
		id, _ := rawID(mustMarshal(p))
		if !slices.Contains(c.Projects, id) || slices.Contains(ids[:i], id) || !unique(c.Requests[id]) {
			return nil, false, ErrChanges
		}
		ids[i] = id
		if r, ok := p["requests"]; ok {
			if err := json.Unmarshal(r, &requests[i]); err != nil {
				return nil, false, err
			}
		}
		if !slices.Contains(c.Same, id) {
			p["requests"] = json.RawMessage("[]")
			own[id] = p
		}
	}

	tx, err := d.beginSave(from, rev)
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback()
	var meta string
	if err := tx.QueryRow(`SELECT v FROM meta WHERE k='workspace'`).Scan(&meta); errors.Is(err, sql.ErrNoRows) {
		meta = "{}"
	} else if err != nil {
		return nil, false, err
	}
	var was raw
	if err := json.Unmarshal([]byte(meta), &was); err != nil {
		return nil, false, err
	}
	var before []raw
	if p, ok := was["projects"]; ok {
		if err := json.Unmarshal(p, &before); err != nil {
			return nil, false, err
		}
	}
	stored := map[string]raw{}
	for _, p := range before {
		id, _ := rawID(mustMarshal(p))
		stored[id] = p
	}
	now := make([]raw, 0, len(c.Projects))
	for _, id := range c.Projects {
		p := own[id]
		if p == nil {
			p = stored[id]
		}
		if p == nil {
			return nil, false, ErrOutdated
		}
		now = append(now, p)
	}
	top["projects"] = mustMarshal(now)
	if _, err := tx.Exec(`INSERT INTO meta(k,v) VALUES('workspace',?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, string(mustMarshal(top))); err != nil {
		return nil, false, err
	}
	for id := range stored {
		if !slices.Contains(c.Projects, id) {
			if _, err := tx.Exec(`DELETE FROM requests WHERE project_id=?`, id); err != nil {
				return nil, false, err
			}
		}
	}
	for i, pid := range ids {
		if err := saveRequests(tx, pid, requests[i], c.Requests[pid]); err != nil {
			return nil, false, err
		}
		p := own[pid]
		if p == nil {
			p = stored[pid]
		}
		if f := p["file"]; len(f) > 0 && string(f) != `""` && string(f) != "null" {
			relink = append(relink, pid)
		}
	}
	return relink, !bytes.Equal(was["profiles"], top["profiles"]), tx.Commit()
}

// saveRequests stores the changed requests of a project, removes those that are not in order and puts the rest in order.
func saveRequests(tx *sql.Tx, pid string, changed []json.RawMessage, order []string) error {
	pos := map[string]int{}
	for i, id := range order {
		pos[id] = i
	}
	now := time.Now().UTC().Format(time.RFC3339)
	written := map[string]bool{}
	for _, r := range changed {
		id, name := rawID(r)
		at, ok := pos[id]
		if !ok || written[id] {
			return ErrChanges
		}
		written[id] = true
		if _, err := tx.Exec(putRequest, pid, id, at, name, string(r), hashOf(r), now); err != nil {
			return err
		}
	}
	rs, err := tx.Query(`SELECT id, pos FROM requests WHERE project_id=?`, pid)
	if err != nil {
		return err
	}
	at := map[string]int{}
	for rs.Next() {
		var id string
		var n int
		if err := rs.Scan(&id, &n); err != nil {
			rs.Close()
			return err
		}
		at[id] = n
	}
	rs.Close()
	if err := rs.Err(); err != nil {
		return err
	}
	for id, n := range at {
		want, ok := pos[id]
		if !ok {
			_, err = tx.Exec(`DELETE FROM requests WHERE project_id=? AND id=?`, pid, id)
		} else if n != want {
			_, err = tx.Exec(`UPDATE requests SET pos=? WHERE project_id=? AND id=?`, want, pid, id)
		}
		if err != nil {
			return fmt.Errorf("request %s: %w", id, err)
		}
	}
	for _, id := range order {
		if _, ok := at[id]; !ok {
			return ErrOutdated
		}
	}
	return nil
}
