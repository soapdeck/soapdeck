//go:build ignore

// pack archives a directory as .zip or .tar.gz without external tools: go run pack.go <dir> <out.zip|out.tar.gz>
// File modes are set explicitly (0755 for the soapdeck binary, 0644 otherwise) so archives built on
// Windows, whose filesystem has no executable bit, still unpack as runnable programs on Linux and macOS.
package main

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"io"
	"io/fs"
	"log"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type file struct {
	name string // slash-separated, relative to the parent of dir
	path string
	mode fs.FileMode
	size int64
}

func main() {
	if len(os.Args) != 3 {
		log.Fatal("usage: pack <dir> <out.zip|out.tar.gz>")
	}
	dir, outName := os.Args[1], os.Args[2]
	var files []file
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		mode := fs.FileMode(0o644)
		if b := path.Base(filepath.ToSlash(p)); b == "soapdeck" || b == "soapdeck.exe" {
			mode = 0o755
		}
		files = append(files, file{filepath.ToSlash(p), p, mode, info.Size()})
		return nil
	})
	if err != nil {
		log.Fatal(err)
	}
	out, err := os.Create(outName)
	if err != nil {
		log.Fatal(err)
	}
	mtime := time.Now().UTC().Truncate(time.Second)
	if strings.HasSuffix(outName, ".zip") {
		err = writeZip(out, files, mtime)
	} else {
		err = writeTarGz(out, files, mtime)
	}
	if err == nil {
		err = out.Close()
	}
	if err != nil {
		log.Fatal(err)
	}
}

func copyFile(w io.Writer, p string) error {
	f, err := os.Open(p)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.Copy(w, f)
	return err
}

func writeZip(out io.Writer, files []file, mtime time.Time) error {
	zw := zip.NewWriter(out)
	for _, f := range files {
		h := &zip.FileHeader{Name: f.name, Method: zip.Deflate, Modified: mtime}
		h.SetMode(f.mode)
		w, err := zw.CreateHeader(h)
		if err != nil {
			return err
		}
		if err := copyFile(w, f.path); err != nil {
			return err
		}
	}
	return zw.Close()
}

func writeTarGz(out io.Writer, files []file, mtime time.Time) error {
	gz := gzip.NewWriter(out)
	tw := tar.NewWriter(gz)
	seen := map[string]bool{}
	var dirs []string
	for _, f := range files {
		for d := path.Dir(f.name); d != "." && !seen[d]; d = path.Dir(d) {
			seen[d] = true
			dirs = append(dirs, d)
		}
	}
	sort.Strings(dirs) // a parent sorts before its children
	for _, d := range dirs {
		if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: d + "/", Mode: 0o755, ModTime: mtime, Format: tar.FormatPAX}); err != nil {
			return err
		}
	}
	for _, f := range files {
		if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: f.name, Mode: int64(f.mode), Size: f.size, ModTime: mtime, Format: tar.FormatPAX}); err != nil {
			return err
		}
		if err := copyFile(tw, f.path); err != nil {
			return err
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return gz.Close()
}
