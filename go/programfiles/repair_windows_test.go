package programfiles

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// An installed tree whose read-only ACL a removal took away (`engine unlock`)
// launches again: every file proves against the manifest, the system ACL is
// set again and one line says so.
func TestLaunchRepairingSetsTheACLAgainWhenEveryFileProves(t *testing.T) {
	tree, _ := realInstall(t)
	if err := Unlock(tree.Root); err != nil {
		t.Fatal(err)
	}
	v := NewVerifier(Options{})
	if _, err := v.Launch(t.Context(), tree); !errors.Is(err, ErrFolderACL) {
		t.Fatalf("an unlocked tree launched without repair: %v", err)
	}
	var diagnostics bytes.Buffer
	hold, repaired, err := v.LaunchRepairing(t.Context(), tree, &diagnostics)
	if err != nil || !repaired {
		t.Fatalf("repairing launch: repaired=%v %v", repaired, err)
	}
	if err := hold.Release(); err != nil {
		t.Fatal(err)
	}
	if locked, err := Installed(tree.Root); err != nil || !locked {
		t.Fatalf("read-only ACL after repair: %v %v", locked, err)
	}
	if lines := strings.Count(diagnostics.String(), "\n"); lines != 1 || !strings.Contains(diagnostics.String(), "set the read-only folder ACL") {
		t.Fatalf("diagnostics %q", diagnostics.String())
	}
	if repaired, err := v.CheckRepairing(t.Context(), tree, &diagnostics); err != nil || repaired {
		t.Fatalf("a locked tree was repaired again: %v %v", repaired, err)
	}
}

// A changed file in an unlocked tree still refuses: the repair sets no ACL
// on content that does not prove, and the tree stays as it was.
func TestLaunchRepairingRefusesAChangedFile(t *testing.T) {
	tree, _ := realInstall(t)
	if err := Unlock(tree.Root); err != nil {
		t.Fatal(err)
	}
	changed := filepath.Join(tree.Root, "lib", "ggml.dll")
	if err := os.WriteFile(changed, []byte("GGML"), 0o644); err != nil {
		t.Fatal(err)
	}
	var diagnostics bytes.Buffer
	_, repaired, err := NewVerifier(Options{}).LaunchRepairing(t.Context(), tree, &diagnostics)
	if !errors.Is(err, ErrMismatch) || repaired || !strings.Contains(err.Error(), "lib/ggml.dll") {
		t.Fatalf("a changed file in an unlocked tree: repaired=%v %v", repaired, err)
	}
	if locked, err := Installed(tree.Root); err != nil || locked {
		t.Fatalf("a refused tree was locked: %v %v", locked, err)
	}
	if diagnostics.Len() != 0 {
		t.Fatalf("a refused tree reported a repair: %q", diagnostics.String())
	}
}
