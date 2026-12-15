//go:build !windows

package programfiles

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

// An archive entry marked executable installs as a runnable program; the
// others stay plain files.
func TestArchiveInstallKeepsExecutableBit(t *testing.T) {
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, e := range []struct {
		name, content string
		mode          os.FileMode
	}{{"llama-server", "server", 0o755}, {"llama.cpp.txt", "licence", 0o644}} {
		h := &zip.FileHeader{Name: e.name, Method: zip.Store, Modified: archiveTime}
		h.SetMode(e.mode)
		f, err := w.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(e.content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "engine.zip")
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(buf.Bytes())
	base := archiveTestDir(t)
	root := filepath.Join(base, "engine")
	in := ArchiveInstall{
		Archive: PinnedArchive{Path: path, Size: int64(buf.Len()), SHA256: hex.EncodeToString(sum[:])},
		Tree: Tree{Name: "llama", Root: root, Record: filepath.Join(base, "state", "llama.files"),
			Manifest: pinnedFiles(map[string]string{"llama-server": "server", "llama.cpp.txt": "licence"})},
	}
	if _, err := NewVerifier(Options{}).InstallFromArchive(t.Context(), in); err != nil {
		t.Fatal(err)
	}
	for name, exec := range map[string]bool{"llama-server": true, "llama.cpp.txt": false} {
		info, err := os.Stat(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm()&0o100 != 0; got != exec {
			t.Fatalf("%s mode %v, executable %v, want %v", name, info.Mode(), got, exec)
		}
	}
}
