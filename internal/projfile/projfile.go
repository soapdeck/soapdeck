// Package projfile reads and writes SoapDeck project files, so projects can live in git and be shared.
//
// A project folder holds soapdeck.json (the project, its connection profiles and suites, pretty-printed with
// sorted keys so diffs stay small), one requests/<name>.xml file per request body, and wsdl/ with copies of
// local WSDL/XSD files, and scripts/<suite>-<case>-<step>.js for JavaScript. A bundle is the same manifest as one .soapdeck.json file, with bodies and WSDL files
// inline. Secrets (passwords, tokens, private keys) are never written: they stay in the local database.
package projfile

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/soapdeck/soapdeck/internal/localfile"
	"github.com/soapdeck/soapdeck/internal/secrets"
	"github.com/soapdeck/soapdeck/internal/wsdl"
	"github.com/soapdeck/soapdeck/internal/xmldom"
)

const (
	ManifestName = localfile.ManifestName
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

// secretItem says what m is when it is a {k, v} header or variable that carries a literal credential (not just a
// ${variable}). field is the name of the list it is in. Names of variables are chosen freely, so fewer of them count.
func secretItem(field string, m map[string]any) string {
	k, _ := m["k"].(string)
	v, _ := m["v"].(string)
	if field == "vars" || field == "set" {
		if secrets.IsSecretName(k) && secrets.Literal(v) && v != "true" && v != "false" {
			return "variable"
		}
	} else if secrets.SecretHeader(k, v) {
		return "header"
	}
	return ""
}

// scripts are code: they are never changed.
var scripts = map[string]bool{"script": true, "setupScript": true, "teardownScript": true}

// transient fields are local state that does not belong in a shared file. They are dropped on export and
// ignored on import: "file" is the folder SoapDeck writes the project to, so a file must never choose it,
// "sourceReview" is set by SoapDeck itself (see NeedsSourceReview), and "workspace" is the workspace that shows it.
var transient = []string{"loadError", "file", "sourceReview", "workspace"}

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

// placeholder matches a value that is one ${variable} and nothing else. It names a secret without holding one, so
// it stays in the file: soapdeck test -var password=... can then fill it in.
var placeholder = regexp.MustCompile(`^\$\{[\w.-]+\}$`)

// StripSecrets blanks every secret value in v (in place) and returns where they were, as readable paths.
func StripSecrets(v any, at string) []string { return strip(v, at, "") }

func strip(v any, at, field string) []string {
	var found []string
	switch t := v.(type) {
	case map[string]any:
		if kind := secretItem(field, t); kind != "" {
			found = append(found, at+"."+kind+" "+t["k"].(string))
			t["v"] = ""
		}
		for _, k := range sortedKeys(t) {
			if s, ok := t[k].(string); ok && secrets.IsSecretKey(k) {
				if s != "" && !placeholder.MatchString(s) {
					found = append(found, at+"."+k)
					delete(t, k)
				}
				continue
			} else if ok && !scripts[k] {
				if out := secrets.StripText(k, s); out != s {
					found = append(found, at+"."+k)
					t[k] = out
				}
				continue
			}
			found = append(found, strip(t[k], at+"."+k, k)...)
		}
	case []any:
		for i, e := range t {
			label := fmt.Sprint(i)
			if m, ok := e.(map[string]any); ok && str(m, "name") != "" {
				label = str(m, "name")
			}
			found = append(found, strip(e, fmt.Sprintf("%s[%s]", at, label), field)...)
		}
	}
	return found
}

// RestoreSecrets copies secret values from old into dst wherever dst has none, matching list items by "id"
// (or position). Reloading a project from its folder uses it, so local passwords survive a git pull.
func RestoreSecrets(dst, old any) { restore(dst, old, "") }

func restore(dst, old any, field string) {
	switch d := dst.(type) {
	case map[string]any:
		o, ok := old.(map[string]any)
		if !ok {
			return
		}
		if dk, _ := d["k"].(string); dk != "" && dk == o["k"] && d["v"] == "" && secretItem(field, o) != "" {
			d["v"] = o["v"]
		}
		for k, ov := range o {
			if s, isStr := ov.(string); isStr && secrets.IsSecretKey(k) {
				if cur, _ := d[k].(string); cur == "" && s != "" {
					d[k] = s
				}
				continue
			}
			if ds, isStr := d[k].(string); isStr {
				if s, _ := ov.(string); s != "" && !scripts[k] {
					d[k] = secrets.RestoreText(k, ds, s)
				}
			} else if dv, ok := d[k]; ok {
				restore(dv, ov, k)
			}
		}
	case []any:
		o, ok := old.([]any)
		if !ok {
			return
		}
		counterpart := counterparts(o)
		for i, e := range d {
			if c := counterpart(e, i); c != nil {
				restore(e, c, field)
			}
		}
	}
}

// counterparts returns a function that finds the item of old that e, at position i of a new list, is a later version of:
// the one with the same "id", for headers and variables without one the one with the same name, or else the item at the
// same position.
func counterparts(old []any) func(e any, i int) any {
	byID, named := map[string]any{}, map[string][]any{}
	for _, o := range old {
		m, ok := o.(map[string]any)
		if !ok {
			continue
		}
		if id := str(m, "id"); id != "" {
			byID[id] = m
		} else if k := str(m, "k"); k != "" { // the same name can be there more than once
			named[k] = append(named[k], m)
		}
	}
	return func(e any, i int) any {
		if m, ok := e.(map[string]any); ok && str(m, "id") != "" {
			return byID[str(m, "id")]
		} else if ok && str(m, "k") != "" {
			same := named[str(m, "k")]
			if len(same) == 0 {
				return nil
			}
			named[str(m, "k")] = same[1:]
			return same[0]
		}
		if i < len(old) {
			return old[i]
		}
		return nil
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

// LeftIn names the places in a project that look like they hold a secret, but where taking it out would change what the
// project does: data tables, descriptions and the messages of the service itself.
func (m *Manifest) LeftIn() []string {
	var out []string
	var walk func(v any, name string)
	walk = func(v any, name string) {
		switch t := v.(type) {
		case map[string]any:
			if n := str(t, "name"); n != "" {
				name = n
			}
			if c := secrets.SecretColumn(str(t, "data")); c != "" {
				out = append(out, fmt.Sprintf("The data table of “%s” has a column “%s”. Its values are in the file.", name, c))
			}
			if secrets.Holds("body", str(t, "body")) {
				out = append(out, fmt.Sprintf("The message of “%s” seems to hold a password or token. Use a ${variable} to keep it out of the file.", name))
			}
			if d := str(t, "description"); secrets.HideSaid(d) != d {
				out = append(out, fmt.Sprintf("The description of “%s” seems to hold a password or token.", name))
			}
			for _, k := range sortedKeys(t) {
				walk(t[k], name)
			}
		case []any:
			for _, e := range t {
				walk(e, name)
			}
		}
	}
	walk(m.Project, "")
	return out
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func isRemote(s string) bool {
	return wsdl.IsURL(s) || wsdl.IsText(s)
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
		b, err := localfile.Read(d) // again without links: the file may have changed since it was loaded
		if err != nil {
			warnings = append(warnings, "not copied: "+err.Error())
			continue
		}
		if b, err = xmldom.UTF8(b); err != nil { // the copy is JSON text
			warnings = append(warnings, "not copied: "+d+": "+err.Error())
			continue
		}
		m.Files["wsdl/"+filepath.ToSlash(rel)] = string(b)
	}
	m.HideLocalPath()
	return warnings
}

// HideLocalPath makes the project name its local WSDL as the copy in the project, whether that is there or not: where
// the file is on this computer is not for the people who get the project.
func (m *Manifest) HideLocalPath() {
	if src := str(m.Project, "source"); filepath.IsAbs(src) || strings.HasPrefix(strings.ToLower(src), "file:") {
		m.Project["source"] = "wsdl/" + path.Base(filepath.ToSlash(src))
	}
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

// inside returns the path of rel (slash-separated) below a project folder. Project folders come from other
// people through git, which can carry symbolic links, so anything on the way that is not a plain file or
// folder is refused: following it could read or overwrite files elsewhere on this computer.
func inside(dir, rel string) (string, error) {
	clean := path.Clean("/" + filepath.ToSlash(rel))[1:]
	if !filepath.IsLocal(filepath.FromSlash(clean)) {
		return "", fmt.Errorf("unsafe file name %q", rel)
	}
	if err := localfile.NoLinks(dir, clean); err != nil {
		return "", err
	}
	return filepath.Join(dir, filepath.FromSlash(clean)), nil
}

// readPart reads a request body or script that a manifest refers to. Only the files WriteDir makes are allowed
// (requests/*.xml, scripts/*.js), not for example .git/config, which can hold credentials.
func readPart(dir, rel, sub, ext string) ([]byte, error) {
	clean := path.Clean("/" + filepath.ToSlash(rel))[1:]
	if path.Dir(clean) != sub || path.Ext(clean) != ext {
		return nil, fmt.Errorf("%q is not a %s/*%s file", rel, sub, ext)
	}
	return readInside(dir, clean)
}

func readInside(dir, rel string) ([]byte, error) {
	p, err := inside(dir, rel)
	if err != nil {
		return nil, err
	}
	return os.ReadFile(p)
}

func writeInside(dir, rel string, b []byte) error {
	p, err := inside(dir, rel)
	if err != nil {
		return err
	}
	return writeIfChanged(p, b)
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

// writeFiles writes a project and returns the files that count for the fingerprint. It gives a request or script
// another name if there is a file in the folder that is not SoapDeck's.
func writeFiles(dir string, m *Manifest, before contents) (contents, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	for _, rel := range []string{ManifestName, "requests", "scripts", "wsdl"} { // refuse links before changing anything
		if _, err := inside(dir, rel); err != nil {
			return nil, err
		}
	}
	out := *m
	out.Project = cloneMap(m.Project)
	out.Files = nil
	if src := str(out.Project, "source"); src != "" && !isRemote(src) {
		if rel, err := filepath.Rel(dir, src); err == nil && !strings.HasPrefix(rel, "..") && filepath.IsAbs(src) {
			out.Project["source"] = filepath.ToSlash(rel)
		}
	}
	written := contents{}
	own := before.own()
	others := map[string]bool{} // in lower case, because on Windows and macOS Add.xml and add.xml are one file
	for f := range before {
		if !own[f] {
			others[strings.ToLower(f)] = true
		}
	}
	taken := func(name string) bool { // the names SoapDeck gives are in lower case
		_, now := written[name]
		return now || others[name]
	}
	for _, r := range list(out.Project, "requests") {
		rm, ok := r.(map[string]any)
		if !ok {
			continue
		}
		body, _ := rm["body"].(string)
		name := "requests/" + slug(str(rm, "name")) + ".xml"
		for i := 2; taken(name); i++ {
			name = fmt.Sprintf("requests/%s-%d.xml", slug(str(rm, "name")), i)
		}
		delete(rm, "body")
		rm["bodyFile"] = name
		if !strings.HasSuffix(body, "\n") {
			body += "\n"
		}
		written[name] = body
		if err := writeInside(dir, name, []byte(body)); err != nil {
			return nil, err
		}
	}
	for rel, text := range m.Files {
		written[path.Clean(rel)] = text
		if err := writeInside(dir, rel, []byte(text)); err != nil {
			return nil, err
		}
	}
	if err := forEachScript(out.Project, func(owner map[string]any, key, label string) error {
		code, _ := owner[key].(string)
		name := "scripts/" + slug(label) + ".js"
		for i := 2; taken(name); i++ {
			name = fmt.Sprintf("scripts/%s-%d.js", slug(label), i)
		}
		delete(owner, key)
		owner[key+"File"] = name
		if !strings.HasSuffix(code, "\n") {
			code += "\n"
		}
		written[name] = code
		return writeInside(dir, name, []byte(code))
	}); err != nil {
		return nil, err
	}
	manifest := marshal(&out)
	written[ManifestName] = string(manifest)
	return written, writeInside(dir, ManifestName, manifest)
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
	var b []byte
	if dir != "" {
		b, err = readInside(dir, ManifestName)
	} else {
		b, err = os.ReadFile(file)
	}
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
			body, err := readPart(abs, bf, "requests", ".xml")
			if err != nil {
				return nil, fmt.Errorf("request %q: %w", str(rm, "name"), err)
			}
			rm["body"] = strings.TrimSuffix(string(body), "\n")
			delete(rm, "bodyFile")
		}
	}
	if err := forEachScriptFile(m.Project, func(owner map[string]any, key, file string) error {
		code, err := readPart(abs, file, "scripts", ".js")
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

// Parse decodes a manifest or bundle and checks it is one. Fields that only SoapDeck itself may set are dropped.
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
	for _, k := range transient {
		delete(m.Project, k)
	}
	// Go decodes JSON names in any letter case, the UI only the exact one: "Source" would be used by one and not
	// seen by the other, so other spellings of the fields that are checked are dropped
	for k := range m.Project {
		for _, name := range append([]string{"source", "remoteSource"}, transient...) {
			if k != name && strings.EqualFold(k, name) {
				delete(m.Project, k)
			}
		}
	}
	return &m, nil
}

// NeedsSourceReview reports whether loading a project's WSDL would fill in ${variables}. The address may come
// from someone else, and environments hold passwords, so an imported project asks before the first load.
func NeedsSourceReview(project map[string]any) bool {
	return strings.Contains(str(project, "source"), "${") || strings.Contains(str(project, "remoteSource"), "${")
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
	if src := path.Clean(filepath.ToSlash(str(m.Project, "source"))); m.Files[src] != "" { // a bundle: its WSDL files are inside it
		abs, err := filepath.Abs(p)
		if err != nil {
			return nil, err
		}
		m.Project["source"] = wsdl.AddBundle(abs, m.Files) + src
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
