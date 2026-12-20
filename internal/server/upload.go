package server

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
)

const (
	maxUploadBytes = 40 << 20
	maxUploadFiles = 300
)

type uploadFile struct {
	Name   string `json:"name"`   // file name or relative path ("schemas/common.xsd")
	Base64 string `json:"base64"` // content
}

// cleanRel turns an uploaded name into a safe relative path: forward slashes, no drive letters, no "..".
func cleanRel(name string) (string, error) {
	name = strings.ReplaceAll(name, "\\", "/")
	var parts []string
	for _, p := range strings.Split(name, "/") {
		p = strings.TrimSpace(p)
		if p == "" || p == "." {
			continue
		}
		if p == ".." || strings.ContainsAny(p, ":*?\"<>|\x00") {
			return "", fmt.Errorf("unsafe file name %q", name)
		}
		parts = append(parts, p)
	}
	if len(parts) == 0 {
		return "", fmt.Errorf("empty file name")
	}
	return path.Join(parts...), nil
}

// upload stores WSDL/XSD files under <data>/wsdl/<random>/ keeping their relative layout, so that relative
// imports between the files resolve when the project is loaded from the returned paths.
func (s *Server) upload(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Files []uploadFile `json:"files"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, maxUploadBytes*4/3+1<<20)).Decode(&in); err != nil {
		jsonErr(w, 400, "bad upload: "+err.Error())
		return
	}
	if len(in.Files) == 0 || len(in.Files) > maxUploadFiles {
		jsonErr(w, 400, fmt.Sprintf("send between 1 and %d files", maxUploadFiles))
		return
	}
	idb := make([]byte, 6)
	_, _ = rand.Read(idb)
	root := filepath.Join(s.DataDir, "wsdl", hex.EncodeToString(idb))
	if err := os.MkdirAll(root, 0o700); err != nil {
		jsonErr(w, 500, err.Error())
		return
	}
	total := 0
	out := map[string]string{} // submitted name -> stored absolute path
	for _, f := range in.Files {
		rel, err := cleanRel(f.Name)
		if err != nil {
			_ = os.RemoveAll(root)
			jsonErr(w, 400, err.Error())
			return
		}
		data, err := base64.StdEncoding.DecodeString(f.Base64)
		if err != nil {
			_ = os.RemoveAll(root)
			jsonErr(w, 400, "bad content for "+rel)
			return
		}
		if total += len(data); total > maxUploadBytes {
			_ = os.RemoveAll(root)
			jsonErr(w, 413, "upload is larger than 40 MB")
			return
		}
		dst := filepath.Join(root, filepath.FromSlash(rel))
		if !strings.HasPrefix(dst, root+string(filepath.Separator)) {
			_ = os.RemoveAll(root)
			jsonErr(w, 400, "unsafe file name "+rel)
			return
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			jsonErr(w, 500, err.Error())
			return
		}
		if err := os.WriteFile(dst, data, 0o600); err != nil {
			jsonErr(w, 500, err.Error())
			return
		}
		out[f.Name] = dst
	}
	jsonOut(w, map[string]any{"dir": root, "paths": out})
}
