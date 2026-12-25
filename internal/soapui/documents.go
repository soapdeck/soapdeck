package soapui

import (
	"fmt"
	"net/url"
	"path"
	"regexp"
	"strings"

	"github.com/beevik/etree"

	"github.com/soapdeck/soapdeck/internal/projfile"
)

var (
	// an import, include, redefine or override with its attributes
	reImport   = regexp.MustCompile(`<(?:[\w.-]+:)?(?:import|include|redefine|override)(?:\s+[\w:.-]+\s*=\s*(?:"[^"]*"|'[^']*'))+`)
	reLocation = regexp.MustCompile(`(\s(?:location|schemaLocation)\s*=\s*)("[^"]*"|'[^']*')`)
	reEncoding = regexp.MustCompile(`^(\s*<\?xml[^>]*?encoding\s*=\s*["'])[^"']*`)
	reDrive    = regexp.MustCompile(`^/*[A-Za-z]:/`)
	reBadName  = regexp.MustCompile(`[^A-Za-z0-9._-]+`)
	unescape   = strings.NewReplacer("&quot;", `"`, "&apos;", "'", "&lt;", "<", "&gt;", ">", "&amp;", "&")
	escape     = strings.NewReplacer("&", "&amp;", "<", "&lt;", `"`, "&quot;", "'", "&apos;")
)

func isWeb(u string) bool { return strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") }

// placeKey makes the ways to write one place equal: C:\a\b.xsd, file:/C:/a/b.xsd and c:/a/b.xsd. Web addresses stay as
// they are. SoapUI ignores letter case here as well.
func placeKey(u string) string {
	if !isWeb(u) {
		file := strings.HasPrefix(u, "file:")
		u = strings.ReplaceAll(strings.TrimPrefix(u, "file:"), `\`, "/")
		if file {
			if v, err := url.PathUnescape(u); err == nil {
				u = v
			}
		}
		u = strings.TrimLeft(path.Clean(u), "/")
	}
	return strings.ToLower(u)
}

// placesOf gives the places a reference in the document at base can mean.
func placesOf(base, ref string) []string {
	if isWeb(ref) || strings.HasPrefix(ref, "file:") {
		return []string{ref}
	}
	if isWeb(base) {
		var out []string
		if b, err := url.Parse(base); err == nil {
			if r, err := b.Parse(ref); err == nil {
				out = append(out, r.String())
			}
		}
		b, _, _ := strings.Cut(base, "?")
		return append(out, b[:strings.LastIndex(b, "/")+1]+ref) // how SoapUI joins them
	}
	ref = strings.ReplaceAll(ref, `\`, "/")
	if strings.HasPrefix(ref, "/") || reDrive.MatchString(ref) {
		return []string{ref}
	}
	dir := strings.ReplaceAll(base, `\`, "/")
	dir = dir[:strings.LastIndex(dir, "/")+1]
	out := []string{dir + ref}
	if strings.HasPrefix(base, "file:") { // the reference may be written as an address or as a path
		out = append(out, "file:"+strings.TrimPrefix(dir, "file:")+url.PathEscape(ref))
	}
	return out
}

// fileName makes a plain, unused file name out of a document's address.
func fileName(u, kind string, used map[string]bool) string {
	name, query := strings.ReplaceAll(u, `\`, "/"), ""
	if isWeb(u) {
		name, query, _ = strings.Cut(u, "?")
		_, name, _ = strings.Cut(name, "://")
		if !strings.Contains(name, "/") { // only a host
			name = ""
		}
	}
	base := strings.Trim(reBadName.ReplaceAllString(path.Base(name), "-"), "-.")
	if base == "" {
		base = "service"
	}
	if q := strings.Trim(regexp.MustCompile(`[^A-Za-z0-9]+`).ReplaceAllString(query, "-"), "-"); q != "" {
		base += "-" + q
	}
	if path.Ext(base) == "" || query != "" {
		if strings.Contains(kind, "wsdl") {
			base += ".wsdl"
		} else {
			base += ".xsd"
		}
	}
	n := base
	for i := 2; used[strings.ToLower(n)]; i++ { // Windows and macOS do not tell a.xsd from A.xsd
		n = fmt.Sprintf("%s-%d%s", strings.TrimSuffix(base, path.Ext(base)), i, path.Ext(base))
	}
	used[strings.ToLower(n)] = true
	return n
}

// wsdlSource uses SoapUI's cached WSDL documents when present (offline, and the same version SoapUI used);
// otherwise the interface's definition URL. The documents still refer to each other the way the originals did, relative
// to where they came from, so every reference gets the name of the file it means.
func (im *importer) wsdlSource(m *projfile.Manifest, ie *etree.Element, definition string) string {
	cache := kid(ie, "definitionCache")
	parts := kids(cache, "part")
	if len(parts) == 0 {
		if u, err := url.Parse(definition); err == nil && u.Scheme == "file" {
			p := u.Path
			if reDrive.MatchString(p) {
				p = strings.TrimLeft(p, "/") // file:/C:/x.wsdl
			}
			return p
		}
		return definition
	}
	names, used := map[string]string{}, map[string]bool{} // where a document came from -> its file
	for _, p := range parts {
		if k := placeKey(text(p, "url")); names[k] == "" {
			names[k] = fileName(text(p, "url"), text(p, "type"), used)
		}
	}
	if m.Files == nil {
		m.Files = map[string]string{}
	}
	for _, p := range parts {
		from := text(p, "url")
		content := reEncoding.ReplaceAllString(rawText(p, "content"), "${1}UTF-8") // it was text in the project file
		m.Files["wsdl/"+names[placeKey(from)]] = reImport.ReplaceAllStringFunc(content, func(tag string) string {
			return reLocation.ReplaceAllStringFunc(tag, func(a string) string {
				x := reLocation.FindStringSubmatch(a)
				ref := strings.TrimSpace(unescape.Replace(x[2][1 : len(x[2])-1]))
				if ref == "" {
					return a
				}
				places := placesOf(from, ref)
				for _, place := range places {
					if n := names[placeKey(place)]; n != "" {
						return x[1] + `"` + n + `"`
					}
				}
				im.warnf("%s refers to %q, which is not saved in the SoapUI project", from, ref)
				if isWeb(places[0]) {
					return x[1] + `"` + escape.Replace(places[0]) + `"`
				}
				return a
			})
		})
	}
	if n := names[placeKey(attr(cache, "rootPart"))]; n != "" {
		return "wsdl/" + n
	}
	return "wsdl/" + names[placeKey(text(parts[0], "url"))]
}
