package projfile

// Keeping a folder in step with its project, without writing over what others put there: the folder is usually a git
// checkout, so a pull can change it at any moment, and people keep files of their own in it.

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"hash"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// ErrChanged says that a folder is not as SoapDeck last wrote or read it.
var ErrChanged = errors.New("the folder was changed outside SoapDeck")

// testHookWritten runs after the files of a project are written, before SoapDeck looks at the folder again.
var testHookWritten = func(string) {}

// parts are the folders that hold a project's requests and scripts, and the files SoapDeck makes in them.
var parts = []struct{ dir, ext string }{{"requests", ".xml"}, {"scripts", ".js"}}

// wsdlDir holds the copies of local WSDL and XSD files, in folders of their own if the originals are.
const wsdlDir = "wsdl"

// contents are the files of a project folder that count for its fingerprint, by their path in it. It is nil when the
// folder has no readable manifest.
type contents map[string]string

func readContents(dir string) contents {
	b, err := readInside(dir, ManifestName)
	if err != nil {
		return nil
	}
	c := contents{ManifestName: string(b)}
	for _, sub := range parts {
		p, err := inside(dir, sub.dir)
		if err != nil {
			continue // a link: not read, so the folder counts as changed
		}
		ents, _ := os.ReadDir(p)
		for _, e := range ents {
			if b, err := readInside(dir, sub.dir+"/"+e.Name()); err == nil {
				c[sub.dir+"/"+e.Name()] = string(b)
			}
		}
	}
	_ = filepath.WalkDir(filepath.Join(dir, wsdlDir), func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil // no such folder, or one that cannot be read
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if rel == wsdlDir || !d.IsDir() {
			if _, err := inside(dir, rel); err != nil { // a link, or below one
				return nil
			}
		}
		if d.Type().IsRegular() {
			if b, err := readInside(dir, rel); err == nil {
				c[rel] = string(b)
			}
		}
		return nil
	})
	return c
}

func (c contents) hash() string {
	if c == nil {
		return ""
	}
	h, w := sha256.New(), sha256.New()
	add := func(h hash.Hash, in func(f string) bool) {
		var names []string
		for f := range c {
			if in(f) {
				names = append(names, f)
			}
		}
		sort.Strings(names)
		for _, f := range names {
			h.Write([]byte(f))
			h.Write([]byte(c[f]))
		}
	}
	h.Write([]byte(c[ManifestName]))
	for _, sub := range parts {
		add(h, func(f string) bool { return path.Dir(f) == sub.dir })
	}
	add(w, func(f string) bool { return strings.HasPrefix(f, wsdlDir+"/") })
	return hex.EncodeToString(h.Sum(nil)) + "-" + hex.EncodeToString(w.Sum(nil))
}

// Same reports whether a folder whose fingerprint is now is as it was when known was stored. SoapDeck 1.0.8 and earlier
// stored only the part before the dash, without the WSDL files.
func Same(known, now string) bool {
	if known != "" && !strings.Contains(known, "-") {
		now, _, _ = strings.Cut(now, "-")
	}
	return known == now
}

// own returns the request and script files that the folder's manifest refers to. Other files next to them are not
// SoapDeck's.
func (c contents) own() map[string]bool {
	out := map[string]bool{}
	m, err := Parse([]byte(c[ManifestName]))
	if err != nil {
		return out
	}
	add := func(f string) {
		f = path.Clean("/" + filepath.ToSlash(f))[1:]
		for _, sub := range parts {
			if _, there := c[f]; there && path.Dir(f) == sub.dir && path.Ext(f) == sub.ext {
				out[f] = true
			}
		}
	}
	for _, r := range list(m.Project, "requests") {
		if rm, ok := r.(map[string]any); ok {
			add(str(rm, "bodyFile"))
		}
	}
	_ = forEachScriptFile(m.Project, func(_ map[string]any, _, f string) error { add(f); return nil })
	return out
}

// Hash fingerprints a project folder (manifest, requests, scripts and WSDL files), to notice changes made outside SoapDeck,
// for example by a git pull. A missing folder hashes to "".
func Hash(dir string) string { return readContents(dir).hash() }

// WriteDir writes the project as a folder: soapdeck.json, requests/*.xml, scripts/*.js and wsdl/*. Files of requests
// and scripts that are gone are removed. A WSDL source inside the folder becomes relative again.
func WriteDir(dir string, m *Manifest) error {
	_, err := writeFolder(dir, m, readContents(dir))
	return err
}

// Sync is WriteDir for a folder that must still have the fingerprint known, and otherwise fails with ErrChanged. It
// returns the fingerprint of what it wrote. If something else changed the folder in the meantime, Hash differs from it.
func Sync(dir string, m *Manifest, known string) (string, error) {
	before := readContents(dir)
	if !Same(known, before.hash()) {
		return "", ErrChanged
	}
	return writeFolder(dir, m, before)
}

func writeFolder(dir string, m *Manifest, before contents) (string, error) {
	written, err := writeFiles(dir, m, before)
	if err != nil {
		return "", err
	}
	want := contents{}
	for f, text := range before {
		want[f] = text
	}
	own := before.own()
	for f := range before {
		if _, ok := written[f]; ok {
			continue
		}
		p, err := inside(dir, f)
		if err != nil {
			continue
		}
		if isAnyOf(p, dir, written) {
			delete(want, f) // written, under a name in other letter case
			continue
		}
		if !own[f] {
			continue
		}
		if err := os.Remove(p); err == nil || errors.Is(err, os.ErrNotExist) {
			delete(want, f)
		}
	}
	for f, text := range written {
		want[f] = text
	}
	testHookWritten(dir)
	if now := readContents(dir); now.equal(want) {
		return now.hash(), nil
	}
	return want.hash(), nil
}

// isAnyOf reports whether p is one of the files just written under another name: on Windows and macOS, Add.xml and
// add.xml are the same file.
func isAnyOf(p, dir string, written contents) bool {
	st, err := os.Lstat(p)
	if err != nil {
		return false
	}
	for f := range written {
		if strings.EqualFold(path.Base(f), filepath.Base(p)) {
			if o, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(f))); err == nil && os.SameFile(st, o) {
				return true
			}
		}
	}
	return false
}

// equal compares two states of a folder. Names may differ in letter case, as they do when an existing file was written.
func (c contents) equal(want contents) bool {
	fold := func(c contents) contents {
		out := contents{}
		for f, text := range c {
			out[strings.ToLower(f)] = text
		}
		return out
	}
	a, b := fold(c), fold(want)
	if len(a) != len(b) {
		return false
	}
	for f, text := range a {
		if t, ok := b[f]; !ok || t != text {
			return false
		}
	}
	return true
}
