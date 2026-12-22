package wsdl

import (
	"fmt"
	"path"
	"strings"
)

// memFiles holds documents by name, for loading without a disk or network (the web WSDL viewer).
type memFiles map[string][]byte

// LoadFiles loads the WSDL named main from files held in memory, such as files dropped on a web page.
// Imports and includes resolve against these files only, matched by path or else by file name;
// nothing is read from disk or fetched over the network. A missing import becomes a warning.
func LoadFiles(main string, files map[string][]byte) (*Definitions, error) {
	l := newLoader(nil)
	l.files = memFiles{}
	for name, data := range files {
		l.files[cleanName(name)] = data
	}
	main = cleanName(main)
	if err := l.loadDoc(main, true); err != nil {
		return nil, err
	}
	d := l.build()
	if l.version == "1.1" {
		d.Profile = l.basicProfile()
	}
	d.Source = main
	return d, nil
}

func cleanName(s string) string {
	s = strings.ReplaceAll(s, `\`, "/")
	if i := strings.Index(s, "://"); i >= 0 { // an http(s) import: keep only the path
		s = s[i+3:]
		if j := strings.IndexByte(s, '/'); j >= 0 {
			s = s[j:]
		} else {
			s = "/"
		}
		if q := strings.IndexAny(s, "?#"); q >= 0 {
			s = s[:q]
		}
	}
	return strings.TrimPrefix(path.Clean("/"+s), "/")
}

func (m memFiles) get(loc string) ([]byte, error) {
	name := cleanName(loc)
	if data, ok := m[name]; ok {
		return data, nil
	}
	base := path.Base(name)
	var found []byte
	n := 0
	for k, data := range m {
		if path.Base(k) == base {
			found, n = data, n+1
		}
	}
	switch n {
	case 1:
		return found, nil
	case 0:
		return nil, fmt.Errorf("not among the files you added; add %s too", base)
	default:
		return nil, fmt.Errorf("%d added files are named %s; can't tell which one is meant", n, base)
	}
}
