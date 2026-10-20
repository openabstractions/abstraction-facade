package programfiles

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openabstractions/abstraction-identity/go/trustedpath"
)

// Decision 2 (research/fast-load/PROPOSAL.md): tests of the placed record
// that proves model files across provider processes.

func trustAll(string, trustedpath.Owners) error { return nil }

// recordFixture is one trusted placed file and its record path.
func recordFixture(t *testing.T) (Placed, string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := placedFile(t, filepath.Join(root, "models"), "model.gguf", "model weights, version one")
	f.Owners = trustedpath.Owners{Account: true}
	return f, filepath.Join(root, "state", "model.files")
}

// prove launches f with a fresh Verifier, as a new provider process does,
// and returns how many files it hashed.
func prove(t *testing.T, opts Options, f Placed, record string) (int, error) {
	t.Helper()
	hold, err := NewVerifier(opts).LaunchPlaced(context.Background(), "model", []Placed{f}, record)
	if err != nil {
		return 0, err
	}
	defer hold.Release()
	return hold.Hashed(), nil
}

func TestPlacedRecordProvesAcrossProcesses(t *testing.T) {
	f, record := recordFixture(t)
	opts := Options{TrustPlaced: trustAll}
	for i, want := range []int{1, 0, 0} {
		got, err := prove(t, opts, f, record)
		if err != nil || got != want {
			t.Fatalf("process %d hashed %d (%v), want %d", i+1, got, err, want)
		}
	}
	// A record in a state folder that fails its check proves nothing for a
	// new process; the files themselves stay trusted.
	untrustedRecord := Options{TrustPlaced: trustAll, TrustState: func(string) error { return trustedpath.ErrUntrusted }}
	if got, err := prove(t, untrustedRecord, f, record); err != nil || got != 1 {
		t.Fatalf("an untrusted record: hashed %d (%v), want 1", got, err)
	}
}

func TestPlacedRecordWithAnotherFormatOrPinHashesInFull(t *testing.T) {
	f, record := recordFixture(t)
	opts := Options{TrustPlaced: trustAll}
	if _, err := prove(t, opts, f, record); err != nil {
		t.Fatal(err)
	}
	good, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	pinLine := strings.SplitN(string(good), "\n", 4)[2]
	if !strings.HasPrefix(pinLine, "pin\t") {
		t.Fatalf("record layout %q", good)
	}
	for name, bad := range map[string]string{
		"v1 header":     strings.Replace(string(good), recordHeader, "enginefiles record v1\n", 1),
		"unknown":       "enginefiles record v9\n" + string(good[len(recordHeader):]),
		"no proved":     strings.Replace(string(good), "proved\t", "stamped\t", 1),
		"other pin":     strings.Replace(string(good), pinLine, "pin\t"+strings.Repeat("0", 64), 1),
		"missing field": strings.Replace(string(good), "\t"+f.SHA256, "", 1),
		"empty":         "",
	} {
		if err := os.WriteFile(record, []byte(bad), 0o600); err != nil {
			t.Fatal(err)
		}
		if got, err := prove(t, opts, f, record); err != nil || got != 1 {
			t.Fatalf("%s: hashed %d (%v), want 1", name, got, err)
		}
		now, _ := os.ReadFile(record)
		if !bytes.HasPrefix(now, []byte(recordHeader)) {
			t.Fatalf("%s: the record was not replaced: %q", name, now)
		}
	}
}

// writeRecordAt writes f's record as it is now, with proved at the given
// time, standing for a record whose metadata did not change.
func writeRecordAt(t *testing.T, f Placed, record string, proved time.Time) {
	t.Helper()
	tree, err := placedTree("model", []Placed{f}, record)
	if err != nil {
		t.Fatal(err)
	}
	folders, file, err := holdPath(filepath.Clean(f.Path))
	if err != nil {
		t.Fatal(err)
	}
	defer closeAll(append(folders, file))
	m, err := file.fileMeta()
	if err != nil {
		t.Fatal(err)
	}
	body := recordBody(tree, tree.Manifest.Pin(), rootID{final: placedRoot}, []meta{m})
	if err := writeAtomic(record, encodeRecord(body, proved)); err != nil {
		t.Fatal(err)
	}
}

func TestRecheckLeavesARecentRecordAndStampsAnOldOne(t *testing.T) {
	f, record := recordFixture(t)
	v := NewVerifier(Options{TrustPlaced: trustAll})
	if r, err := v.RecheckRecord(context.Background(), record, 30*24*time.Hour); err != nil || r.Checked {
		t.Fatalf("no record: %+v %v", r, err)
	}
	if _, err := prove(t, Options{TrustPlaced: trustAll}, f, record); err != nil {
		t.Fatal(err)
	}
	if r, err := v.RecheckRecord(context.Background(), record, 30*24*time.Hour); err != nil || r.Checked {
		t.Fatalf("a fresh record was re-hashed: %+v %v", r, err)
	}
	old := time.Now().Add(-31 * 24 * time.Hour)
	writeRecordAt(t, f, record, old)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := v.RecheckRecord(ctx, record, 30*24*time.Hour); !errors.Is(err, context.Canceled) {
		t.Fatalf("a cancelled re-hash: %v", err)
	}
	r, err := v.RecheckRecord(context.Background(), record, 30*24*time.Hour)
	if err != nil || !r.Checked || r.Broken != "" {
		t.Fatalf("an intact old record: %+v %v", r, err)
	}
	data, _ := os.ReadFile(record)
	proved, _, ok := parseRecord(data)
	if !ok || time.Since(proved) > time.Hour {
		t.Fatalf("the record was not stamped anew: %q", data)
	}
	if got, err := prove(t, Options{TrustPlaced: trustAll}, f, record); err != nil || got != 0 {
		t.Fatalf("after the re-hash: hashed %d (%v), want 0", got, err)
	}
}

// Condition 5: a flipped byte under unchanged metadata. The metadata cannot
// stay unchanged through a write without raw volume access; the test flips
// the byte and then writes the record from the file's metadata as it is
// now, which is the state bit rot leaves.
func TestRecheckFindsAFlippedByteAndTheNextLoadIsRefused(t *testing.T) {
	f, record := recordFixture(t)
	opts := Options{TrustPlaced: trustAll}
	if _, err := prove(t, opts, f, record); err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(f.Path)
	if err != nil {
		t.Fatal(err)
	}
	flipped := bytes.Clone(original)
	flipped[3] ^= 0x01
	if err := os.WriteFile(f.Path, flipped, 0o600); err != nil {
		t.Fatal(err)
	}
	writeRecordAt(t, f, record, time.Now().Add(-40*24*time.Hour))
	v := NewVerifier(opts)
	r, err := v.RecheckRecord(context.Background(), record, 30*24*time.Hour)
	if err != nil || !r.Checked || r.Broken != filepath.ToSlash(f.Path) {
		t.Fatalf("re-hash: %+v %v", r, err)
	}
	if _, err := os.Stat(record); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the record outlived the mismatch: %v", err)
	}
	_, err = NewVerifier(opts).LaunchPlaced(context.Background(), "model", []Placed{f}, record)
	var mismatch *MismatchError
	if !errors.As(err, &mismatch) || mismatch.Kind != Changed || mismatch.Path != filepath.ToSlash(f.Path) {
		t.Fatalf("the next load: %v", err)
	}
	// The repair: the file downloaded again proves in full and clears the
	// mark.
	if err := os.WriteFile(f.Path, original, 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := prove(t, opts, f, record); err != nil || got != 1 {
		t.Fatalf("after the repair: hashed %d (%v), want 1", got, err)
	}
	if _, err := os.Stat(record + brokenSuffix); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the broken mark outlived the repair: %v", err)
	}
}

// Decision 2, amendment 2: engine trees get the 30-day background re-hash
// too. A flipped byte under unchanged metadata (simulated as for placed
// files) marks the tree broken and its next launch refuses the file.
func TestRecheckCoversEngineTrees(t *testing.T) {
	tree, v, acl := installed(t)
	if r, err := v.RecheckRecord(context.Background(), tree.Record, 30*24*time.Hour); err != nil || r.Checked {
		t.Fatalf("a fresh tree record was re-hashed: %+v %v", r, err)
	}
	file := filepath.Join(tree.Root, "engine.exe")
	original, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	flipped := bytes.Clone(original)
	flipped[0] ^= 0x01
	if err := os.WriteFile(file, flipped, 0o644); err != nil {
		t.Fatal(err)
	}
	forgeRecord(t, v, tree)
	data, err := os.ReadFile(tree.Record)
	if err != nil {
		t.Fatal(err)
	}
	_, body, ok := parseRecord(data)
	if !ok {
		t.Fatalf("record %q", data)
	}
	if err := os.WriteFile(tree.Record, encodeRecord(body, time.Now().Add(-40*24*time.Hour)), 0o600); err != nil {
		t.Fatal(err)
	}
	fresh := NewVerifier(Options{ACL: acl})
	r, err := fresh.RecheckRecord(context.Background(), tree.Record, 30*24*time.Hour)
	if err != nil || !r.Checked || r.Broken != "engine.exe" {
		t.Fatalf("re-hash of the tree: %+v %v", r, err)
	}
	_, err = NewVerifier(Options{ACL: acl}).Launch(context.Background(), tree)
	mismatch(t, err, Changed, "engine.exe")
}

// Decision 2, amendment 1d: the state folder is opened once by handle and
// every record is read relative to it. A folder put in its place after the
// check is never read: the forged record there would force a full hash.
func TestARenamedStateFolderCannotRedirectTheRecord(t *testing.T) {
	f, record := recordFixture(t)
	v := NewVerifier(Options{TrustPlaced: trustAll})
	first, err := v.LaunchPlaced(context.Background(), "model", []Placed{f}, record)
	if err != nil {
		t.Fatal(err)
	}
	first.Release()
	state := filepath.Dir(record)
	if err := os.Rename(state, state+"-moved"); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(state, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(record, []byte("enginefiles record v2\nproved\t0\nforged\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	again, err := v.LaunchPlaced(context.Background(), "model", []Placed{f}, record)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Release()
	if again.Hashed() != 0 {
		t.Fatal("the launch read the folder put in the state folder's place")
	}
}
