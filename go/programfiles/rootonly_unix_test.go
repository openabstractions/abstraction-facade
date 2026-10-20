//go:build unix

package programfiles

import (
	"os"
	"testing"
)

// A folder root alone can change, with every folder above it, is root-only.
// A folder the person writes, a folder every user writes, a relative path
// and a path through a link are not.
func TestRootOnlyTrustsOnlyARootOnlyFolder(t *testing.T) {
	const root = "/usr/bin"
	if info, err := os.Lstat(root); err != nil || !info.IsDir() || info.Mode().Perm()&0o022 != 0 {
		t.Skip("this system has no root-only " + root)
	}
	if !RootOnly(root) {
		t.Fatalf("%s is not root-only", root)
	}
	for _, dir := range []string{t.TempDir(), "/tmp", "usr/bin"} {
		if RootOnly(dir) {
			t.Fatalf("%s is root-only", dir)
		}
	}
	if info, err := os.Lstat("/bin"); err == nil && info.Mode()&os.ModeSymlink != 0 && RootOnly("/bin") {
		t.Fatal("a path through a link is root-only")
	}
}
