// Package projfile reads and writes SoapDeck project files, so projects can live in git and be shared.
//
// A project folder holds soapdeck.json (the project, its connection profiles and suites, pretty-printed with
// sorted keys so diffs stay small), one requests/<name>.xml file per request body, and wsdl/ with copies of
// local WSDL/XSD files, and scripts/<suite>-<case>-<step>.js for JavaScript. A bundle is the same manifest as one .soapdeck.json file, with bodies and WSDL files
// inline. Secrets (passwords, tokens, private keys) are never written: they stay in the local database.
package projfile

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/soapdeck/soapdeck/internal/secrets"
)

const (
	ManifestName = "soapdeck.json"
	BundleExt    = ".soapdeck.json"
	Format       = "soapdeck-project"
	Version      = 1
)

// Manifest is the content of soapdeck.json, and of a bundle.
type Manifest struct {
	Format   string           `json:"format"`
	Version  int              `json:"version"`
	Project  map[string]any   `json:"project"`
	Profiles []map[string]any `json:"profiles,omitempty"`
	// Files holds WSDL/XSD text by path relative to the project ("wsdl/calc.wsdl"). Only bundles carry it;
	// a folder has the real files.
	Files map[string]string `json:"files,omitempty"`
	// SecretsRemoved lists where secrets were left out, so the receiver knows what to fill in.
	SecretsRemoved []string `json:"secretsRemoved,omitempty"`
}

// secretHeaderValue reports whether m is a {k, v} header carrying a literal credential (not a ${variable}).
func secretHeaderValue(m map[string]any) bool {
	k, _ := m["k"].(string)
	v, _ := m["v"].(string)
	return k != "" && v != "" && secrets.IsSecretHeader(k) && !strings.Contains(v, "${")
}

// transient fields are UI state that does not belong in a shared file.
var transient = []string{"loadError", "file"}

func clone(v any) any {
	b, _ := json.Marshal(v)
	var out any
	_ = json.Unmarshal(b, &out)
	return out
}

func cloneMap(m map[string]any) map[string]any {
	c, _ := clone(m).(map[string]any)
	if c == nil {
		c = map[string]any{}
	}
	return c
}

func str(m map[string]any, k string) string { s, _ := m[k].(string); return s }

func list(m map[string]any, k string) []any { l, _ := m[k].([]any); return l }

// StripSecrets blanks every secret value in v (in place) and returns where they were, as readable paths.
func StripSecrets(v any, at string) []string {
	var found []string
	switch t := v.(type) {
	case map[string]any:
		if secretHeaderValue(t) {
			found = append(found, at+".header "+t["k"].(string))
			t["v"] = ""
		}
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if s, ok := t[k].(string); ok && secrets.IsSecretKey(k) {
				if s != "" {
					found = append(found, at+"."+k)
					delete(t, k)
				}
				continue
			}
			found = append(found, StripSecrets(t[k], at+"."+k)...)
		}
	case []any:
		for i, e := range t {
			label := fmt.Sprint(i)
			if m, ok := e.(map[string]any); ok && str(m, "name") != "" {
				label = str(m, "name")
			}
			found = append(found, StripSecrets(e, fmt.Sprintf("%s[%s]", at, label))...)
		}
	}
	return found
}

// RestoreSecrets copies secret values from old into dst wherever dst has none, matching list items by "id"
// (or position). Reloading a project from its folder uses it, so local passwords survive a git pull.
func RestoreSecrets(dst, old any) {
	switch d := dst.(type) {
	case map[string]any:
		o, ok := old.(map[string]any)
		if !ok {
			return
		}
		if dk, _ := d["k"].(string); dk != "" && dk == o["k"] && d["v"] == "" && secretHeaderValue(o) {
			d["v"] = o["v"]
		}
		for k, ov := range o {
			if s, isStr := ov.(string); isStr && secrets.IsSecretKey(k) {
				if cur, _ := d[k].(string); cur == "" && s != "" {
					d[k] = s
				}
				continue
			}
			if dv, ok := d[k]; ok {
				RestoreSecrets(dv, ov)
			}
		}
	case []any:
		o, ok := old.([]any)
		if !ok {
			return
		}
		byID := map[string]any{}
		for _, e := range o {
			if m, ok := e.(map[string]any); ok && str(m, "id") != "" {
				byID[str(m, "id")] = m
			}
		}
		for i, e := range d {
			if m, ok := e.(map[string]any); ok && str(m, "id") != "" {
				if om, ok := byID[str(m, "id")]; ok {
					RestoreSecrets(m, om)
				}
				continue
			}
			if i < len(o) {
				RestoreSecrets(e, o[i])
			}
		}
	}
}

// Build makes a manifest from a project and the workspace's connection profiles. Only the profiles the
// project uses are included. The inputs are not modified; secrets and UI state are left out of the copy.
func Build(project map[string]any, profiles []map[string]any) *Manifest {
	p := cloneMap(project)
	for _, k := range transient {
		delete(p, k)
	}
	used := map[string]bool{}
	if id := str(p, "profileId"); id != "" {
		used[id] = true
	}
	for _, r := range list(p, "requests") {
		if m, ok := r.(map[string]any); ok {
			if id := str(m, "profileId"); id != "" && id != "-" {
				used[id] = true
			}
		}
	}
	m := &Manifest{Format: Format, Version: Version, Project: p}
	m.SecretsRemoved = StripSecrets(p, "project")
	for _, pr := range profiles {
		if used[str(pr, "id")] {
			c := cloneMap(pr)
			m.SecretsRemoved = append(m.SecretsRemoved, StripSecrets(c, "profiles["+str(c, "name")+"]")...)
			m.Profiles = append(m.Profiles, c)
		}
	}
	return m
}

func isRemote(s string) bool {
	s = strings.ToLower(strings.TrimSpace(s))
	return strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "<")
}

// EmbedLocalWSDL copies a local WSDL source into m.Files and points the project at the copy, so the
// project works on another machine. docs are the local files the WSDL loader read (root first); files
// outside the root's folder cannot be placed relative to it and are reported instead.
func (m *Manifest) EmbedLocalWSDL(docs []string) (warnings []string) {
	src := str(m.Project, "source")
	if src == "" || isRemote(src) || strings.HasPrefix(filepath.ToSlash(src), "wsdl/") {
		return nil
	}
	root := filepath.Dir(src)
	if m.Files == nil {
		m.Files = map[string]string{}
	}
	if len(docs) == 0 {
		docs = []string{src}
	}
	for _, d := range docs {
		if isRemote(d) {
			continue
		}
		rel, err := filepath.Rel(root, d)
		if err != nil || strings.HasPrefix(rel, "..") {
			warnings = append(warnings, "not copied (outside the WSDL's folder): "+d)
			continue
		}
		b, err := os.ReadFile(d)
		if err != nil {
			warnings = append(warnings, "not copied: "+err.Error())
			continue
		}
		m.Files["wsdl/"+filepath.ToSlash(rel)] = string(b)
	}
	if _, ok := m.Files["wsdl/"+filepath.Base(src)]; ok {
		m.Project["source"] = "wsdl/" + filepath.Base(src)
	}
	return warnings
}

func marshal(v any) []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
	return buf.Bytes()
}

// Bundle is the single-file form: bodies and WSDL files inline.
func (m *Manifest) Bundle() []byte { return marshal(m) }

var slugRe = regexp.MustCompile(`[^a-z0-9]+`)

func slug(s string) string {
	s = strings.Trim(slugRe.ReplaceAllString(strings.ToLower(s), "-"), "-")
	if len(s) > 60 {
		s = strings.TrimRight(s[:60], "-")
	}
	if s == "" {
		s = "request"
	}
	return s
}

// writeIfChanged avoids touching files whose content is the same, so editors and git see no change.
func writeIfChanged(p string, b []byte) error {
	if old, err := os.ReadFile(p); err == nil && bytes.Equal(old, b) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return os.WriteFile(p, b, 0o644)
}

// WriteDir writes the manifest as a project folder. Request bodies go to requests/*.xml and m.Files to real
// files; request files that no longer belong to a request are removed.
func WriteDir(dir string, m *Manifest) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	out := *m
	out.Project = cloneMap(m.Project)
	out.Files = nil
	if src := str(out.Project, "source"); src != "" && !isRemote(src) {
		if rel, err := filepath.Rel(dir, src); err == nil && !strings.HasPrefix(rel, "..") && filepath.IsAbs(src) {
			out.Project["source"] = filepath.ToSlash(rel)
		}
	}
	keep := map[string]bool{}
	for _, r := range list(out.Project, "requests") {
		rm, ok := r.(map[string]any)
		if !ok {
			continue
		}
		body, _ := rm["body"].(string)
		name := "requests/" + slug(str(rm, "name")) + ".xml"
		for i := 2; keep[name]; i++ {
			name = fmt.Sprintf("requests/%s-%d.xml", slug(str(rm, "name")), i)
		}
		keep[name] = true
		delete(rm, "body")
		rm["bodyFile"] = name
		if !strings.HasSuffix(body, "\n") {
			body += "\n"
		}
		if err := writeIfChanged(filepath.Join(dir, filepath.FromSlash(name)), []byte(body)); err != nil {
			return err
		}
	}
	for rel, text := range m.Files {
		clean := path.Clean("/" + rel)[1:]
		if clean == "" || strings.HasPrefix(clean, "..") {
			return fmt.Errorf("unsafe file name %q", rel)
		}
		if err := writeIfChanged(filepath.Join(dir, filepath.FromSlash(clean)), []byte(text)); err != nil {
			return err
		}
	}
	if err := forEachScript(out.Project, func(owner map[string]any, key, label string) error {
		code, _ := owner[key].(string)
		name := "scripts/" + slug(label) + ".js"
		for i := 2; keep[name]; i++ {
			name = fmt.Sprintf("scripts/%s-%d.js", slug(label), i)
		}
		keep[name] = true
		delete(owner, key)
		owner[key+"File"] = name
		if !strings.HasSuffix(code, "\n") {
			code += "\n"
		}
		return writeIfChanged(filepath.Join(dir, filepath.FromSlash(name)), []byte(code))
	}); err != nil {
		return err
	}
	for _, sub := range []struct{ dir, ext string }{{"requests", ".xml"}, {"scripts", ".js"}} {
		if ents, err := os.ReadDir(filepath.Join(dir, sub.dir)); err == nil {
			for _, e := range ents {
				if !e.IsDir() && strings.HasSuffix(e.Name(), sub.ext) && !keep[sub.dir+"/"+e.Name()] {
					_ = os.Remove(filepath.Join(dir, sub.dir, e.Name()))
				}
			}
		}
	}
	return writeIfChanged(filepath.Join(dir, ManifestName), marshal(&out))
}

// Read loads a project folder (or its soapdeck.json) or a bundle file. For a folder, request bodies are read
// back and a relative WSDL source becomes an absolute path inside the folder.
func Read(p string) (*Manifest, error) {
	st, err := os.Stat(p)
	if err != nil {
		return nil, err
	}
	dir := ""
	file := p
	if st.IsDir() {
		dir, file = p, filepath.Join(p, ManifestName)
	} else if filepath.Base(p) == ManifestName {
		dir = filepath.Dir(p)
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	m, err := Parse(b)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	if dir == "" {
		return m, nil
	}
	abs, _ := filepath.Abs(dir)
	for _, r := range list(m.Project, "requests") {
		rm, ok := r.(map[string]any)
		if !ok {
			continue
		}
		if bf := str(rm, "bodyFile"); bf != "" {
			clean := path.Clean("/" + bf)[1:]
			body, err := os.ReadFile(filepath.Join(abs, filepath.FromSlash(clean)))
			if err != nil {
				return nil, fmt.Errorf("request %q: %w", str(rm, "name"), err)
			}
			rm["body"] = strings.TrimSuffix(string(body), "\n")
			delete(rm, "bodyFile")
		}
	}
	if err := forEachScriptFile(m.Project, func(owner map[string]any, key, file string) error {
		clean := path.Clean("/" + file)[1:]
		code, err := os.ReadFile(filepath.Join(abs, filepath.FromSlash(clean)))
		if err != nil {
			return fmt.Errorf("script %s: %w", file, err)
		}
		owner[key] = strings.TrimSuffix(string(code), "\n")
		delete(owner, key+"File")
		return nil
	}); err != nil {
		return nil, err
	}
	if src := str(m.Project, "source"); src != "" && !isRemote(src) && !filepath.IsAbs(src) {
		m.Project["source"] = filepath.Join(abs, filepath.FromSlash(src))
	}
	return m, nil
}

// Parse decodes a manifest or bundle and checks it is one.
func Parse(b []byte) (*Manifest, error) {
	var m Manifest
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	if m.Format != Format {
		return nil, errors.New("not a SoapDeck project file")
	}
	if m.Version > Version {
		return nil, fmt.Errorf("project file version %d is newer than this SoapDeck understands (%d)", m.Version, Version)
	}
	if m.Project == nil {
		return nil, errors.New("project file has no project")
	}
	return &m, nil
}

// Hash fingerprints a project folder (manifest and request files), to notice changes made outside SoapDeck,
// for example by a git pull. A missing folder hashes to "".
func Hash(dir string) string {
	b, err := os.ReadFile(filepath.Join(dir, ManifestName))
	if err != nil {
		return ""
	}
	h := sha256.New()
	h.Write(b)
	for _, sub := range []string{"requests", "scripts"} {
		if ents, err := os.ReadDir(filepath.Join(dir, sub)); err == nil {
			for _, e := range ents { // ReadDir sorts by name
				if c, err := os.ReadFile(filepath.Join(dir, sub, e.Name())); err == nil {
					h.Write([]byte(sub + "/" + e.Name()))
					h.Write(c)
				}
			}
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// IsProjectPath reports whether p is a project folder, its soapdeck.json, or a bundle file.
func IsProjectPath(p string) bool {
	if st, err := os.Stat(p); err == nil && st.IsDir() {
		_, err := os.Stat(filepath.Join(p, ManifestName))
		return err == nil
	}
	return filepath.Base(p) == ManifestName || strings.HasSuffix(strings.ToLower(p), BundleExt)
}

// WorkspaceJSON turns a project path into workspace JSON holding just that project and its profiles, so the
// CLI (soapdeck test, load, mcp) can run straight from a project folder or bundle.
func WorkspaceJSON(p string) ([]byte, error) {
	m, err := Read(p)
	if err != nil {
		return nil, err
	}
	profiles := m.Profiles
	if profiles == nil {
		profiles = []map[string]any{}
	}
	return json.Marshal(map[string]any{"projects": []any{m.Project}, "profiles": profiles, "envs": []any{}})
}

// scriptKeys are the JavaScript fields of a case, and of a script step, that a project folder keeps in scripts/*.js.
var caseScriptKeys = []struct{ key, label string }{{"setupScript", "setup"}, {"teardownScript", "teardown"}}

// forEachScript calls fn for every non-empty script in the project with a readable file label
// ("<suite> <case> <step>"), in a stable order.
func forEachScript(project map[string]any, fn func(owner map[string]any, key, label string) error) error {
	for _, s := range list(project, "suites") {
		sm, ok := s.(map[string]any)
		if !ok {
			continue
		}
		for _, c := range list(sm, "cases") {
			cm, ok := c.(map[string]any)
			if !ok {
				continue
			}
			base := str(sm, "name") + " " + str(cm, "name")
			for _, k := range caseScriptKeys {
				if strings.TrimSpace(str(cm, k.key)) != "" {
					if err := fn(cm, k.key, base+" "+k.label); err != nil {
						return err
					}
				}
			}
			for _, st := range list(cm, "steps") {
				stm, ok := st.(map[string]any)
				if !ok || str(stm, "type") != "script" || strings.TrimSpace(str(stm, "script")) == "" {
					continue
				}
				label := str(stm, "name")
				if label == "" {
					label = "script"
				}
				if err := fn(stm, "script", base+" "+label); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// forEachScriptFile calls fn for every script that a project folder stored as a file (key + "File").
func forEachScriptFile(project map[string]any, fn func(owner map[string]any, key, file string) error) error {
	visit := func(owner map[string]any, key string) error {
		if f := str(owner, key+"File"); f != "" {
			return fn(owner, key, f)
		}
		return nil
	}
	for _, s := range list(project, "suites") {
		sm, _ := s.(map[string]any)
		for _, c := range list(sm, "cases") {
			cm, ok := c.(map[string]any)
			if !ok {
				continue
			}
			for _, k := range caseScriptKeys {
				if err := visit(cm, k.key); err != nil {
					return err
				}
			}
			for _, st := range list(cm, "steps") {
				if stm, ok := st.(map[string]any); ok {
					if err := visit(stm, "script"); err != nil {
						return err
					}
				}
			}
		}
	}
	return nil
}
