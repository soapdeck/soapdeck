// Package localfile reads files that a project may name. Project folders come from other people through git,
// which can carry symbolic links, so a link inside one is refused: following it could read or overwrite files
// elsewhere on this computer.
package localfile

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ManifestName is the file that makes a folder a project folder.
const ManifestName = "soapdeck.json"

// NoLinks reports an error if anything on the way from dir down to rel (a clean, local path) is not a plain file
// or folder. dir itself is chosen by the user and may be a link. Parts that do not exist are fine.
func NoLinks(dir, rel string) error {
	p := dir
	for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
		p = filepath.Join(p, part)
		st, err := os.Lstat(p)
		if errors.Is(err, os.ErrNotExist) {
			return nil // nothing there yet, so nothing below it either
		}
		if err != nil {
			return err
		}
		if !st.IsDir() && !st.Mode().IsRegular() {
			return fmt.Errorf("%s is a link or a special file, which SoapDeck does not follow in project folders", p)
		}
	}
	return nil
}

// Read reads a WSDL or schema file. Links are refused if the file is in a project folder; elsewhere the user
// chose the files, and links work as usual.
func Read(p string) ([]byte, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return nil, err
	}
	if dir := projectFolder(abs); dir != "" {
		rel, err := filepath.Rel(dir, abs)
		if err != nil {
			return nil, err
		}
		if err := NoLinks(dir, rel); err != nil {
			return nil, err
		}
	}
	return os.ReadFile(abs)
}

// projectFolder returns the project folder that holds p, or "". It is the outermost one, so a manifest placed
// deeper in a folder cannot hide a link above it.
func projectFolder(p string) string {
	found := ""
	for dir := filepath.Dir(p); ; dir = filepath.Dir(dir) {
		if _, err := os.Lstat(filepath.Join(dir, ManifestName)); err == nil {
			found = dir
		}
		if dir == filepath.Dir(dir) {
			return found
		}
	}
}
