package server

// Project files: export a project as a folder (linked: every save writes it) or a single bundle file, import
// folders, bundles and SoapUI projects, and reload a linked folder after it changed (for example a git pull).

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/soapdeck/soapdeck/internal/jsonx"
	"github.com/soapdeck/soapdeck/internal/projfile"
	"github.com/soapdeck/soapdeck/internal/soapui"
	"github.com/soapdeck/soapdeck/internal/wsdl"
)

const linkKey = "link:" // meta key prefix: folder hash after SoapDeck last wrote or read it

type linkState struct {
	mu   sync.Mutex
	docs map[string][]string // local WSDL source -> documents it reads (cached: loading costs)
	errs map[string]string   // project id -> last sync error
}

func str(m map[string]any, k string) string { s, _ := m[k].(string); return s }

func decodeBody(r *http.Request, v any) error {
	return jsonx.Decode(io.LimitReader(r.Body, 64<<20), v)
}

// manifestFor builds the shareable manifest of a project: secrets out, local WSDL files copied in.
func (s *Server) manifestFor(project map[string]any, profiles []map[string]any) (*projfile.Manifest, []string) {
	m := projfile.Build(project, profiles)
	left := m.LeftIn()
	src := str(m.Project, "source")
	if src == "" || strings.HasPrefix(src, "<") || strings.Contains(src, "://") || strings.Contains(src, "${") {
		return m, left
	}
	s.links.mu.Lock()
	docs, ok := s.links.docs[src]
	s.links.mu.Unlock()
	if !ok {
		d, err := wsdl.Load(src, nil)
		if err != nil { // copy only what is a WSDL: the path may come from an imported project and name any file
			return m, append(left, "WSDL not copied: "+err.Error())
		}
		docs = d.Documents
		s.links.mu.Lock()
		s.links.docs[src] = docs
		s.links.mu.Unlock()
	}
	return m, append(left, m.EmbedLocalWSDL(docs)...)
}

func (s *Server) linkHash(id string) string { v, _ := s.DB.Meta(linkKey + id); return v }

func (s *Server) setLinkHash(id, dir string) { _ = s.DB.SetMeta(linkKey+id, projfile.Hash(dir)) }

// syncLinked writes every project that has a folder. A folder changed outside SoapDeck since it was last
// written or read is left alone, so a git pull is never overwritten; the UI offers to reload it.
func (s *Server) syncLinked(wsJSON []byte) {
	var w struct {
		Projects []map[string]any `json:"projects"`
		Profiles []map[string]any `json:"profiles"`
	}
	if json.Unmarshal(wsJSON, &w) != nil {
		return
	}
	for _, p := range w.Projects {
		dir, id := str(p, "file"), str(p, "id")
		if dir == "" || id == "" {
			continue
		}
		if known, now := s.linkHash(id), projfile.Hash(dir); known != "" && now != known {
			continue // changed outside: status reports it
		}
		m, _ := s.manifestFor(p, w.Profiles)
		err := projfile.WriteDir(dir, m)
		s.links.mu.Lock()
		if err != nil {
			s.links.errs[id] = err.Error()
		} else {
			delete(s.links.errs, id)
		}
		s.links.mu.Unlock()
		if err == nil {
			s.setLinkHash(id, dir)
		}
	}
}

// projectExport: {project, profiles, format: "bundle" | "folder", path}.
func (s *Server) projectExport(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Project  map[string]any   `json:"project"`
		Profiles []map[string]any `json:"profiles"`
		Format   string           `json:"format"`
		Path     string           `json:"path"`
	}
	if err := decodeBody(r, &in); err != nil || in.Project == nil {
		jsonErr(w, 400, "send a project")
		return
	}
	m, warnings := s.manifestFor(in.Project, in.Profiles)
	out := map[string]any{"secretsRemoved": m.SecretsRemoved, "warnings": warnings}
	switch in.Format {
	case "bundle":
		out["content"] = string(m.Bundle())
		out["name"] = safeName(str(in.Project, "name")) + projfile.BundleExt
	case "folder":
		dir := strings.TrimSpace(in.Path)
		if dir == "" || !filepath.IsAbs(dir) {
			jsonErr(w, 400, "give the full path of a folder")
			return
		}
		if st, err := os.Stat(dir); err == nil && st.IsDir() {
			if ents, _ := os.ReadDir(dir); len(ents) > 0 && !projfile.IsProjectPath(dir) {
				if _, err := os.Stat(filepath.Join(dir, projfile.ManifestName)); err != nil {
					// a non-empty folder that is not a project: use a subfolder named after the project
					dir = filepath.Join(dir, safeName(str(in.Project, "name")))
				}
			}
		}
		if projfile.IsProjectPath(dir) {
			if old, err := projfile.Read(dir); err == nil && str(old.Project, "id") != str(in.Project, "id") {
				jsonErr(w, 409, fmt.Sprintf("%s already holds another project (%s)", dir, str(old.Project, "name")))
				return
			}
		}
		if err := projfile.WriteDir(dir, m); err != nil {
			jsonErr(w, 500, err.Error())
			return
		}
		s.setLinkHash(str(in.Project, "id"), dir)
		out["path"] = dir
	default:
		jsonErr(w, 400, "format must be bundle or folder")
		return
	}
	jsonOut(w, out)
}

func safeName(n string) string {
	n = strings.Map(func(r rune) rune {
		if strings.ContainsRune(`<>:"/\|?*`, r) || r < 32 {
			return '-'
		}
		return r
	}, strings.TrimSpace(n))
	if n == "" || n == "." || n == ".." {
		n = "project"
	}
	return n
}

type imported struct {
	Project  map[string]any   `json:"project"`
	Profiles []map[string]any `json:"profiles"`
}

// extractFiles puts a bundle's or SoapUI project's WSDL files in the data folder and points the project at them.
func (s *Server) extractFiles(m *projfile.Manifest) error {
	if len(m.Files) == 0 {
		return nil
	}
	idb := make([]byte, 6)
	_, _ = rand.Read(idb)
	root := filepath.Join(s.DataDir, "wsdl", hex.EncodeToString(idb))
	for rel, text := range m.Files {
		clean, err := cleanRel(rel)
		if err != nil {
			return err
		}
		dst := filepath.Join(root, filepath.FromSlash(clean))
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(dst, []byte(text), 0o600); err != nil {
			return err
		}
	}
	if src := str(m.Project, "source"); src != "" && !strings.Contains(src, "://") && !filepath.IsAbs(src) {
		m.Project["source"] = filepath.Join(root, filepath.FromSlash(src))
	}
	m.Files = nil
	return nil
}

// projectImport: {path} (folder, soapdeck.json, bundle or SoapUI project file) or {content, name} (an uploaded file).
func (s *Server) projectImport(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	if err := decodeBody(r, &in); err != nil {
		jsonErr(w, 400, err.Error())
		return
	}
	var data []byte
	linkDir := ""
	path := strings.Trim(strings.TrimSpace(in.Path), `"`)
	switch {
	case path != "" && projfile.IsProjectPath(path):
		m, err := projfile.Read(path)
		if err != nil {
			jsonErr(w, 422, err.Error())
			return
		}
		if st, _ := os.Stat(path); st != nil && st.IsDir() {
			linkDir = path
		} else if filepath.Base(path) == projfile.ManifestName {
			linkDir = filepath.Dir(path)
		}
		s.importManifests(w, []*projfile.Manifest{m}, nil, nil, linkDir)
		return
	case path != "":
		st, err := os.Stat(path)
		if err != nil {
			jsonErr(w, 404, err.Error())
			return
		}
		if st.IsDir() {
			jsonErr(w, 422, "this folder has no "+projfile.ManifestName+": pick a SoapDeck project folder, a .soapdeck.json bundle or a SoapUI project XML file")
			return
		}
		if data, err = os.ReadFile(path); err != nil {
			jsonErr(w, 422, err.Error())
			return
		}
	default:
		data = []byte(in.Content)
	}
	if len(data) == 0 {
		jsonErr(w, 400, "give a path or a file")
		return
	}
	if soapui.Is(data) {
		res, err := soapui.Convert(data)
		if err != nil {
			jsonErr(w, 422, err.Error())
			return
		}
		s.importManifests(w, res.Projects, res.Envs, res.Warnings, "")
		return
	}
	m, err := projfile.Parse(data)
	if err != nil {
		jsonErr(w, 422, "not a SoapDeck project or SoapUI project: "+err.Error())
		return
	}
	s.importManifests(w, []*projfile.Manifest{m}, nil, nil, "")
}

func (s *Server) importManifests(w http.ResponseWriter, ms []*projfile.Manifest, envs []map[string]any, warnings []string, linkDir string) {
	out := struct {
		Projects       []imported       `json:"projects"`
		Envs           []map[string]any `json:"envs"`
		Warnings       []string         `json:"warnings"`
		SecretsMissing []string         `json:"secretsMissing"`
	}{Envs: envs, Warnings: warnings}
	for _, m := range ms {
		if err := s.extractFiles(m); err != nil {
			jsonErr(w, 500, err.Error())
			return
		}
		delete(m.Project, "file") // only a folder the user picked is ever written to
		if projfile.NeedsSourceReview(m.Project) {
			m.Project["sourceReview"] = true
		}
		if linkDir != "" {
			abs, _ := filepath.Abs(linkDir)
			m.Project["file"] = abs
			s.setLinkHash(str(m.Project, "id"), abs)
		}
		out.SecretsMissing = append(out.SecretsMissing, m.SecretsRemoved...)
		out.Projects = append(out.Projects, imported{m.Project, m.Profiles})
	}
	jsonOut(w, out)
}

// projectReload: {project} (the current copy) -> the project as its folder holds it now, with local secrets kept.
// When requests go to other servers than before, the answer is {review, moved} instead: what moved, for the user to look
// at. Sending review back as "agreed" reloads the project, unless something else has moved by then.
func (s *Server) projectReload(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Project map[string]any `json:"project"`
		Agreed  string         `json:"agreed"`
	}
	if err := decodeBody(r, &in); err != nil || in.Project == nil {
		jsonErr(w, 400, "send the project")
		return
	}
	dir := str(in.Project, "file")
	if dir == "" {
		jsonErr(w, 400, "this project has no folder")
		return
	}
	m, err := projfile.Read(dir)
	if err != nil {
		jsonErr(w, 422, err.Error())
		return
	}
	if id := str(m.Project, "id"); id != "" && id != str(in.Project, "id") {
		jsonErr(w, 409, "the folder now holds a different project ("+str(m.Project, "name")+")")
		return
	}
	projfile.DropSpellings(m.Project)
	projfile.RestoreSecrets(m.Project, in.Project)
	profiles, err := s.profilesWith(m.Profiles)
	if err != nil {
		jsonErr(w, 500, err.Error())
		return
	}
	if moved := projfile.MovedRequests(m.Project, in.Project, profiles); len(moved) > 0 {
		if review := projfile.Agreement(moved); in.Agreed != review {
			jsonOut(w, map[string]any{"review": review, "moved": moved})
			return
		}
	}
	m.Project["id"], m.Project["file"] = str(in.Project, "id"), dir
	changed := str(m.Project, "source") != str(in.Project, "source") || str(m.Project, "remoteSource") != str(in.Project, "remoteSource")
	if projfile.NeedsSourceReview(m.Project) && (changed || in.Project["sourceReview"] == true) {
		m.Project["sourceReview"] = true
	}
	s.setLinkHash(str(in.Project, "id"), dir)
	jsonOut(w, imported{m.Project, m.Profiles})
}

// profilesWith returns the user's connection profiles by id, and those of a project that the user does not have yet.
func (s *Server) profilesWith(more []map[string]any) (map[string]map[string]any, error) {
	b, err := s.DB.Workspace()
	if err != nil {
		return nil, err
	}
	var ws struct {
		Profiles []map[string]any `json:"profiles"`
	}
	_ = json.Unmarshal(b, &ws)
	out := map[string]map[string]any{}
	for _, pr := range append(ws.Profiles, more...) {
		if id := str(pr, "id"); id != "" && out[id] == nil {
			out[id] = pr
		}
	}
	return out, nil
}

// projectStatus reports each linked project's folder: ok, changed (outside SoapDeck), missing, or a write error.
func (s *Server) projectStatus(w http.ResponseWriter, r *http.Request) {
	b, err := s.DB.Workspace()
	if err != nil {
		jsonErr(w, 500, err.Error())
		return
	}
	var ws struct {
		Projects []map[string]any `json:"projects"`
	}
	_ = json.Unmarshal(b, &ws)
	out := map[string]map[string]string{}
	for _, p := range ws.Projects {
		dir, id := str(p, "file"), str(p, "id")
		if dir == "" {
			continue
		}
		st := map[string]string{"state": "ok", "path": dir}
		now := projfile.Hash(dir)
		s.links.mu.Lock()
		e := s.links.errs[id]
		s.links.mu.Unlock()
		switch {
		case now == "":
			st["state"] = "missing"
		case e != "":
			st["state"], st["message"] = "error", e
		case now != s.linkHash(id):
			st["state"] = "changed"
		}
		out[id] = st
	}
	jsonOut(w, out)
}
