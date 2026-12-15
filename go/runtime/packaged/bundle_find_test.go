package packaged

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The first bundle, in the system's order, whose program carries the signer
// is the host; a bundle of another signer and a missing program are passed
// over.
func TestFirstBundleCarryingTheSignerIsTheHost(t *testing.T) {
	ctx := t.Context()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	program := "Contents/MacOS/App"
	roots := []string{filepath.Join(base, "missing.app"), filepath.Join(base, "other.app"), filepath.Join(base, "own.app"), filepath.Join(base, "later.app")}
	for _, root := range roots[1:] {
		if err := os.MkdirAll(filepath.Join(root, "Contents", "MacOS"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(program)), []byte(filepath.Base(root)), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	carries := func(f *os.File) error {
		b, err := os.ReadFile(f.Name())
		if err != nil {
			return err
		}
		if s := string(b); s != "own.app" && s != "later.app" {
			return errors.New("another signer")
		}
		return nil
	}
	h, err := firstCarryingProgram(ctx, roots, program, carries)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if got := filepath.Base(filepath.Dir(filepath.Dir(filepath.Dir(h.FileID().Path())))); got != "own.app" {
		t.Errorf("host = %s, want own.app", h.FileID().Path())
	}
	if _, err := firstCarryingProgram(ctx, roots[:2], program, carries); !errors.Is(err, ErrNoBundleCarries) {
		t.Errorf("no carrying bundle: err = %v", err)
	}
	if _, err := firstCarryingProgram(ctx, roots, "../own.app/"+program, carries); err == nil {
		t.Error("a program outside the bundle was opened")
	}
}

// A bundle's signer is a team subject; a certificate subject, a development
// subject and a Windows key prove no bundle program.
func TestBundleSignerIsATeamSubject(t *testing.T) {
	team, identifier, err := bundleSigner("publisher:Q6L2SF6YDW/com.anthropic.claudefordesktop")
	if err != nil || team != "Q6L2SF6YDW" || identifier != "com.anthropic.claudefordesktop" {
		t.Fatal(team, identifier, err)
	}
	for _, signer := range []string{"authenticode-dn-sha256:" + strings.Repeat("a", 64), "dev-publisher:Someone/com.example.app", "publisher:CN=Example/Example", "publisher:Q6L2SF6YDW/", ""} {
		if _, _, err := bundleSigner(signer); err == nil {
			t.Fatal("accepted", signer)
		}
	}
}

// The bundle finder answers the folder of the first registered bundle whose
// program carries the subject's team and signing identifier.
func TestSignedBundleRootIsTheFirstCarryingBundle(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	program := "Contents/MacOS/App"
	roots := []string{filepath.Join(base, "other.app"), filepath.Join(base, "own.app")}
	for _, root := range roots {
		if err := os.MkdirAll(filepath.Join(root, "Contents", "MacOS"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(program)), []byte(filepath.Base(root)), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	oldRoots, oldCarries := listBundleRoots, bundleProgramCarries
	t.Cleanup(func() { listBundleRoots, bundleProgramCarries = oldRoots, oldCarries })
	listBundleRoots = func(id string) ([]string, error) {
		if id != "com.example.app" {
			return nil, nil
		}
		return roots, nil
	}
	bundleProgramCarries = func(f *os.File, team, identifier string) error {
		b, err := os.ReadFile(f.Name())
		if err != nil || string(b) != "own.app" || team != "ABCDE12345" || identifier != "com.example.app" {
			return errors.New("another signer")
		}
		return nil
	}
	root, err := SignedBundleRoot(t.Context(), "com.example.app", program, "publisher:ABCDE12345/com.example.app")
	if err != nil || root != roots[1] {
		t.Fatal(root, err)
	}
	if _, err := SignedBundleRoot(t.Context(), "com.example.app", program, "publisher:ABCDE12345/com.example.other"); !errors.Is(err, ErrNoBundleCarries) {
		t.Fatal("a wrong signing identifier found a bundle", err)
	}
}
