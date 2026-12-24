package localfile

import (
	"os"
	"path/filepath"
	"testing"
)

// A second manifest below a linked folder must not make that folder look like the project folder.
func TestNestedManifestDoesNotHideALink(t *testing.T) {
	dir, other := t.TempDir(), t.TempDir()
	for _, p := range []string{filepath.Join(dir, ManifestName), filepath.Join(other, ManifestName), filepath.Join(other, "a.wsdl")} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Read(filepath.Join(other, "a.wsdl")); err != nil {
		t.Fatalf("plain project folder: %v", err)
	}
	if err := os.Symlink(other, filepath.Join(dir, "sub")); err != nil {
		t.Skip("cannot create symbolic links here:", err)
	}
	if _, err := Read(filepath.Join(dir, "sub", "a.wsdl")); err == nil {
		t.Error("read through a linked folder")
	}
}
