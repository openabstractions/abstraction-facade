//go:build windows

package programfiles

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	identity "github.com/openabstractions/abstraction-identity"
	"github.com/openabstractions/abstraction-identity/placetest"
	"golang.org/x/sys/windows"
)

func redirectArchiveFixtureDir(t *testing.T, link, target string) {
	t.Helper()
	junction(t, link, target)
}

func TestArchiveWindowsNameKeepsLiteralAndNormalizesOrdinaryPaths(t *testing.T) {
	root := archiveTestDir(t)
	long := filepath.Join(root, strings.Repeat("a", 120), strings.Repeat("b", 120))
	for _, ordinary := range []string{
		root + `\engine`, root + `\engine.`, root + `\engine `,
		root + `\parent.\engine`, root + `\parent \engine`,
		long + `\engine`, root + `/parent/./unused/../engine`,
		`\\server\share\parent\..\engine`,
	} {
		abs, err := filepath.Abs(ordinary)
		if err != nil {
			t.Fatal(err)
		}
		name, err := archiveWindowsName(ordinary)
		if err != nil || windows.UTF16PtrToString(name) != extended(abs) {
			t.Fatalf("ordinary path %q differs from its Win32 spelling %q: %v", ordinary, abs, err)
		}
		exact := extended(ordinary)
		name, err = archiveWindowsName(exact)
		if err != nil || windows.UTF16PtrToString(name) != exact {
			t.Fatalf("the supplied extended path changed: %q, %v", exact, err)
		}
	}
	volume := `\\?\Volume{00000000-0000-0000-0000-000000000001}\parent.\engine `
	if name, err := archiveWindowsName(volume); err != nil || windows.UTF16PtrToString(name) != volume {
		t.Fatalf("the literal volume spelling changed: %v", err)
	}
	for _, invalid := range []string{"", root + "\\n\x00ul", `\\.\NUL`, root + `\*.invalid`} {
		if _, err := archiveWindowsName(invalid); err == nil {
			t.Fatalf("an invalid ordinary spelling was admitted: %q", invalid)
		}
	}
}

func TestArchiveWindowsMoveUsesExistingVolumeAndShortNames(t *testing.T) {
	t.Run("volume GUID", func(t *testing.T) {
		root := archiveTestDir(t)
		drive := filepath.VolumeName(root) + `\`
		if len(drive) != 3 {
			t.Skip("the temporary folder is not on a local drive-letter volume")
		}
		mount, err := windows.UTF16PtrFromString(drive)
		if err != nil {
			t.Fatal(err)
		}
		var buffer [windows.MAX_PATH]uint16
		if err := windows.GetVolumeNameForVolumeMountPoint(mount, &buffer[0], uint32(len(buffer))); err != nil {
			t.Skipf("the existing temporary volume has no readable GUID: %v", err)
		}
		guid := windows.UTF16ToString(buffer[:])
		volumeRoot := guid + strings.TrimPrefix(root, drive)
		if _, err := os.Stat(volumeRoot); err != nil {
			t.Skipf("the temporary folder is unavailable through its existing volume GUID: %v", err)
		}
		if err := os.WriteFile(filepath.Join(root, "stage"), []byte("owned"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := renameArchive(filepath.Join(volumeRoot, "stage"), filepath.Join(volumeRoot, "published")); err != nil {
			t.Fatal(err)
		}
		if data, err := os.ReadFile(filepath.Join(root, "published")); err != nil || string(data) != "owned" {
			t.Fatalf("the volume GUID did not publish the fixture: %q, %v", data, err)
		}
	})
	t.Run("8.3 alias", func(t *testing.T) {
		root := filepath.Join(archiveTestDir(t), "ordinary long folder")
		if err := os.Mkdir(root, 0o700); err != nil {
			t.Fatal(err)
		}
		short, err := placetest.ShortName(root)
		if err != nil {
			t.Skipf("the temporary volume has no 8.3 alias: %v", err)
		}
		if _, err := archiveFreeBytes(short); err != nil {
			t.Fatalf("free space could not be read through the 8.3 spelling: %v", err)
		}
		if err := os.WriteFile(filepath.Join(root, "stage"), []byte("owned"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := renameArchive(filepath.Join(short, "stage"), filepath.Join(short, "published")); err != nil {
			t.Fatal(err)
		}
		if data, err := os.ReadFile(filepath.Join(root, "published")); err != nil || string(data) != "owned" {
			t.Fatalf("the 8.3 spelling did not publish the fixture: %q, %v", data, err)
		}
	})
}

func TestArchiveRollbackUsesTheOrdinaryWindowsLiveSpelling(t *testing.T) {
	for _, length := range []string{"short", "long"} {
		t.Run(length, func(t *testing.T) {
			in, _ := llamaInstall(t, writeArchive(t, llamaLike...))
			parent := archiveTestDir(t)
			if length == "long" {
				parent = filepath.Join(parent, strings.Repeat("a", 120), strings.Repeat("b", 120))
			} else if len(parent)+len(`\engine.`) >= 248 {
				t.Skip("the temporary root does not supply a short Windows path")
			}
			actual := filepath.Join(parent, "engine")
			in.Tree.Root = actual + "."
			if err := os.MkdirAll(actual, 0o700); err != nil {
				t.Fatal(err)
			}
			before := snapshotArchiveObject(t, actual)
			if _, err := archiveFreeBytes(parent + `\.`); err != nil {
				t.Fatalf("free space was not read through the ordinary spelling: %v", err)
			}
			refused := errors.New("fixture publication refused after set-aside")
			real := rename
			t.Cleanup(func() { rename = real })
			rename = func(from, to string) error {
				if to == in.Tree.Root && strings.Contains(filepath.Base(from), ".partial-") {
					return refused
				}
				return real(from, to)
			}
			if _, err := NewVerifier(Options{}).InstallFromArchive(t.Context(), in); !errors.Is(err, refused) {
				t.Fatalf("the old folder was not kept before publication refused: %v", err)
			}
			assertArchiveDescriptor(t, actual, before)
			if got := names(t, actual); got != "" {
				t.Fatalf("the old folder changed: %s", got)
			}
			stage := onlyArchiveSibling(t, in.Tree.Root+".partial-*")
			if data, err := os.ReadFile(filepath.Join(stage, "version.txt")); err != nil || string(data) != "b1\n" {
				t.Fatalf("the refused stage changed: %q, %v", data, err)
			}
		})
	}
}

func TestInstallFromArchiveRefusesAnAliasOfTheLiveFolderAsStage(t *testing.T) {
	in, root := llamaInstall(t, writeArchive(t, llamaLike...))
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	in.Stage = filepath.Join(filepath.Dir(root), strings.ToUpper(filepath.Base(root)))
	if _, err := os.Stat(in.Stage); os.IsNotExist(err) {
		t.Skip("the volume treats case variants as different names")
	} else if err != nil {
		t.Fatal(err)
	}
	if _, err := NewVerifier(Options{ACL: newFakeACL()}).InstallFromArchive(t.Context(), in); err == nil || !strings.Contains(err.Error(), "is the engine folder") {
		t.Fatalf("a second spelling of the live folder was accepted as a stage: %v", err)
	}
	if got := names(t, root); got != "" {
		t.Fatalf("the refused stage changed the live folder: %s", got)
	}
	absent(t, in.Tree.Record)
}

type archiveWindowsSnapshot struct {
	info       windows.ByHandleFileInformation
	descriptor string
	control    uint16
}

func snapshotArchiveObject(t *testing.T, path string) archiveWindowsSnapshot {
	t.Helper()
	name, err := windows.UTF16PtrFromString(extended(path))
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(name, windows.READ_CONTROL|windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h)
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		t.Fatal(err)
	}
	sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|
		windows.GROUP_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION|windows.LABEL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	control, _, err := sd.Control()
	if err != nil {
		t.Fatal(err)
	}
	return archiveWindowsSnapshot{info: info, descriptor: sd.String(), control: uint16(control)}
}

func assertArchiveDescriptor(t *testing.T, path string, before archiveWindowsSnapshot) {
	t.Helper()
	after := snapshotArchiveObject(t, path)
	if before.info.VolumeSerialNumber != after.info.VolumeSerialNumber || before.info.FileIndexHigh != after.info.FileIndexHigh ||
		before.info.FileIndexLow != after.info.FileIndexLow || before.descriptor != after.descriptor || before.control != after.control {
		t.Fatalf("the retained Windows descriptor or folder identity changed: %s\nbefore: %+v\nafter: %+v", path, before, after)
	}
}

type archiveObservedACL struct {
	ACL
	unlockCalls, restrictCalls int
	refuseRestriction          func() error
}

func (a *archiveObservedACL) Unlock(root string) error {
	a.unlockCalls++
	return Unlock(root)
}

func (a *archiveObservedACL) Restrict(folders []string) error {
	a.restrictCalls++
	if a.refuseRestriction != nil {
		if err := a.refuseRestriction(); err != nil {
			return err
		}
	}
	return a.ACL.Restrict(folders)
}

func TestArchiveRefusesAnItemThatAppearsAfterAnAbsentLiveCheck(t *testing.T) {
	for _, variant := range []string{"empty folder", "matching folder", "different folder", "file", "link"} {
		for _, replace := range []bool{false, true} {
			name := variant + "/no replacement"
			if replace {
				name = variant + "/replacement"
			}
			t.Run(name, func(t *testing.T) {
				a := writeArchive(t, llamaLike...)
				in, root := llamaInstall(t, a)
				in.Replace = replace
				if err := os.MkdirAll(filepath.Dir(in.Tree.Record), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(in.Tree.Record, []byte("previous record"), 0o600); err != nil {
					t.Fatal(err)
				}
				contents := map[string]string{in.Tree.Record: "previous record"}
				snapshots := map[string]archiveWindowsSnapshot{in.Tree.Record: snapshotArchiveObject(t, in.Tree.Record)}
				in.Progress = func(done, _ int64) error {
					if done <= a.Size || len(snapshots) > 1 {
						return nil
					}
					switch variant {
					case "file":
						contents[root] = "keep this file"
					case "link":
						target := t.TempDir()
						junction(t, root, target)
						contents[filepath.Join(target, "owner.txt")] = "keep the link target"
					default:
						if err := os.Mkdir(root, 0o700); err != nil {
							return err
						}
						if variant == "matching folder" {
							for name, text := range llamaKept {
								contents[filepath.Join(root, name)] = text
							}
						} else if variant == "different folder" {
							contents[filepath.Join(root, "owner.txt")] = "keep these files"
						}
					}
					for path, text := range contents {
						if path != in.Tree.Record {
							if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
								return err
							}
							snapshots[path] = snapshotArchiveObject(t, path)
						}
					}
					snapshots[root] = snapshotArchiveObject(t, root)
					return nil
				}
				acl := &archiveObservedACL{ACL: SystemACL()}
				v := NewVerifier(Options{ACL: acl})
				moves := 0
				real := rename
				t.Cleanup(func() { rename = real })
				rename = func(from, to string) error {
					moves++
					return real(from, to)
				}
				if _, err := v.InstallFromArchive(t.Context(), in); !errors.Is(err, fs.ErrExist) || len(snapshots) < 2 {
					t.Fatalf("the newly occupied live name was not refused: %v", err)
				}
				if acl.unlockCalls != 0 || acl.restrictCalls != 0 || len(v.trees) != 0 || moves != 0 {
					t.Fatalf("a newly occupied name entered a change step: unlocks=%d restrictions=%d installs=%d moves=%d", acl.unlockCalls, acl.restrictCalls, len(v.trees), moves)
				}
				for path, before := range snapshots {
					if after := snapshotArchiveObject(t, path); after != before {
						t.Fatalf("the late item or record changed: %s\nbefore: %+v\nafter: %+v", path, before, after)
					}
				}
				for path, want := range contents {
					if data, err := os.ReadFile(path); err != nil || string(data) != want {
						t.Fatalf("late item or record bytes changed: %q, %v", data, err)
					}
				}
				stage := onlyArchiveSibling(t, root+".partial-*")
				for name, want := range llamaKept {
					if data, err := os.ReadFile(filepath.Join(stage, name)); err != nil || string(data) != want {
						t.Fatalf("the new stage changed: %q, %v", data, err)
					}
				}
				if kept, err := filepath.Glob(root + ".kept-*"); err != nil || len(kept) != 0 {
					t.Fatalf("the late item was moved: %v, %v", kept, err)
				}
			})
		}
	}
}

func TestArchiveUsesTheInitialEmptyStateWhenTheFolderGainsAFile(t *testing.T) {
	a := writeArchive(t, llamaLike...)
	in, root := llamaInstall(t, a)
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	var added bool
	var original, originalFile, occupant archiveWindowsSnapshot
	in.Progress = func(done, _ int64) error {
		if done <= a.Size || added {
			return nil
		}
		previous := filepath.Join(root, "owner.txt")
		if err := os.WriteFile(previous, []byte("old folder's file"), 0o600); err != nil {
			return err
		}
		original, originalFile = snapshotArchiveObject(t, root), snapshotArchiveObject(t, previous)
		added = true
		return nil
	}
	real := rename
	t.Cleanup(func() { rename = real })
	rename = func(from, to string) error {
		if to == root && strings.Contains(filepath.Base(from), ".partial-") {
			if err := os.WriteFile(to, []byte("new live file"), 0o600); err != nil {
				return err
			}
			occupant = snapshotArchiveObject(t, to)
		}
		return real(from, to)
	}
	acl := &archiveObservedACL{ACL: SystemACL()}
	if _, err := NewVerifier(Options{ACL: acl}).InstallFromArchive(t.Context(), in); err == nil || !added || occupant.descriptor == "" {
		t.Fatalf("the late publication was not exercised and refused: %v", err)
	}
	if acl.unlockCalls != 0 || acl.restrictCalls != 0 {
		t.Fatalf("the initially empty folder acquired ACL writes: unlocks=%d restrictions=%d", acl.unlockCalls, acl.restrictCalls)
	}
	kept := onlyArchiveSibling(t, root+".kept-*")
	stage := onlyArchiveSibling(t, root+".partial-*")
	previous := filepath.Join(kept, "owner.txt")
	for path, before := range map[string]archiveWindowsSnapshot{kept: original, previous: originalFile, root: occupant} {
		if after := snapshotArchiveObject(t, path); after != before {
			t.Fatalf("the retained object changed: %s\nbefore: %+v\nafter: %+v", path, before, after)
		}
	}
	for path, want := range map[string]string{previous: "old folder's file", root: "new live file", filepath.Join(stage, "version.txt"): "b1\n"} {
		if data, err := os.ReadFile(path); err != nil || string(data) != want {
			t.Fatalf("the retained bytes changed: %q, %v", data, err)
		}
	}
	absent(t, in.Tree.Record)
}

func TestArchiveRollbackKeepsTheDescriptorOfAnInitiallyEmptyFolder(t *testing.T) {
	for _, failure := range []string{"publish", "install", "occupied live name", "gained file then failed publish"} {
		t.Run(failure, func(t *testing.T) {
			in, root := llamaInstall(t, writeArchive(t, llamaLike...))
			if err := os.MkdirAll(root, 0o700); err != nil {
				t.Fatal(err)
			}
			before := snapshotArchiveObject(t, root)
			var gained archiveWindowsSnapshot
			gainedPath := filepath.Join(root, "owner.txt")
			if failure == "gained file then failed publish" {
				in.Progress = func(done, _ int64) error {
					if done <= in.Archive.Size || gained.descriptor != "" {
						return nil
					}
					if err := os.WriteFile(gainedPath, []byte("old folder's file"), 0o600); err != nil {
						return err
					}
					gained = snapshotArchiveObject(t, gainedPath)
					return nil
				}
			}
			refused := errors.New("fixture operation refused")
			acl := &archiveObservedACL{ACL: SystemACL()}
			if failure == "install" {
				acl.refuseRestriction = func() error { return refused }
			}
			var occupant archiveWindowsSnapshot
			real := rename
			t.Cleanup(func() { rename = real })
			rename = func(from, to string) error {
				if to == root && strings.Contains(filepath.Base(from), ".partial-") {
					if failure == "publish" || failure == "gained file then failed publish" {
						return refused
					}
					if failure == "occupied live name" {
						if err := os.Mkdir(to, 0o700); err != nil {
							return err
						}
						occupant = snapshotArchiveObject(t, to)
					}
				}
				return real(from, to)
			}
			_, err := NewVerifier(Options{ACL: acl}).InstallFromArchive(t.Context(), in)
			wantRestrictions := 0
			retained := root
			if failure == "install" {
				wantRestrictions = 1
				failed := onlyArchiveSibling(t, root+".kept-*")
				if data, readErr := os.ReadFile(filepath.Join(failed, "version.txt")); readErr != nil || string(data) != "b1\n" {
					t.Fatalf("the refused new tree was not retained: %q, %v", data, readErr)
				}
			}
			if failure == "occupied live name" {
				if err == nil || occupant.descriptor == "" {
					t.Fatalf("an occupied publication was not refused: %v", err)
				}
				assertArchiveDescriptor(t, root, occupant)
				retained = onlyArchiveSibling(t, root+".kept-*")
			} else if !errors.Is(err, refused) {
				t.Fatalf("the chosen fixture failure did not reach its step: %v", err)
			}
			if failure != "install" {
				stage := onlyArchiveSibling(t, root+".partial-*")
				if data, readErr := os.ReadFile(filepath.Join(stage, "version.txt")); readErr != nil || string(data) != "b1\n" {
					t.Fatalf("the refused stage was not retained: %q, %v", data, readErr)
				}
			}
			if acl.unlockCalls != 0 || acl.restrictCalls != wantRestrictions {
				t.Fatalf("unexpected ACL calls: unlocks=%d restrictions=%d", acl.unlockCalls, acl.restrictCalls)
			}
			assertArchiveDescriptor(t, retained, before)
			if failure == "gained file then failed publish" {
				if gained.descriptor == "" {
					t.Fatal("the initially empty folder did not gain a file")
				}
				assertArchiveDescriptor(t, gainedPath, gained)
				if data, readErr := os.ReadFile(gainedPath); readErr != nil || string(data) != "old folder's file" {
					t.Fatalf("the retained file changed: %q, %v", data, readErr)
				}
			} else if got := names(t, retained); got != "" {
				t.Fatalf("the old empty folder gained contents: %s", got)
			}
			absent(t, in.Tree.Record)
		})
	}
}

func TestArchiveRollbackRelocksThePreviouslyUnlockedFolder(t *testing.T) {
	for _, variant := range []string{"successful relock", "refused relock"} {
		t.Run(variant, func(t *testing.T) {
			in, root := llamaInstall(t, writeArchive(t, llamaLike...))
			if _, err := NewVerifier(Options{}).InstallFromArchive(t.Context(), in); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = Unlock(root) })
			before := snapshotArchiveObject(t, root)
			var opened archiveWindowsSnapshot
			failedPublish := errors.New("fixture publication refused")
			failedRelock := errors.New("fixture relock refused")
			real := rename
			t.Cleanup(func() { rename = real })
			rename = func(from, to string) error {
				if from == root && strings.Contains(filepath.Base(to), ".kept-") {
					opened = snapshotArchiveObject(t, root)
				}
				if to == root && strings.Contains(filepath.Base(from), ".partial-") {
					return failedPublish
				}
				return real(from, to)
			}
			acl := &archiveObservedACL{ACL: SystemACL()}
			if variant == "refused relock" {
				acl.refuseRestriction = func() error { return failedRelock }
			}
			_, err := NewVerifier(Options{ACL: acl}).InstallFromArchive(t.Context(), replacing(in, "b2\n"))
			if !errors.Is(err, failedPublish) || acl.unlockCalls != 1 || acl.restrictCalls != 1 ||
				opened.descriptor == "" || opened.descriptor == before.descriptor {
				t.Fatalf("the unlocked folder was not restored and relocked once: unlocks=%d restrictions=%d err=%v", acl.unlockCalls, acl.restrictCalls, err)
			}
			if variant == "refused relock" {
				if !errors.Is(err, failedRelock) {
					t.Fatalf("the refused relock was lost: %v", err)
				}
				assertArchiveDescriptor(t, root, opened)
			} else {
				assertArchiveDescriptor(t, root, before)
			}
			if data, readErr := os.ReadFile(filepath.Join(root, "version.txt")); readErr != nil || string(data) != "b1\n" {
				t.Fatalf("the restored tree changed: %q, %v", data, readErr)
			}
		})
	}
}

func TestArchiveMovesPreserveOccupiedWindowsDestinations(t *testing.T) {
	for _, step := range []string{"set aside", "publish", "retain failed install", "restore"} {
		for _, occupant := range []string{"file", "empty folder"} {
			t.Run(step+"/"+occupant, func(t *testing.T) {
				in, root := llamaInstall(t, writeArchive(t, llamaLike...))
				v := NewVerifier(Options{ACL: newFakeACL()})
				if step == "set aside" || step == "restore" {
					if _, err := v.InstallFromArchive(t.Context(), in); err != nil {
						t.Fatal(err)
					}
					in = replacing(in, "b2\n")
				}
				if step == "retain failed install" {
					v = NewVerifier(Options{ACL: failingACL{}})
				}
				var source, target string
				var sourceVersion []byte
				var occupied string
				real := rename
				t.Cleanup(func() { rename = real })
				rename = func(from, to string) error {
					publishing := strings.Contains(filepath.Base(from), ".partial-") && to == root
					if step == "restore" && publishing {
						return errors.New("publication refused by the fixture")
					}
					keepMove := from == root && strings.Contains(filepath.Base(to), ".kept-")
					restoring := strings.Contains(filepath.Base(from), ".kept-") && to == root
					if !(publishing && step == "publish" || keepMove && (step == "set aside" || step == "retain failed install") || restoring && step == "restore") {
						return real(from, to)
					}
					source, target = from, to
					var err error
					sourceVersion, err = os.ReadFile(filepath.Join(from, "version.txt"))
					if err != nil {
						return err
					}
					if occupant == "file" {
						err = os.WriteFile(to, []byte("other work"), 0o600)
					} else {
						err = os.Mkdir(to, 0o700)
					}
					if err != nil {
						return err
					}
					occupied, err = identity.FileKey(to)
					if err != nil {
						return err
					}
					return real(from, to)
				}
				if _, err := v.InstallFromArchive(t.Context(), in); err == nil || occupied == "" {
					t.Fatalf("the expected occupied move was not refused: %v", err)
				}
				current, err := identity.FileKey(target)
				if err != nil || occupied != current {
					t.Fatalf("the occupant's identity changed: %v", err)
				}
				if occupant == "file" {
					if data, err := os.ReadFile(target); err != nil || string(data) != "other work" {
						t.Fatalf("the occupant's content changed: %q, %v", data, err)
					}
				} else if got := names(t, target); got != "" {
					t.Fatalf("the empty occupant changed: %s", got)
				}
				if data, err := os.ReadFile(filepath.Join(source, "version.txt")); err != nil || string(data) != string(sourceVersion) {
					t.Fatalf("the move source changed: %q, %v", data, err)
				}
			})
		}
	}
}

func TestAbsentArchiveKeepsEveryAppearedTarget(t *testing.T) {
	if err := absentArchiveSupported(); err != nil {
		t.Skip(err)
	}
	for _, variant := range []string{"success", "present-empty", "present-full", "race-empty", "race-full", "parent-change", "bad-archive"} {
		t.Run(variant, func(t *testing.T) {
			in, root := llamaInstall(t, writeArchive(t, llamaLike...))
			in.Extra["nested/owned.txt"] = []byte("owned")
			in.Tree.Manifest = pinnedFiles(map[string]string{"llama-server.exe": "server", "ggml.dll": "ggml", "version.txt": "b1\n", "nested/owned.txt": "owned"})
			if err := os.MkdirAll(filepath.Dir(root), 0755); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = Unlock(root) })
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			create := func(full bool) {
				t.Helper()
				if err := os.Mkdir(root, 0755); err != nil {
					t.Fatal(err)
				}
				if full {
					if err := os.WriteFile(filepath.Join(root, "foreign"), []byte("keep"), 0600); err != nil {
						t.Fatal(err)
					}
				}
			}
			if strings.HasPrefix(variant, "present-") {
				create(variant == "present-full")
			}
			if variant == "bad-archive" {
				in.Archive.SHA256 = strings.Repeat("0", 64)
			}
			beforeAbsentCommit = func(string) {
				if strings.HasPrefix(variant, "race-") {
					create(variant == "race-full")
				}
				if variant == "parent-change" {
					if err := os.Rename(filepath.Dir(root), filepath.Dir(root)+".moved"); err == nil {
						t.Fatal("held parent moved")
					}
					cancel()
				}
			}
			t.Cleanup(func() { beforeAbsentCommit = nil })
			v := NewVerifier(Options{})
			_, err := v.InstallAbsentFromArchive(ctx, in)
			if variant == "success" {
				if err != nil {
					t.Fatal(err)
				}
				if err = v.Check(t.Context(), in.Tree); err != nil {
					t.Fatal(err)
				}
			} else {
				if err == nil {
					t.Fatal("absent-only install admitted", variant)
				}
				if strings.HasSuffix(variant, "full") {
					raw, e := os.ReadFile(filepath.Join(root, "foreign"))
					if e != nil || string(raw) != "keep" {
						t.Fatal("foreign target changed", e)
					}
				}
				if strings.HasSuffix(variant, "empty") {
					entries, e := os.ReadDir(root)
					if e != nil || len(entries) != 0 {
						t.Fatal("empty target changed", e)
					}
				}
				if variant == "bad-archive" || variant == "parent-change" {
					absent(t, root)
				}
				absent(t, in.Tree.Record)
			}
			stages, e := filepath.Glob(filepath.Join(filepath.Dir(root), ".vulkan.restore-*"))
			if e != nil || len(stages) != 0 {
				t.Fatal("owned stage left", stages, e, err)
			}
		})
	}
}

// INF-F3, INF-F6 on Windows: replacing a tree a running engine holds is
// refused before anything changes. The held tree keeps its read-only
// folder ACL and launches again once the engine has exited.
func TestReplacingAHeldTreeIsRefusedWithoutUnlockingIt(t *testing.T) {
	a := writeArchive(t, llamaLike...)
	in, root := llamaInstall(t, a)
	t.Cleanup(func() { Unlock(root) })
	v := NewVerifier(Options{})
	if _, err := v.InstallFromArchive(t.Context(), in); err != nil {
		t.Fatal(err)
	}
	hold, err := v.Launch(t.Context(), in.Tree)
	if err != nil {
		t.Fatal(err)
	}
	_, err = v.InstallFromArchive(t.Context(), replacing(in, "b2\n"))
	if err == nil {
		hold.Release()
		t.Fatal("a held tree was replaced")
	}
	if !errors.Is(err, ErrArchive) || !strings.Contains(err.Error(), "in use") {
		hold.Release()
		t.Fatalf("the held tree was not refused by the probe: %v", err)
	}
	if ok, err := Installed(root); err != nil || !ok {
		hold.Release()
		t.Fatalf("the held tree lost its read-only folder ACL: %v", err)
	}
	absent(t, root+".previous", root+".partial")
	if err := hold.Release(); err != nil {
		t.Fatal(err)
	}
	h, err := v.Launch(t.Context(), in.Tree)
	if err != nil {
		t.Fatalf("the tree does not launch again: %v", err)
	}
	h.Release()
}

// A hold on one file of the tree passes the probe of its folder, and the
// unlocked folder then fails to move aside. The relock gives the folder its
// read-only ACL again: the refusal comes from the rename, and the tree stays
// installed.
func TestAReplacementBlockedByAHeldFileRelocksTheTree(t *testing.T) {
	a := writeArchive(t, llamaLike...)
	in, root := llamaInstall(t, a)
	t.Cleanup(func() { Unlock(root) })
	v := NewVerifier(Options{})
	if _, err := v.InstallFromArchive(t.Context(), in); err != nil {
		t.Fatal(err)
	}
	held, err := openHeld(filepath.Join(root, "llama-server.exe"), false)
	if err != nil {
		t.Fatal(err)
	}
	_, err = v.InstallFromArchive(t.Context(), replacing(in, "b2\n"))
	if cerr := held.close(); cerr != nil {
		t.Fatal(cerr)
	}
	if err == nil || errors.Is(err, ErrArchive) {
		t.Fatalf("wanted the rename's refusal, got %v", err)
	}
	if ok, err := Installed(root); err != nil || !ok {
		t.Fatalf("the tree lost its read-only folder ACL: %v", err)
	}
	absent(t, root+".previous", root+".partial")
	h, err := v.Launch(t.Context(), in.Tree)
	if err != nil {
		t.Fatalf("the tree does not launch again: %v", err)
	}
	h.Release()
}

// INF-F6 on Windows: the archive is held with read sharing only from the
// hash to the last entry read, so no process can rewrite it between the
// two, and a writer that already holds it makes the install fail.
func TestTheArchiveIsHeldWithoutWriteSharing(t *testing.T) {
	a := writeArchive(t, llamaLike...)
	in, _ := llamaInstall(t, a)
	writable := false
	in.Progress = func(done, total int64) error {
		f, err := os.OpenFile(a.Path, os.O_WRONLY, 0)
		if err == nil {
			writable = true
			f.Close()
		}
		return nil
	}
	if _, err := NewVerifier(Options{ACL: newFakeACL()}).InstallFromArchive(t.Context(), in); err != nil {
		t.Fatal(err)
	}
	if writable {
		t.Fatal("the archive opened for writing during the install")
	}
	writer, err := os.OpenFile(a.Path, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	other, root := llamaInstall(t, a)
	if _, err := NewVerifier(Options{ACL: newFakeACL()}).InstallFromArchive(t.Context(), other); err == nil {
		t.Fatal("an archive another handle holds for writing was installed")
	} else if errors.Is(err, ErrArchive) {
		t.Fatalf("the open, not the content, should refuse: %v", err)
	}
	absent(t, root)
}

// INF-F6: a replacement of a tree with a file another program holds open
// without sharing is refused as unreadable before the folder is touched, and
// the tree is kept.
func TestAReplacementOfAnUnreadableTreeIsRefused(t *testing.T) {
	a := writeArchive(t, llamaLike...)
	in, root := llamaInstall(t, a)
	v := NewVerifier(Options{ACL: newFakeACL()})
	if _, err := v.InstallFromArchive(t.Context(), in); err != nil {
		t.Fatal(err)
	}
	name, err := windows.UTF16PtrFromString(filepath.Join(root, "llama-server.exe"))
	if err != nil {
		t.Fatal(err)
	}
	lock, err := windows.CreateFile(name, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = v.InstallFromArchive(t.Context(), replacing(in, "b2\n"))
	windows.CloseHandle(lock)
	if !errors.Is(err, ErrUnreadable) || !errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, ErrMismatch) {
		t.Fatalf("a replacement of a tree with a locked file: %v, want the unreadable refusal", err)
	}
	absent(t, root+".previous", root+".partial")
	h, err := v.Launch(t.Context(), in.Tree)
	if err != nil {
		t.Fatalf("the kept tree does not launch: %v", err)
	}
	h.Release()
}
