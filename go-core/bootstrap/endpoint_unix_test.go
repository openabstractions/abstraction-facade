//go:build !windows

package bootstrap

import (
	"crypto/sha256"
	"errors"
	"github.com/openabstractions/abstraction-identity/go/privatedir"
	"github.com/openabstractions/abstraction-storage/go/layout"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func TestNamespaceUsesLayoutControlRoot(t *testing.T) {
	base := t.TempDir()
	if err := os.Chmod(base, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_RUNTIME_DIR", base)
	t.Setenv("HOME", "relative-profile-must-not-be-resolved")
	root, err := layout.RuntimeEndpointRoot()
	if err != nil {
		t.Fatal(err)
	}
	got, err := EndpointNameFingerprintForTest("runtime-v1", false)
	if err != nil || got != sha256.Sum256([]byte(filepath.Join(root, "runtime-v1.sock"))) {
		t.Fatalf("bootstrap/layout disagreement: %q %v, root %q", got, err, root)
	}
	if _, err := EndpointNameFingerprintForTest("../invalid", false); err == nil {
		t.Fatal("invalid service accepted")
	}
}

func TestNamespaceUsesNativeUIDWithoutClientCreation(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", "")
	t.Setenv("TMPDIR", t.TempDir())
	t.Setenv("USER", "forged-account")
	got, err := EndpointNameFingerprintForTest("runtime-v1", false)
	want := filepath.Join(os.TempDir(), "openabstractions-"+strconv.Itoa(os.Geteuid()), "runtime-v1.sock")
	if err != nil || got != sha256.Sum256([]byte(want)) {
		t.Fatalf("%q %v want %q", got, err, want)
	}
	if _, err := os.Lstat(filepath.Dir(want)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("client created namespace: %v", err)
	}
	if err := privatedir.Ensure(filepath.Dir(want)); err != nil {
		t.Fatal(err)
	}
	if next, err := EndpointNameFingerprintForTest("runtime-v1", false); err != nil || next != got {
		t.Fatal(next, err)
	}
}
func TestNamespaceRefusesInvalidXDGAndRedirectedNamespace(t *testing.T) {
	base := t.TempDir()
	if err := os.Chmod(base, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_RUNTIME_DIR", base)
	_, err := EndpointNameFingerprintForTest("config-v1", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(base, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := EndpointNameFingerprintForTest("config-v1", false); err == nil {
		t.Fatal("insecure XDG fell back", err)
	}
	if err := os.Chmod(base, 0o700); err != nil {
		t.Fatal(err)
	}
	target := t.TempDir()
	if err := os.Chmod(target, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(base, "openabstractions")); err != nil {
		t.Fatal(err)
	}
	if _, err := EndpointNameFingerprintForTest("config-v1", false); err == nil {
		t.Fatal("redirected namespace accepted", err)
	}
	t.Setenv("XDG_RUNTIME_DIR", filepath.Join(base, "missing"))
	if _, err := EndpointNameFingerprintForTest("config-v1", false); err == nil {
		t.Fatal("missing XDG base accepted")
	}
	t.Setenv("XDG_RUNTIME_DIR", "relative")
	if _, err := EndpointNameFingerprintForTest("config-v1", false); err == nil {
		t.Fatal("relative XDG accepted")
	}
}
