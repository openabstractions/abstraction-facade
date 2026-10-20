//go:build !windows

package programfiles

import (
	"os"
	"path/filepath"
	"testing"
)

func redirectArchiveFixtureDir(t *testing.T, link, target string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("directory symlink unavailable: %v", err)
	}
}

func TestAbsentArchiveUnsupportedHasNoEffects(t *testing.T) {
	in, root := llamaInstall(t, writeArchive(t, llamaLike...))
	if _, err := NewVerifier(Options{}).InstallAbsentFromArchive(t.Context(), in); err == nil {
		t.Fatal("unsupported install admitted")
	}
	absent(t, root, in.Tree.Record)
	if _, err := os.Stat(filepath.Dir(root)); !os.IsNotExist(err) {
		t.Fatal("unsupported install created parent", err)
	}
}
