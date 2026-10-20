package programfiles

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/openabstractions/abstraction-identity/fileid"
	"github.com/openabstractions/abstraction-identity/placetest"
	"golang.org/x/sys/windows"
)

// testCaller is a caller context that ends a second before the test's
// deadline, or in ten minutes when the run has none.
func testCaller(t *testing.T) context.Context {
	t.Helper()
	end, ok := t.Deadline()
	if !ok {
		end = time.Now().Add(10*time.Minute + time.Second)
	}
	ctx, cancel := context.WithDeadline(t.Context(), end.Add(-time.Second))
	t.Cleanup(cancel)
	return ctx
}

func TestStateDirectoryReplaceWithHeldReader(t *testing.T) {
	root := t.TempDir()
	record := filepath.Join(root, "thenoise-0.9.1.files")
	state, rel := NewVerifier(Options{}).stateFor(record)
	if err := state.write(t.Context(), rel, []byte("prior")); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []string{"persistent", "caller budget", "released"} {
		t.Run(tc, func(t *testing.T) {
			name, err := windows.UTF16PtrFromString(record)
			if err != nil {
				t.Fatal(err)
			}
			reader, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE,
				nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if reader != windows.InvalidHandle {
					if err := windows.CloseHandle(reader); err != nil {
						t.Error(err)
					}
				}
			})

			want := "prior"
			switch tc {
			case "persistent", "caller budget":
				// A caller without a deadline waits renameHoldWait; a caller
				// with one waits until it ends, here past renameHoldWait.
				ctx, budget := t.Context(), renameHoldWait
				if tc == "caller budget" {
					budget = 3 * renameHoldWait
					var cancel context.CancelFunc
					ctx, cancel = context.WithTimeout(ctx, budget)
					defer cancel()
				}
				started := time.Now()
				err := state.write(ctx, rel, []byte("replacement"))
				if !errors.Is(err, windows.ERROR_ACCESS_DENIED) && !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
					t.Fatalf("held destination write: %v", err)
				}
				if elapsed := time.Since(started); elapsed < budget {
					t.Fatalf("replacement returned before the retry budget %v: %v", budget, elapsed)
				}
			default:
				caller := testCaller(t)
				done := make(chan error, 1)
				go func() { done <- state.write(caller, rel, []byte("replacement")) }()
				ticker := time.NewTicker(5 * time.Millisecond)
				defer ticker.Stop()
				deadline := time.NewTimer(time.Until(deadlineOf(caller)))
				defer deadline.Stop()
			staging:
				for {
					select {
					case err := <-done:
						t.Fatalf("write returned before the reader released: %v", err)
					case <-deadline.C:
						t.Fatal("no staged record appeared")
					case <-ticker.C:
						entries, err := os.ReadDir(root)
						if err != nil {
							t.Fatal(err)
						}
						if len(entries) == 2 {
							break staging
						}
					}
				}
				time.Sleep(100 * time.Millisecond)
				if err := windows.CloseHandle(reader); err != nil {
					t.Fatal(err)
				}
				reader = windows.InvalidHandle
				if err := <-done; err != nil {
					t.Fatalf("replacement after reader released: %v", err)
				}
				want = "replacement"
			}
			if got, err := state.read(rel); err != nil || string(got) != want {
				t.Fatalf("record = %q, %v; want %q", got, err, want)
			}
			if entries, err := os.ReadDir(root); err != nil || len(entries) != 1 || entries[0].Name() != rel {
				t.Fatalf("unexpected files after replacement: %v, %v", entries, err)
			}
		})
	}
}

func deadlineOf(ctx context.Context) time.Time {
	end, _ := ctx.Deadline()
	return end
}

func TestStateDirectoryDistinguishesNativeRootNames(t *testing.T) {
	parent := t.TempDir()
	a := filepath.Join(parent, "StateK")
	b := filepath.Join(parent, "StateK")
	for _, root := range []string{a, b} {
		if err := os.Mkdir(root, 0o700); err != nil && !os.IsExist(err) {
			t.Fatal(err)
		}
	}
	same, err := fileid.SameFile(a, b)
	if err != nil {
		t.Fatal(err)
	}
	v := NewVerifier(Options{})
	left, _ := v.stateFor(filepath.Join(a, "model.files"))
	right, _ := v.stateFor(filepath.Join(b, "model.files"))
	if left.err != nil || right.err != nil {
		t.Fatal(left.err, right.err)
	}
	if (left == right) != same {
		t.Fatalf("shared state handle = %t, volume identity = %t", left == right, same)
	}
}

func TestStateDirectoryKeepsTheAdmittedCaseAliasAfterReplacement(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "state")
	alias := filepath.Join(parent, "STATE")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	if same, err := fileid.SameFile(root, alias); err != nil || !same {
		t.Skip("the temp folder distinguishes case", err)
	}
	v := NewVerifier(Options{})
	initial, name := v.stateFor(filepath.Join(root, "model.files"))
	if initial.err != nil {
		t.Fatal(initial.err)
	}
	if err := initial.write(t.Context(), name, []byte("admitted")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(root, root+"-moved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	resolved, rel := v.stateFor(filepath.Join(alias, "model.files"))
	data, err := resolved.read(rel)
	if resolved != initial || err != nil || string(data) != "admitted" {
		t.Fatalf("same handle = %t, read %q, error %v", resolved == initial, data, err)
	}
}

func TestStateDirectoryRefusesToCreateThroughJunction(t *testing.T) {
	parent, outside := t.TempDir(), t.TempDir()
	link := filepath.Join(parent, "link")
	if err := placetest.Junction(link, outside); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Remove(link); err != nil {
			t.Error(err)
		}
	})
	record := filepath.Join(link, "missing", "nested", "model.files")
	if err := NewVerifier(Options{}).StateProblem(record); err == nil {
		t.Fatal("a state root through a junction was admitted")
	}
	if _, err := os.Lstat(filepath.Join(outside, "missing")); !os.IsNotExist(err) {
		t.Fatalf("the refused state root created a directory through the junction: %v", err)
	}
}

func TestStateDirectoryKeepsNamedComponentsBelowMissingRoot(t *testing.T) {
	root := filepath.Join(t.TempDir(), "state", "new")
	record := filepath.Join(root, "..provider", "model.files")
	v := NewVerifier(Options{StateRoot: root})
	state, rel := v.stateFor(record)
	if state.err != nil || rel != filepath.Join("..provider", "model.files") {
		t.Fatalf("record relative path %q: %v", rel, state.err)
	}
	if err := state.write(t.Context(), rel, []byte("record")); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(record); err != nil || string(data) != "record" {
		t.Fatalf("the record was not written below the configured root: %q %v", data, err)
	}
	if err := state.write(t.Context(), filepath.Join("otherwise-missing", "aux.txt"), []byte("refused")); !errors.Is(err, fileid.ErrUnsafeName) {
		t.Fatalf("unsafe record leaf returned %v", err)
	}
	if _, err := os.Lstat(filepath.Join(root, "otherwise-missing")); !os.IsNotExist(err) {
		t.Fatalf("the refused leaf created a directory: %v", err)
	}
}

// heldMeta is f's metadata as the proof reads it.
func heldMeta(t *testing.T, path string) meta {
	t.Helper()
	folders, file, err := holdPath(path)
	if err != nil {
		t.Fatal(err)
	}
	defer closeAll(append(folders, file))
	m, err := file.fileMeta()
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// setWriteTimeOnly moves a file's last-write time through SetFileTime.
func setWriteTimeOnly(t *testing.T, file string, write int64) {
	t.Helper()
	setLastWriteTime(t, file, write)
}

// Decision 2, condition 3: the key is the volume, file ID, size, last-write
// and change time and the NTFS USN. Each change below sends a new process
// to the full hash, including a same-size rewrite whose last-write and
// change times are restored through SetFileTime and FileBasicInfo, which
// only the USN shows.
func TestPlacedRecordCatchesEveryMetadataChange(t *testing.T) {
	cases := []struct {
		name    string
		change  func(t *testing.T, f Placed, before meta)
		refuses bool // the bytes differ, so the full hash refuses
	}{
		{"size", func(t *testing.T, f Placed, _ meta) {
			appendTo(t, f.Path, "!")
		}, true},
		{"last-write time", func(t *testing.T, f Placed, before meta) {
			setWriteTimeOnly(t, f.Path, before.write+10_000_000)
		}, false},
		{"change time", func(t *testing.T, f Placed, before meta) {
			setTimes(t, f.Path, before.write, before.change+10_000_000)
		}, false},
		{"rewrite with restored times", func(t *testing.T, f Placed, before meta) {
			if err := os.WriteFile(f.Path, []byte("model weights, version two"), 0o600); err != nil {
				t.Fatal(err)
			}
			setLastWriteTime(t, f.Path, before.write)
			setTimes(t, f.Path, before.write, before.change)
		}, true},
		{"same bytes, restored times (USN only)", func(t *testing.T, f Placed, before meta) {
			data, err := os.ReadFile(f.Path)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(f.Path, data, 0o600); err != nil {
				t.Fatal(err)
			}
			setTimes(t, f.Path, before.write, before.change)
		}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f, record := recordFixture(t)
			opts := Options{TrustPlaced: trustAll}
			if got, err := prove(t, opts, f, record); err != nil || got != 1 {
				t.Fatalf("first proof: %d %v", got, err)
			}
			before := heldMeta(t, f.Path)
			if !before.usnOK {
				t.Skip("the change journal is off on this volume")
			}
			time.Sleep(20 * time.Millisecond)
			c.change(t, f, before)
			after := heldMeta(t, f.Path)
			if after.usn == before.usn {
				t.Fatalf("the USN did not move: %d", after.usn)
			}
			if c.name == "rewrite with restored times" || c.name == "same bytes, restored times (USN only)" {
				if after.id != before.id || after.size != before.size || after.write != before.write || after.change != before.change {
					t.Fatalf("the fixture must differ by USN only: %+v %+v", before, after)
				}
			}
			got, err := prove(t, opts, f, record)
			if c.refuses {
				if !errors.Is(err, ErrMismatch) {
					t.Fatalf("changed bytes were proved: %d %v", got, err)
				}
				return
			}
			if err != nil || got != 1 {
				t.Fatalf("hashed %d (%v), want the full hash", got, err)
			}
		})
	}
}

func appendTo(t *testing.T, path, s string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(s); err != nil {
		t.Fatal(err)
	}
}

// Decision 2, amendment 2: an engine tree installed with the real read-only
// ACL proves by its record in new processes, and an ACL change on one of
// its files afterwards moves that file's USN and forces a full hash.
func TestRealInstallThenLaunchesAndAnACLChangeForcesAFullHash(t *testing.T) {
	tree, _ := realInstall(t)
	for i := 0; i < 2; i++ {
		if h := launch(t, NewVerifier(Options{}), tree); h.Full() {
			t.Fatalf("launch %d in a new process hashed again", i+1)
		}
	}
	file := filepath.Join(tree.Root, "engine.exe")
	if out, err := exec.Command("icacls", file, "/grant", "*S-1-5-32-545:(R)").CombinedOutput(); err != nil {
		t.Fatalf("icacls: %v %s", err, out)
	}
	if h := launch(t, NewVerifier(Options{}), tree); !h.Full() {
		t.Fatal("an ACL change after install was proved by the record")
	}
	if h := launch(t, NewVerifier(Options{}), tree); h.Full() {
		t.Fatal("the record written after the full hash was not trusted")
	}
}
