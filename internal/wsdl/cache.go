package wsdl

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/beevik/etree"

	"github.com/soapdeck/soapdeck/internal/xmldom"
)

// Snapshot copies the complete import graph into an independent directory.
// Generated filenames make query strings, cycles and same-name imports harmless.
func Snapshot(ctx context.Context, source, dir string, client *http.Client) (string, error) {
	if !isHTTP(source) {
		return "", fmt.Errorf("choose a remote HTTP(S) WSDL")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	root, err := os.MkdirTemp(dir, "definition-")
	if err != nil {
		return "", err
	}
	success := false
	defer func() {
		if !success {
			_ = os.RemoveAll(root)
		}
	}()
	names := map[string]string{}
	remaining := int64(64 << 20)
	var fetch func(string) (string, error)
	fetch = func(loc string) (string, error) {
		if file := names[loc]; file != "" {
			return file, nil
		}
		if len(names) >= 256 {
			return "", fmt.Errorf("definition exceeds 256 documents")
		}
		if !isHTTP(loc) {
			return "", fmt.Errorf("non-HTTP import in remote definition")
		}
		req, err := http.NewRequestWithContext(ctx, "GET", loc, nil)
		if err != nil {
			return "", err
		}
		resp, err := client.Do(req)
		if err != nil {
			return "", err
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, remaining+1))
		resp.Body.Close()
		if err != nil {
			return "", err
		}
		if resp.StatusCode != 200 {
			return "", fmt.Errorf("fetch %s: %s", req.URL.Redacted(), resp.Status)
		}
		remaining -= int64(len(data))
		if remaining < 0 {
			return "", fmt.Errorf("definition exceeds 64 MiB")
		}
		if data, err = xmldom.UTF8(data); err != nil {
			return "", fmt.Errorf("fetch %s: %w", req.URL.Redacted(), err)
		}
		doc := etree.NewDocument()
		if err := doc.ReadFromBytes(data); err != nil {
			return "", err
		}
		top := doc.Root()
		if top == nil {
			return "", fmt.Errorf("empty definition")
		}
		ext := "wsdl"
		if top.Tag == "schema" {
			ext = "xsd"
		}
		file := fmt.Sprintf("doc-%03d.%s", len(names), ext)
		names[loc] = file
		for _, el := range doc.FindElements("//*") {
			if el.Tag != "include" && el.Tag != "import" && el.Tag != "redefine" && el.Tag != "override" {
				continue
			}
			for _, key := range []string{"location", "schemaLocation"} {
				a := el.SelectAttr(key)
				if a == nil || strings.TrimSpace(a.Value) == "" {
					continue
				}
				ref, err := fetch(resolveLoc(resp.Request.URL.String(), strings.TrimSpace(a.Value)))
				if err != nil {
					return "", err
				}
				a.Value = ref
			}
		}
		out, err := doc.WriteToBytes()
		if err != nil {
			return "", err
		}
		return file, os.WriteFile(filepath.Join(root, file), out, 0600)
	}
	name, err := fetch(source)
	if err != nil {
		return "", err
	}
	local := filepath.Join(root, name)
	if _, err = Load(local, client); err != nil {
		return "", err
	}
	success = true
	return local, nil
}
