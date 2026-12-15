package programfiles

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"

	"github.com/openabstractions/abstraction-identity/go/trustedpath"
)

func placedFile(t *testing.T, dir, name, content string) Placed {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(content))
	return Placed{Path: p, Size: int64(len(content)), SHA256: hex.EncodeToString(sum[:])}
}

func TestHoldDirectoryPermitsDurableAtomicRecordUpdates(t *testing.T) {
	dir := resolvedTempDir(t)
	hold, err := HoldDirectory(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer hold.Release()
	path := filepath.Join(dir, "record.json")
	for _, value := range []string{`{"phase":"approved"}`, `{"phase":"closed"}`} {
		file, err := os.CreateTemp(dir, "record-*")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.WriteString(value); err != nil {
			file.Close()
			t.Fatal(err)
		}
		if err := file.Sync(); err != nil {
			file.Close()
			t.Fatal(err)
		}
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(file.Name(), path); err != nil {
			t.Fatal(err)
		}
		if raw, err := os.ReadFile(path); err != nil || string(raw) != value {
			t.Fatalf("record update: %s %v", raw, err)
		}
	}
	if err := hold.Release(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
}

// INF-F7: files proved where they lie, in two folders that hold other
// files too, are hashed at the first proof and, trusted in place, proved by
// their metadata after it; a changed file is refused.
func TestPlacedFilesAreProvedWhereTheyLie(t *testing.T) {
	// Placed paths follow no symbolic link; macOS's temporary folder is
	// under one.
	root := resolvedTempDir(t)
	a := placedFile(t, filepath.Join(root, "store-a"), "diffusion.gguf", "diffusion weights")
	b := placedFile(t, filepath.Join(root, "store-b", "nested"), "encoder.gguf", "encoder weights")
	placedFile(t, filepath.Join(root, "store-a"), "unrelated.bin", "someone else's file")
	a.Owners, b.Owners = trustedpath.Owners{Account: true}, trustedpath.Owners{Account: true}
	record := filepath.Join(root, "state", "placed.files")
	v := NewVerifier(Options{TrustPlaced: func(string, trustedpath.Owners) error { return nil }})
	hold, err := v.LaunchPlaced(context.Background(), "test set", []Placed{a, b}, record)
	if err != nil {
		t.Fatal(err)
	}
	if !hold.Full() {
		t.Fatal("the first proof did not hash")
	}
	if runtime.GOOS == "windows" {
		if f, err := os.OpenFile(a.Path, os.O_WRONLY, 0); err == nil {
			f.Close()
			t.Fatal("a held file opened for writing")
		}
		if err := os.Remove(b.Path); err == nil {
			t.Fatal("a held file was deleted")
		}
	}
	if err := hold.Release(); err != nil {
		t.Fatal(err)
	}
	hold, err = v.LaunchPlaced(context.Background(), "test set", []Placed{a, b}, record)
	if err != nil || hold.Full() {
		t.Fatalf("second proof: full=%v %v", hold.Full(), err)
	}
	hold.Release()
	if err := os.WriteFile(a.Path, []byte("diffusion weightZ"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := v.CheckPlaced(context.Background(), "test set", []Placed{a, b}, record); !errors.Is(err, ErrMismatch) {
		t.Fatalf("a changed file: %v", err)
	}
	wrongSize := b
	wrongSize.Size++
	if err := v.CheckPlaced(context.Background(), "test set", []Placed{wrongSize}, record); !errors.Is(err, ErrMismatch) {
		t.Fatalf("a file of another size: %v", err)
	}
	if err := v.CheckPlaced(context.Background(), "test set", []Placed{{Path: filepath.Join(root, "missing.gguf"), Size: 1, SHA256: a.SHA256}}, record); err == nil {
		t.Fatal("a missing file was proved")
	}
	for _, bad := range [][]Placed{nil, {{Path: "relative.gguf", Size: 1, SHA256: a.SHA256}}, {a, a}, {{Path: a.Path, Size: a.Size, SHA256: "ABC"}}} {
		if err := v.CheckPlaced(context.Background(), "test set", bad, record); err == nil {
			t.Fatalf("%+v was proved", bad)
		}
	}
}

// launches proves files three times with v and returns how many files each
// launch read in full.
func launches(t *testing.T, v *Verifier, files []Placed, record string) [3]int {
	t.Helper()
	var out [3]int
	for i := range out {
		hold, err := v.LaunchPlaced(context.Background(), "test set", files, record)
		if err != nil {
			t.Fatal(err)
		}
		out[i] = hold.Hashed()
		if err := hold.Release(); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

// INF-F7: the folder decides the proof of a placed file. A file on a local
// volume with a change mark no writer can set back is read once wherever it
// lies. On a network volume, a trusted file is read once; an untrusted one
// at every launch, alongside its load; in a mixed set only the untrusted
// file is read again; a file with no owners is never asked about.
func TestPlacedTrustDecidesTheShortcut(t *testing.T) {
	root := resolvedTempDir(t)
	a := placedFile(t, filepath.Join(root, "ours"), "a.gguf", "weights a")
	b := placedFile(t, filepath.Join(root, "theirs"), "b.gguf", "weights b")
	a.Owners, b.Owners = trustedpath.Owners{Account: true}, trustedpath.MachineOwners()
	var asked atomic.Int32
	only := func(trusted ...string) Options {
		return Options{TrustPlaced: func(p string, _ trustedpath.Owners) error {
			asked.Add(1)
			for _, ok := range trusted {
				if p == ok {
					return nil
				}
			}
			return trustedpath.ErrUntrusted
		}}
	}
	sealed := tempSealed(t, a)
	for _, network := range []bool{false, true} {
		if !network && !sealed {
			continue
		}
		for _, c := range []struct {
			name string
			opts Options
			want [3]int
		}{
			{"trusted", only(a.Path, b.Path), [3]int{2, 0, 0}},
			{"untrusted", only(), [3]int{2, 2, 2}},
			{"mixed", only(a.Path), [3]int{2, 1, 1}},
		} {
			if !network {
				c.want = [3]int{2, 0, 0}
			}
			got := launches(t, NewVerifier(onNetwork(c.opts, network)), []Placed{a, b}, filepath.Join(root, "state", fmt.Sprint(network), c.name+".files"))
			if got != c.want {
				t.Fatalf("network %v, %s: files read per launch %v, want %v", network, c.name, got, c.want)
			}
		}
	}
	asked.Store(0)
	bare := a
	bare.Owners = trustedpath.Owners{}
	if got := launches(t, NewVerifier(onNetwork(only(a.Path), true)), []Placed{bare}, filepath.Join(root, "state", "bare.files")); got != [3]int{1, 1, 1} || asked.Load() != 0 {
		t.Fatalf("a file with no owners: read %v, asked %d", got, asked.Load())
	}
	// The real check: a file this test made is never owned by SYSTEM alone.
	system := a
	system.Owners = trustedpath.Owners{SIDs: []string{"S-1-5-18"}}
	if got := launches(t, NewVerifier(onNetwork(Options{}, true)), []Placed{system}, filepath.Join(root, "state", "system.files")); got != [3]int{1, 1, 1} {
		t.Fatalf("a file trustedpath refuses: read %v", got)
	}
}

// onNetwork is o with every placed file read as lying on a network volume
// when on is set, and as it reads from its handle otherwise.
func onNetwork(o Options, on bool) Options {
	if on {
		o.NetworkVolume = func(string) bool { return true }
	}
	return o
}

// tempSealed reports whether the placed file f, in the test's temporary
// folder, reads a sealed binding from its handle.
func tempSealed(t *testing.T, f Placed) bool {
	t.Helper()
	h, err := openHeld(f.Path, false)
	if err != nil {
		t.Fatal(err)
	}
	defer h.close()
	m, err := h.fileMeta()
	if err != nil {
		t.Fatal(err)
	}
	return m.sealed()
}

// A held file in a folder other accounts can write keeps being hosted with
// the right proof. On a local volume its binding proves it: read once, and
// a write is caught before the next launch uses it. On a network volume
// the launch returns at once and the file is hashed alongside: Proved
// answers nil for the hashed bytes and a mismatch for changed ones.
func TestPlacedSharedFolderFileProof(t *testing.T) {
	root := resolvedTempDir(t)
	f := placedFile(t, filepath.Join(root, "shared"), "m.gguf", "shared weights")
	f.Owners, f.Alongside = trustedpath.MachineOwners(), true
	untrusted := Options{TrustPlaced: func(string, trustedpath.Owners) error { return trustedpath.ErrUntrusted }}
	ctx := t.Context()
	if tempSealed(t, f) {
		record := filepath.Join(root, "state", "sealed.files")
		v := NewVerifier(untrusted)
		if got := launches(t, v, []Placed{f}, record); got != [3]int{1, 0, 0} {
			t.Fatalf("a sealed file in a shared folder: read %v, want once", got)
		}
		if err := os.WriteFile(f.Path, []byte("shared weightZ"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := v.CheckPlaced(ctx, "test set", []Placed{f}, record); !errors.Is(err, ErrMismatch) {
			t.Fatalf("a written sealed file: %v", err)
		}
		if err := os.WriteFile(f.Path, []byte("shared weights"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	record := filepath.Join(root, "state", "network.files")
	v := NewVerifier(onNetwork(untrusted, true))
	for range 2 {
		hold, err := v.LaunchPlaced(ctx, "test set", []Placed{f}, record)
		if err != nil {
			t.Fatal(err)
		}
		if !hold.Proving() {
			t.Fatal("an unsealed file in a shared folder was not proved alongside its load")
		}
		if err := hold.Proved(ctx); err != nil {
			t.Fatalf("the proof alongside: %v", err)
		}
		hold.Release()
	}
	if err := os.WriteFile(f.Path, []byte("shared weightZ"), 0o600); err != nil {
		t.Fatal(err)
	}
	hold, err := v.LaunchPlaced(ctx, "test set", []Placed{f}, record)
	if err != nil {
		t.Fatalf("the launch waited for the proof: %v", err)
	}
	defer hold.Release()
	if err := hold.Proved(ctx); !errors.Is(err, ErrMismatch) {
		t.Fatalf("a changed file proved alongside: %v", err)
	}
}

// The real check on a file it passes: a system file that only SYSTEM,
// Administrators and TrustedInstaller can change, read in place and never
// written, is read in full once and then proved by its metadata.
func TestPlacedTrustedFileIsReadOnce(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("trustedpath checks owners and access on Windows only")
	}
	path := filepath.Join(os.Getenv("SystemRoot"), "System32", "kernel32.dll")
	if err := trustedpath.CheckFile(path, trustedpath.MachineOwners()); err != nil {
		t.Skipf("%s is not trusted in place here: %v", path, err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	f := Placed{Path: path, Size: int64(len(data)), SHA256: hex.EncodeToString(sum[:]), Owners: trustedpath.MachineOwners()}
	if got := launches(t, NewVerifier(Options{}), []Placed{f}, filepath.Join(t.TempDir(), "placed.files")); got != [3]int{1, 0, 0} {
		t.Fatalf("a trusted file: read %v, want once", got)
	}
}

// A file on a volume that keeps no change journal (FAT, exFAT) in a folder
// only the account can write has no record line that proves it. Its launch
// returns at once and the file is hashed alongside the load: Proved answers
// nil for the hashed bytes and a mismatch for changed ones.
func TestPlacedFileWithoutAJournalIsProvedAlongside(t *testing.T) {
	root := resolvedTempDir(t)
	f := placedFile(t, filepath.Join(root, "fat"), "m.gguf", "fat weights")
	f.Owners, f.Alongside = trustedpath.Owners{Account: true}, true
	v := NewVerifier(Options{TrustPlaced: func(string, trustedpath.Owners) error { return nil }})
	v.metaAs = func(_ string, m *meta) { m.usn, m.usnOK, m.journal, m.journalOK = 0, false, 0, false }
	record := filepath.Join(root, "state", "fat.files")
	ctx := t.Context()
	for range 2 {
		hold, err := v.LaunchPlaced(ctx, "test set", []Placed{f}, record)
		if err != nil {
			t.Fatal(err)
		}
		if !hold.Proving() {
			hold.Release()
			t.Fatal("a trusted file without a change journal was hashed before its load")
		}
		if err := hold.Proved(ctx); err != nil {
			t.Fatalf("the proof alongside: %v", err)
		}
		hold.Release()
	}
	if err := os.WriteFile(f.Path, []byte("fat weightZ"), 0o600); err != nil {
		t.Fatal(err)
	}
	hold, err := v.LaunchPlaced(ctx, "test set", []Placed{f}, record)
	if err != nil {
		t.Fatalf("the launch waited for the proof: %v", err)
	}
	defer hold.Release()
	if err := hold.Proved(ctx); !errors.Is(err, ErrMismatch) {
		t.Fatalf("a changed file proved alongside: %v", err)
	}
}

// A file on a share that gives it no stable ID has no binding. Trusted or
// not, its launch returns at once and the file is hashed alongside every
// load: Proved answers nil for the hashed bytes and a mismatch for changed
// ones, which ends the calls that read it.
func TestPlacedFileWithoutAStableIDIsProvedAlongside(t *testing.T) {
	root := resolvedTempDir(t)
	ctx := t.Context()
	for _, trusted := range []bool{false, true} {
		name := fmt.Sprintf("trusted-%v", trusted)
		f := placedFile(t, filepath.Join(root, name), "m.gguf", "share weights")
		f.Owners, f.Alongside = trustedpath.Owners{Account: true}, true
		v := NewVerifier(Options{TrustPlaced: func(string, trustedpath.Owners) error {
			if trusted {
				return nil
			}
			return trustedpath.ErrUntrusted
		}})
		v.metaAs = func(_ string, m *meta) { m.id = [16]byte{} }
		record := filepath.Join(root, "state", name+".files")
		for range 2 {
			hold, err := v.LaunchPlaced(ctx, "test set", []Placed{f}, record)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if !hold.Proving() {
				hold.Release()
				t.Fatalf("%s: a file without a stable ID was not proved alongside its load", name)
			}
			if err := hold.Proved(ctx); err != nil {
				t.Fatalf("%s: the proof alongside: %v", name, err)
			}
			hold.Release()
		}
		if err := os.WriteFile(f.Path, []byte("share weightZ"), 0o600); err != nil {
			t.Fatal(err)
		}
		hold, err := v.LaunchPlaced(ctx, "test set", []Placed{f}, record)
		if err != nil {
			t.Fatalf("%s: the launch waited for the proof: %v", name, err)
		}
		if err := hold.Proved(ctx); !errors.Is(err, ErrMismatch) {
			hold.Release()
			t.Fatalf("%s: a changed file proved alongside: %v", name, err)
		}
		hold.Release()
	}
}

// A placed file whose caller does not hold its answers for a proof, such as
// a tool that runs as code, is hashed in full before LaunchPlaced returns,
// also unsealed in a folder others can write: a changed file is refused
// before anything uses it.
func TestPlacedFileIsHashedBeforeUseUnlessItsCallerWaits(t *testing.T) {
	root := resolvedTempDir(t)
	f := placedFile(t, filepath.Join(root, "tool"), "7z.exe", "tool bytes")
	f.Owners = trustedpath.MachineOwners()
	v := NewVerifier(onNetwork(Options{TrustPlaced: func(string, trustedpath.Owners) error { return trustedpath.ErrUntrusted }}, true))
	record := filepath.Join(root, "state", "tool.files")
	ctx := t.Context()
	hold, err := v.LaunchPlaced(ctx, "tool", []Placed{f}, record)
	if err != nil {
		t.Fatal(err)
	}
	proving := hold.Proving()
	hold.Release()
	if proving {
		t.Fatal("a file whose caller does not wait was left to a proof alongside")
	}
	if err := os.WriteFile(f.Path, []byte("tool byteZ"), 0o600); err != nil {
		t.Fatal(err)
	}
	if hold, err := v.LaunchPlaced(ctx, "tool", []Placed{f}, record); !errors.Is(err, ErrMismatch) {
		if hold != nil {
			hold.Release()
		}
		t.Fatalf("a changed tool was handed out: %v", err)
	}
}

// A sealed file in a folder others can write whose binding no longer
// matches its record is hashed in full before LaunchPlaced returns, even
// though its caller waits for a proof alongside: a changed file is refused
// before its engine starts. The binding here is made sealed from its
// times, as a volume with a change journal reads it.
func TestASealedFileWhoseBindingChangedIsHashedBeforeItsLoad(t *testing.T) {
	root := resolvedTempDir(t)
	f := placedFile(t, filepath.Join(root, "shared"), "m.gguf", "sealed weights")
	f.Owners, f.Alongside = trustedpath.MachineOwners(), true
	v := NewVerifier(Options{TrustPlaced: func(string, trustedpath.Owners) error { return trustedpath.ErrUntrusted }})
	v.metaAs = func(_ string, m *meta) {
		m.usn, m.usnOK, m.journal, m.journalOK, m.local = uint64(m.write)^uint64(m.change), true, 7, true, true
		if m.id == [16]byte{} {
			m.id[0] = 1
		}
	}
	record := filepath.Join(root, "state", "sealed.files")
	ctx := t.Context()
	if got := launches(t, v, []Placed{f}, record); got != [3]int{1, 0, 0} {
		t.Fatalf("an unchanged sealed file: read %v, want once", got)
	}
	if err := os.WriteFile(f.Path, []byte("sealed weightZ"), 0o600); err != nil {
		t.Fatal(err)
	}
	if hold, err := v.LaunchPlaced(ctx, "test set", []Placed{f}, record); !errors.Is(err, ErrMismatch) {
		if hold != nil {
			hold.Release()
		}
		t.Fatalf("a sealed file with a changed binding was handed out: %v", err)
	}
}

// resolvedTempDir is the test's temporary folder with its links resolved.
func resolvedTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}
