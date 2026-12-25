package wsdl

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// Seen remembers what the documents of a loaded WSDL looked like, to tell when it has to be read again.
type Seen struct {
	at     time.Time
	files  map[string]string // local file -> size and time of its last change
	remote bool
}

// See notes the documents of a WSDL that was just loaded (Definitions.Documents).
func See(docs []string) *Seen {
	s := &Seen{at: time.Now(), files: map[string]string{}}
	for _, d := range docs {
		if isHTTP(d) {
			s.remote = true
		} else if f := docFile(d); f != "" {
			s.files[f] = fileState(f)
		}
	}
	return s
}

// Stale reports whether a local file changed since. maxAge limits how long documents from a server are taken as they
// were (0: no limit).
func (s *Seen) Stale(maxAge time.Duration) bool {
	if s.remote && maxAge > 0 && time.Since(s.at) > maxAge {
		return true
	}
	for f, was := range s.files {
		if fileState(f) != was {
			return true
		}
	}
	return false
}

// docFile is the file that holds a document: itself, or the project file it is part of.
func docFile(loc string) string {
	if strings.HasPrefix(loc, "(") { // pasted text
		return ""
	}
	if s := path.Clean(filepath.ToSlash(loc)); strings.Contains(s, inBundle) {
		if _, ok, _ := bundled(loc); ok {
			return filepath.FromSlash(s[:strings.LastIndex(s, inBundle)])
		}
	}
	return loc
}

func fileState(f string) string {
	st, err := os.Stat(f)
	if err != nil {
		return "missing"
	}
	return fmt.Sprint(st.Size(), " ", st.ModTime().UnixNano())
}
