package programfiles

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	identity "github.com/openabstractions/abstraction-identity"
)

func TestRefuseElevatedArchiveInstallerPolicy(t *testing.T) {
	for _, tc := range []struct {
		name, platform string
		user           identity.User
		readErr        error
		refuse         bool
	}{
		{name: "windows standard or limited", platform: "windows", user: identity.User{Integrity: "medium"}},
		{name: "windows low", platform: "windows", user: identity.User{Integrity: "low"}},
		{name: "windows untrusted", platform: "windows", user: identity.User{Integrity: "untrusted"}},
		{name: "windows full or elevated default", platform: "windows", user: identity.User{Elevated: true, Integrity: "high"}, refuse: true},
		{name: "windows high regardless of elevation field", platform: "windows", user: identity.User{Integrity: "high"}, refuse: true},
		{name: "windows service", platform: "windows", user: identity.User{Integrity: "system"}, refuse: true},
		{name: "windows elevated flag", platform: "windows", user: identity.User{Elevated: true, Integrity: "medium"}, refuse: true},
		{name: "windows unreadable integrity", platform: "windows", readErr: identity.ErrNotProven, refuse: true},
		{name: "linux ordinary", platform: "linux", user: identity.User{UID: 1000}},
		{name: "linux root", platform: "linux", user: identity.User{UID: 0}, refuse: true},
		{name: "darwin ordinary", platform: "darwin", user: identity.User{UID: 501}},
		{name: "darwin root", platform: "darwin", user: identity.User{UID: 0}, refuse: true},
		{name: "darwin unreadable", platform: "darwin", readErr: identity.ErrNotProven, refuse: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := refuseElevated(tc.platform, tc.user, tc.readErr)
			if tc.refuse && !errors.Is(err, ErrArchive) || !tc.refuse && err != nil {
				t.Fatalf("archive refusal %v, want refusal %v", err, tc.refuse)
			}
		})
	}
}

func TestArchiveInstallChecksItsOwnProcessBeforeEffects(t *testing.T) {
	base := archiveTestDir(t)
	in := ArchiveInstall{
		Archive: PinnedArchive{Path: filepath.Join(base, "missing.zip"), Size: 1, SHA256: digest("x")},
		Tree: Tree{Name: "fixture", Root: filepath.Join(base, "engine"), Record: filepath.Join(base, "state", "engine.files"),
			Manifest: pinnedFiles(map[string]string{"engine.exe": "inert"})},
	}
	want := RefuseElevated()
	files := NewVerifier(Options{})
	for _, tc := range []struct {
		name    string
		install func(context.Context, ArchiveInstall) (Manifest, error)
		refusal error
	}{
		{"archive", files.InstallFromArchive, nil},
		{"absent archive", files.InstallAbsentFromArchive, absentArchiveSupported()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := tc.install(t.Context(), in)
			switch {
			case tc.refusal != nil:
				if err == nil || err.Error() != tc.refusal.Error() {
					t.Fatalf("platform refusal = %v, want %v", err, tc.refusal)
				}
			case want != nil:
				if !errors.Is(err, ErrArchive) || err.Error() != want.Error() || len(files.installs) != 0 {
					t.Fatalf("archive installer = %v, want %v before creating a tree lock", err, want)
				}
			default:
				if !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("ordinary process did not reach missing archive: %v", err)
				}
			}
			if got := names(t, base); got != "" {
				t.Fatalf("archive install changed the fixture folder: %q", got)
			}
		})
	}
}

// zipEntry is one archive entry; dir marks a folder entry.
type zipEntry struct {
	name, content string
	dir           bool
}

var archiveTime = time.Date(2026, 9, 6, 13, 22, 26, 0, time.UTC)

// writeArchive writes a ZIP of entries and returns its pin.
func writeArchive(t *testing.T, entries ...zipEntry) PinnedArchive {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, e := range entries {
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate, Modified: archiveTime}
		if e.dir {
			h.SetMode(0o755 | os.ModeDir)
		}
		f, err := w.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if !e.dir {
			if _, err := f.Write([]byte(e.content)); err != nil {
				t.Fatal(err)
			}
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
	return PinnedArchive{Path: path, Size: int64(buf.Len()), SHA256: hex.EncodeToString(sum[:])}
}

// llamaLike is a flat archive of kept files and two the review excludes.
var llamaLike = []zipEntry{
	{name: "llama-server.exe", content: "server"},
	{name: "ggml.dll", content: "ggml"},
	{name: "llama-cli.exe", content: "cli"},
	{name: "ggml-rpc-server.exe", content: "rpc"},
}

func pinnedFiles(files map[string]string) Manifest {
	var m Manifest
	for name, content := range files {
		m.Files = append(m.Files, File{Path: name, Size: int64(len(content)), SHA256: digest(content)})
	}
	sort.Slice(m.Files, func(i, j int) bool { return m.Files[i].Path < m.Files[j].Path })
	return m
}

var llamaKept = map[string]string{"llama-server.exe": "server", "ggml.dll": "ggml", "version.txt": "b1\n"}

func archiveTestDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// skipElevated skips a test that installs an archive when this process is
// elevated, since the install refuses an elevated process by its own rule.
func skipElevated(t *testing.T) {
	t.Helper()
	if err := RefuseElevated(); err != nil {
		t.Skipf("archive installs run only from a process that is not elevated: %v", err)
	}
}

func llamaInstall(t *testing.T, a PinnedArchive) (ArchiveInstall, string) {
	t.Helper()
	skipElevated(t)
	base := archiveTestDir(t)
	root := filepath.Join(base, "bin", "vulkan")
	return ArchiveInstall{
		Archive:  a,
		Tree:     Tree{Name: "llama", Root: root, Manifest: pinnedFiles(llamaKept), Record: filepath.Join(base, "state", "llama.files")},
		Excluded: []string{"llama-cli.exe", "ggml-rpc-server.exe"},
		Extra:    map[string][]byte{"version.txt": []byte("b1\n")},
	}, root
}

func names(t *testing.T, dir string) string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return strings.Join(out, ",")
}

func absent(t *testing.T, paths ...string) {
	t.Helper()
	for _, p := range paths {
		if _, err := os.Lstat(p); !os.IsNotExist(err) {
			t.Fatalf("%s remains: %v", p, err)
		}
	}
}

// INF-F6: the kept entries are chosen by pinned name, the excluded ones are
// never written, the provider's extra file joins them, and the tree is
// installed with the read-only ACL and its record. Files keep the archive's
// modification time.
func TestInstallFromArchiveWritesOnlyThePinnedFiles(t *testing.T) {
	a := writeArchive(t, llamaLike...)
	in, root := llamaInstall(t, a)
	acl := newFakeACL()
	v := NewVerifier(Options{ACL: acl})
	var last, total int64
	in.Progress = func(done, all int64) error { last, total = done, all; return nil }
	m, err := v.InstallFromArchive(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	if m.Pin() != in.Tree.Manifest.Pin() {
		t.Fatal("the returned manifest is not the installed one")
	}
	if got := names(t, root); got != "ggml.dll,llama-server.exe,version.txt" {
		t.Fatalf("installed %s", got)
	}
	if !acl.restricted[root] {
		t.Fatal("the installed folder has no read-only ACL")
	}
	if _, err := os.Stat(in.Tree.Record); err != nil {
		t.Fatalf("no record: %v", err)
	}
	if info, err := os.Stat(filepath.Join(root, "ggml.dll")); err != nil || !info.ModTime().Equal(archiveTime) {
		t.Fatalf("modification time not kept: %v", err)
	}
	if want := a.Size + int64(len("server")+len("ggml")); last != want || total != want {
		t.Fatalf("progress %d of %d, wanted %d", last, total, want)
	}
	absent(t, root+".partial", root+".previous")
	if h, err := v.Launch(t.Context(), in.Tree); err != nil {
		t.Fatalf("the installed tree does not launch: %v", err)
	} else {
		h.Release()
	}
}

// INF-F6: an archive other than the pinned one, an entry outside the pin,
// a missing, resized or changed entry, a duplicate, an unsafe name or a
// link refuses the install and leaves no folder, stage or backup.
func TestInstallFromArchiveRefusals(t *testing.T) {
	good := writeArchive(t, llamaLike...)
	// Names compare as the file system compares them (INF-F1,
	// identity.SamePathName): GGML.dll is ggml.dll a second time where names
	// ignore case (Windows) and a name outside the pin elsewhere.
	otherCase := "outside the pin"
	if identity.SamePathName("GGML.dll", "ggml.dll") {
		otherCase = "twice"
	}
	for name, c := range map[string]struct {
		archive PinnedArchive
		change  func(*ArchiveInstall)
		says    string
	}{
		"another digest":   {good, func(in *ArchiveInstall) { in.Archive.SHA256 = strings.Repeat("0", 64) }, "is not the pinned"},
		"another size":     {good, func(in *ArchiveInstall) { in.Archive.Size++ }, "is not the pinned"},
		"entry outside":    {writeArchive(t, append(llamaLike, zipEntry{name: "version.dll", content: "planted"})...), nil, "outside the pin"},
		"extra in archive": {writeArchive(t, append(llamaLike, zipEntry{name: "version.txt", content: "b1\n"})...), nil, "outside the pin"},
		"missing entry":    {writeArchive(t, llamaLike[1:]...), nil, "holds no llama-server.exe"},
		"changed entry":    {writeArchive(t, append([]zipEntry{{name: "llama-server.exe", content: "SERVER"}}, llamaLike[1:]...)...), nil, "wanted"},
		"resized entry":    {writeArchive(t, append([]zipEntry{{name: "llama-server.exe", content: "server!"}}, llamaLike[1:]...)...), nil, "wanted 6"},
		"duplicate":        {writeArchive(t, append(llamaLike, zipEntry{name: "ggml.dll", content: "ggml"})...), nil, "twice"},
		"other case":       {writeArchive(t, append(llamaLike, zipEntry{name: "GGML.dll", content: "ggml"})...), nil, otherCase},
		"no derive or pin": {good, func(in *ArchiveInstall) { in.Tree.Manifest = Manifest{}; in.Extra = nil }, "a manifest or Derive"},
		"extra not pinned": {good, func(in *ArchiveInstall) { in.Extra["version.txt"] = []byte("b2\n") }, "extra file"},
		"relative archive": {good, func(in *ArchiveInstall) { in.Archive.Path = "engine.zip" }, "absolute"},
	} {
		t.Run(name, func(t *testing.T) {
			in, root := llamaInstall(t, c.archive)
			if c.change != nil {
				c.change(&in)
			}
			_, err := NewVerifier(Options{ACL: newFakeACL()}).InstallFromArchive(t.Context(), in)
			if err == nil || !strings.Contains(err.Error(), c.says) {
				t.Fatalf("%v, wanted a refusal saying %q", err, c.says)
			}
			absent(t, root, root+".partial", root+".previous")
		})
	}
	for _, bad := range []string{"../evil.dll", "./../evil.dll", "/abs.dll", "a/../../evil.dll", `a\..\evil.dll`, "C:/evil.dll",
		"a:stream", "NUL", "com1.dll", "Lib/aux", "Lib/Lpt9.tar.gz", "./con", "a /b", "a./b", "a\x01b"} {
		t.Run("name "+bad, func(t *testing.T) {
			a := writeArchive(t, zipEntry{name: bad, content: "x"})
			base := t.TempDir()
			root := filepath.Join(base, "e")
			_, err := NewVerifier(Options{ACL: newFakeACL()}).InstallFromArchive(t.Context(), ArchiveInstall{Archive: a,
				Tree: Tree{Root: root, Record: filepath.Join(base, "e.files")}, Derive: func(Manifest) error { return nil }})
			if !errors.Is(err, ErrArchive) {
				t.Fatalf("entry %q: %v", bad, err)
			}
			absent(t, root, filepath.Join(base, "evil.dll"), root+".partial")
		})
	}
}

// A non-empty folder that proves against the pin is kept without reading
// the archive; one that does not is refused, or replaced under Replace with
// the whole old folder kept under a new name.
func TestInstallFromArchiveKeepsOrReplacesAnExistingFolder(t *testing.T) {
	a := writeArchive(t, llamaLike...)
	in, root := llamaInstall(t, a)
	v := NewVerifier(Options{ACL: newFakeACL()})
	if _, err := v.InstallFromArchive(t.Context(), in); err != nil {
		t.Fatal(err)
	}
	kept := in
	kept.Archive.Path = filepath.Join(t.TempDir(), "absent.zip")
	if _, err := v.InstallFromArchive(t.Context(), kept); err != nil {
		t.Fatalf("a proving folder was not kept: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "version.txt"), []byte("b0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "personal.txt"), []byte("person's fixture bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := v.InstallFromArchive(t.Context(), in); err == nil || !strings.Contains(err.Error(), "not empty") {
		t.Fatalf("another build was replaced without Replace: %v", err)
	}
	if data, _ := os.ReadFile(filepath.Join(root, "version.txt")); string(data) != "b0\n" {
		t.Fatal("a refused install changed the folder")
	}
	in.Replace = true
	_, err := v.InstallFromArchive(t.Context(), in)
	if runtime.GOOS != "windows" {
		if !errors.Is(err, ErrArchive) || !strings.Contains(err.Error(), "cannot be replaced") {
			t.Fatalf("an existing Unix tree was accepted for replacement: %v", err)
		}
		if got := names(t, filepath.Dir(root)); got != filepath.Base(root) {
			t.Fatalf("the refused replacement changed the parent: %s", got)
		}
		if data, err := os.ReadFile(filepath.Join(root, "personal.txt")); err != nil || string(data) != "person's fixture bytes" {
			t.Fatalf("the refused replacement changed the earlier file: %q, %v", data, err)
		}
		return
	}
	if err != nil {
		t.Fatalf("Replace: %v", err)
	}
	if data, _ := os.ReadFile(filepath.Join(root, "version.txt")); string(data) != "b1\n" {
		t.Fatal("the folder was not replaced")
	}
	old := onlyArchiveSibling(t, root+".kept-*")
	if data, err := os.ReadFile(filepath.Join(old, "version.txt")); err != nil || string(data) != "b0\n" {
		t.Fatalf("the old folder was not kept: %q, %v", data, err)
	}
	if data, err := os.ReadFile(filepath.Join(old, "personal.txt")); err != nil || string(data) != "person's fixture bytes" {
		t.Fatalf("an extra old file was not kept: %q, %v", data, err)
	}
	absent(t, root+".previous", root+".partial")
}

func TestArchiveSpaceIsCheckedBeforeAnyStage(t *testing.T) {
	a := writeArchive(t, llamaLike...)
	in, root := llamaInstall(t, a)
	previous := freeBytes
	t.Cleanup(func() { freeBytes = previous })
	freeBytes = func(string) (uint64, error) { return 0, nil }
	var required int64 = 64 << 20
	for _, file := range in.Tree.Manifest.Files {
		required += file.Size
	}
	v := NewVerifier(Options{ACL: newFakeACL()})
	if _, err := v.InstallFromArchive(t.Context(), in); err == nil ||
		!strings.Contains(err.Error(), fmt.Sprintf("%d bytes", required)) {
		t.Fatalf("the insufficient-space result did not name the bytes required: %v", err)
	}
	absent(t, filepath.Dir(root), in.Tree.Record)
	freeBytes = func(string) (uint64, error) { return 0, errors.New("free space unavailable") }
	if _, err := v.InstallFromArchive(t.Context(), in); err != nil {
		t.Fatalf("an unknown capacity blocked a valid install: %v", err)
	}
}

func TestInstallFromArchiveKeepsAnEmptyDestinationFolder(t *testing.T) {
	in, root := llamaInstall(t, writeArchive(t, llamaLike...))
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	_, err := NewVerifier(Options{ACL: newFakeACL()}).InstallFromArchive(t.Context(), in)
	if runtime.GOOS != "windows" {
		if !errors.Is(err, ErrArchive) || names(t, root) != "" || names(t, filepath.Dir(root)) != filepath.Base(root) {
			t.Fatalf("an existing empty Unix tree was changed or accepted: %v", err)
		}
		absent(t, in.Tree.Record)
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	kept := onlyArchiveSibling(t, root+".kept-*")
	if got := names(t, kept); got != "" {
		t.Fatalf("the earlier empty folder changed: %s", got)
	}
}

func onlyArchiveSibling(t *testing.T, pattern string) string {
	t.Helper()
	found, err := filepath.Glob(pattern)
	if err != nil || len(found) != 1 {
		t.Fatalf("archive siblings for %q: %v, %v", pattern, found, err)
	}
	return found[0]
}

// failingACL refuses to restrict, so Install fails after the new tree moved
// into place.
type failingACL struct{}

func (failingACL) Restrict([]string) error     { return errors.New("restrict refused") }
func (failingACL) Check(string, *Handle) error { return nil }

// A replacement whose install fails returns the old folder to its place,
// and keeps the failed tree. Old leftovers do not block another install.
func TestInstallFromArchiveRollsBackAFailedReplacement(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("only Windows stages a replacement for an existing tree")
	}
	a := writeArchive(t, llamaLike...)
	in, root := llamaInstall(t, a)
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "version.txt"), []byte("b0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	in.Replace = true
	if _, err := NewVerifier(Options{ACL: failingACL{}}).InstallFromArchive(t.Context(), in); err == nil || !strings.Contains(err.Error(), "restrict refused") {
		t.Fatalf("a failed install was reported as %v", err)
	}
	if got := names(t, root); got != "version.txt" {
		t.Fatalf("the old folder was not restored: %s", got)
	}
	failed := onlyArchiveSibling(t, root+".kept-*")
	if data, err := os.ReadFile(filepath.Join(failed, "llama-server.exe")); err != nil || string(data) != "server" {
		t.Fatalf("the failed folder was not kept: %q, %v", data, err)
	}
	for _, path := range []string{root + ".previous", root + ".partial"} {
		if err := os.Mkdir(path, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, "old.txt"), []byte("keep"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := NewVerifier(Options{ACL: newFakeACL()}).InstallFromArchive(t.Context(), in); err != nil {
		t.Fatalf("an earlier kept or legacy folder blocked another install: %v", err)
	}
	for _, path := range []string{root + ".previous", root + ".partial"} {
		if data, err := os.ReadFile(filepath.Join(path, "old.txt")); err != nil || string(data) != "keep" {
			t.Fatalf("the older folder changed: %q, %v", data, err)
		}
	}
}

// A derived install takes every file entry under the prefix, skips folder
// entries, hands the recorded manifest to Derive before anything is
// published, and keeps a proving existing folder.
func TestInstallFromArchiveDerivesTheManifest(t *testing.T) {
	a := writeArchive(t,
		zipEntry{name: "./", dir: true}, zipEntry{name: "./Lib/", dir: true},
		zipEntry{name: "./thenoise.bat", content: "@echo off\r\n"},
		zipEntry{name: "./Lib/a.py", content: "print(1)\n"})
	skipElevated(t)
	base := archiveTestDir(t)
	root := filepath.Join(base, "e")
	want := pinnedFiles(map[string]string{"thenoise.bat": "@echo off\r\n", "Lib/a.py": "print(1)\n"})
	in := ArchiveInstall{Archive: a, Prefix: "./", Tree: Tree{Root: root, Record: filepath.Join(base, "e.files")}}
	refused := errors.New("not the pinned manifest")
	in.Derive = func(m Manifest) error { return refused }
	v := NewVerifier(Options{ACL: newFakeACL()})
	if _, err := v.InstallFromArchive(t.Context(), in); !errors.Is(err, refused) {
		t.Fatalf("Derive's refusal: %v", err)
	}
	absent(t, root, root+".partial")
	var seen Manifest
	in.Derive = func(m Manifest) error { seen = m; return nil }
	m, err := v.InstallFromArchive(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	if m.Pin() != want.Pin() || seen.Pin() != want.Pin() {
		t.Fatalf("derived %v, wanted %v", m.Files, want.Files)
	}
	if data, err := os.ReadFile(filepath.Join(root, "Lib", "a.py")); err != nil || string(data) != "print(1)\n" {
		t.Fatalf("Lib/a.py: %q %v", data, err)
	}
	if _, err := v.InstallFromArchive(t.Context(), in); err != nil {
		t.Fatalf("a proving folder was not kept: %v", err)
	}
	got, err := ArchiveManifest(t.Context(), a, "./")
	if err != nil || got.Pin() != want.Pin() {
		t.Fatalf("ArchiveManifest: %v %v", got.Files, err)
	}
	// A derived install replaces no folder: Replace is refused, and a folder
	// that does not prove is refused as it is.
	replace := in
	replace.Replace = true
	if _, err := v.InstallFromArchive(t.Context(), replace); err == nil || !strings.Contains(err.Error(), "replaces no folder") {
		t.Fatalf("a derived install with Replace: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "stray.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := v.InstallFromArchive(t.Context(), in); err == nil || !strings.Contains(err.Error(), "not empty") {
		t.Fatalf("a derived install over a stray file: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "stray.txt")); err != nil {
		t.Fatal("a refused derived install changed the folder")
	}
}

// Progress names the archive's size as the total while the archive is
// hashed, before the entries are planned.
func TestProgressHasATotalWhileTheArchiveIsHashed(t *testing.T) {
	a := writeArchive(t, llamaLike...)
	in, _ := llamaInstall(t, a)
	in.Archive.SHA256 = strings.Repeat("0", 64)
	var total int64 = -1
	in.Progress = func(done, all int64) error { total = all; return nil }
	if _, err := NewVerifier(Options{ACL: newFakeACL()}).InstallFromArchive(t.Context(), in); err == nil {
		t.Fatal("another digest was accepted")
	}
	if total != a.Size {
		t.Fatalf("total %d while hashing, wanted %d", total, a.Size)
	}
}

// A caller's stage must be an empty folder beside the tree, and is moved
// after the install.
func TestInstallFromArchiveUsesTheCallersStage(t *testing.T) {
	a := writeArchive(t, llamaLike...)
	for _, suffix := range []string{"-custom", ".previous", ".partial", ".partial-" + strings.Repeat("a", 32), ".kept-" + strings.Repeat("b", 32)} {
		t.Run(suffix, func(t *testing.T) {
			in, root := llamaInstall(t, a)
			in.Stage = root + suffix
			if err := os.MkdirAll(in.Stage, 0o755); err != nil {
				t.Fatal(err)
			}
			if _, err := NewVerifier(Options{ACL: newFakeACL()}).InstallFromArchive(t.Context(), in); err != nil {
				t.Fatal(err)
			}
			absent(t, in.Stage)
			if data, err := os.ReadFile(filepath.Join(root, "version.txt")); err != nil || string(data) != "b1\n" {
				t.Fatalf("the exact supplied stage was not published: %q, %v", data, err)
			}
		})
	}
	other, root2 := llamaInstall(t, a)
	other.Stage = archiveTestDir(t)
	if _, err := NewVerifier(Options{ACL: newFakeACL()}).InstallFromArchive(t.Context(), other); err == nil || !strings.Contains(err.Error(), "beside") {
		t.Fatalf("a stage elsewhere was used with no live parent: %v", err)
	}
	if err := os.Mkdir(filepath.Dir(root2), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := NewVerifier(Options{ACL: newFakeACL()}).InstallFromArchive(t.Context(), other); err == nil || !strings.Contains(err.Error(), "beside") {
		t.Fatalf("a stage with an unrelated parent was used: %v", err)
	}
	absent(t, root2)
}

func TestInstallFromArchiveRefusesANonemptyCallerStage(t *testing.T) {
	in, root := llamaInstall(t, writeArchive(t, llamaLike...))
	in.Stage = root + ".previous"
	if err := os.MkdirAll(in.Stage, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(in.Stage, "owner.txt")
	if err := os.WriteFile(path, []byte("keep this"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewVerifier(Options{ACL: newFakeACL()}).InstallFromArchive(t.Context(), in); err == nil {
		t.Fatal("an occupied caller stage was accepted")
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "keep this" || names(t, in.Stage) != "owner.txt" {
		t.Fatalf("the occupied caller stage was changed: %q, %v", got, err)
	}
	absent(t, root, in.Tree.Record)
}

func TestInstallFromArchiveRefusesARedirectedCallerStage(t *testing.T) {
	in, root := llamaInstall(t, writeArchive(t, llamaLike...))
	if err := os.MkdirAll(filepath.Dir(root), 0o700); err != nil {
		t.Fatal(err)
	}
	ordinary := t.TempDir()
	in.Stage = filepath.Join(filepath.Dir(root), ".caller-stage")
	redirectArchiveFixtureDir(t, in.Stage, ordinary)
	if _, err := NewVerifier(Options{ACL: newFakeACL()}).InstallFromArchive(t.Context(), in); err == nil {
		t.Fatal("a redirected caller stage was admitted")
	}
	if got := names(t, ordinary); got != "" {
		t.Fatalf("the refused stage changed its target: %s", got)
	}
	absent(t, root, in.Tree.Record)
}

func TestInstallFromArchiveWorksThroughALinkedParent(t *testing.T) {
	for _, variant := range []string{"first and matching", "caller stage", "replacement"} {
		t.Run(variant, func(t *testing.T) {
			if variant == "replacement" && runtime.GOOS != "windows" {
				t.Skip("only Windows stages a replacement for an existing tree")
			}
			in, _ := llamaInstall(t, writeArchive(t, llamaLike...))
			target := archiveTestDir(t)
			linked := filepath.Join(archiveTestDir(t), "linked")
			redirectArchiveFixtureDir(t, linked, target)
			in.Tree.Root = filepath.Join(linked, "nested", "engine")
			actual := filepath.Join(target, "nested", "engine")
			spaceChecked := false
			if variant == "first and matching" {
				before := freeBytes
				t.Cleanup(func() { freeBytes = before })
				freeBytes = func(dir string) (uint64, error) {
					spaceChecked = true
					checked, err := os.Stat(dir)
					if err != nil {
						t.Fatal(err)
					}
					want, err := os.Stat(target)
					if err != nil || !os.SameFile(checked, want) {
						t.Fatalf("the space check did not reach the linked parent: %v", err)
					}
					return before(dir)
				}
			}
			if variant == "caller stage" {
				in.Stage = in.Tree.Root + ".previous"
				if err := os.MkdirAll(in.Stage, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			v := NewVerifier(Options{ACL: newFakeACL()})
			if _, err := v.InstallFromArchive(t.Context(), in); err != nil {
				t.Fatal(err)
			}
			want := "b1\n"
			switch variant {
			case "first and matching":
				if !spaceChecked {
					t.Fatal("the missing parent bypassed the space check")
				}
				in.Archive.Path = filepath.Join(target, "absent.zip")
				if _, err := v.InstallFromArchive(t.Context(), in); err != nil {
					t.Fatalf("the matching tree needed the original archive: %v", err)
				}
			case "caller stage":
				absent(t, in.Stage)
			case "replacement":
				want = "b2\n"
				if _, err := v.InstallFromArchive(t.Context(), replacing(in, want)); err != nil {
					t.Fatal(err)
				}
				kept := onlyArchiveSibling(t, actual+".kept-*")
				if data, err := os.ReadFile(filepath.Join(kept, "version.txt")); err != nil || string(data) != "b1\n" {
					t.Fatalf("the previous tree was not kept: %q, %v", data, err)
				}
			}
			if data, err := os.ReadFile(filepath.Join(actual, "version.txt")); err != nil || string(data) != want {
				t.Fatalf("the linked tree did not publish the pinned bytes: %q, %v", data, err)
			}
		})
	}
}

// Unlock returns full control of root and its subfolders: the fake forgets
// that it restricted them.
func (f *fakeACL) Unlock(root string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for folder := range f.restricted {
		if folder == root || strings.HasPrefix(folder, root+string(filepath.Separator)) {
			delete(f.restricted, folder)
		}
	}
	return nil
}

// replacing is an install of a build whose version.txt differs from the
// installed one, with Replace.
func replacing(in ArchiveInstall, version string) ArchiveInstall {
	files := map[string]string{}
	for k, v := range llamaKept {
		files[k] = v
	}
	files["version.txt"] = version
	in.Tree.Manifest = pinnedFiles(files)
	in.Extra = map[string][]byte{"version.txt": []byte(version)}
	in.Replace = true
	return in
}

// failRename makes rename fail for every move whose source match picks.
func failRename(t *testing.T, match func(src, dst string) bool) {
	t.Helper()
	real := rename
	t.Cleanup(func() { rename = real })
	rename = func(src, dst string) error {
		if match(src, dst) {
			return errors.New("rename refused by the test")
		}
		return real(src, dst)
	}
}

// INF-F3, INF-F6: a replacement that fails after the old tree was unlocked
// leaves the old tree with its read-only folder ACL, whether the old tree
// could not move aside or the new one could not move in, and the old tree
// launches again.
func TestAFailedReplacementKeepsTheTreeReadOnly(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("only Windows stages a replacement for an existing tree")
	}
	for name, match := range map[string]func(src, dst string) bool{
		"old tree stays":     func(src, dst string) bool { return strings.Contains(filepath.Base(dst), ".kept-") },
		"new tree stays out": func(src, dst string) bool { return strings.Contains(filepath.Base(src), ".partial-") },
	} {
		t.Run(name, func(t *testing.T) {
			a := writeArchive(t, llamaLike...)
			in, root := llamaInstall(t, a)
			acl := newFakeACL()
			v := NewVerifier(Options{ACL: acl})
			if _, err := v.InstallFromArchive(t.Context(), in); err != nil {
				t.Fatal(err)
			}
			failRename(t, match)
			if _, err := v.InstallFromArchive(t.Context(), replacing(in, "b2\n")); err == nil {
				t.Fatal("a failed replacement reported success")
			}
			if !acl.restricted[root] {
				t.Fatal("the old tree lost its read-only folder ACL")
			}
			stage := onlyArchiveSibling(t, root+".partial-*")
			if data, err := os.ReadFile(filepath.Join(stage, "version.txt")); err != nil || string(data) != "b2\n" {
				t.Fatalf("the refused stage was not kept: %q, %v", data, err)
			}
			h, err := v.Launch(t.Context(), in.Tree)
			if err != nil {
				t.Fatalf("the old tree does not launch: %v", err)
			}
			h.Release()
		})
	}
}

func TestArchiveRollbackKeepsTheTreesWhenTheLiveNameIsOccupied(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("only Windows stages a replacement for an existing tree")
	}
	in, root := llamaInstall(t, writeArchive(t, llamaLike...))
	v := NewVerifier(Options{ACL: newFakeACL()})
	if _, err := v.InstallFromArchive(t.Context(), in); err != nil {
		t.Fatal(err)
	}
	publicationStopped := errors.New("publication stopped")
	real := rename
	t.Cleanup(func() { rename = real })
	rename = func(from, to string) error {
		if !strings.Contains(filepath.Base(from), ".partial-") {
			return real(from, to)
		}
		if err := os.Mkdir(to, 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(to, "other.txt"), []byte("other work"), 0o600); err != nil {
			return err
		}
		return publicationStopped
	}
	if _, err := v.InstallFromArchive(t.Context(), replacing(in, "b2\n")); !errors.Is(err, publicationStopped) || !strings.Contains(err.Error(), "could not return") {
		t.Fatalf("the failed publication did not report retained rollback: %v", err)
	}
	kept := onlyArchiveSibling(t, root+".kept-*")
	stage := onlyArchiveSibling(t, root+".partial-*")
	for path, want := range map[string]string{
		filepath.Join(root, "other.txt"):    "other work",
		filepath.Join(kept, "version.txt"):  "b1\n",
		filepath.Join(stage, "version.txt"): "b2\n",
	} {
		if data, err := os.ReadFile(path); err != nil || string(data) != want {
			t.Fatalf("a retained fixture changed: %q, %v", data, err)
		}
	}
}

// Two installs of one tree through one verifier run one after the other:
// the second waits while the first extracts into its stage, then keeps the
// tree the first installed. Neither destroys the other's stage.
func TestConcurrentInstallsOfOneTreeAreSerialised(t *testing.T) {
	a := writeArchive(t, llamaLike...)
	in, root := llamaInstall(t, a)
	v := NewVerifier(Options{ACL: newFakeACL()})
	extracting, release := make(chan struct{}), make(chan struct{})
	first := in
	var once sync.Once
	first.Progress = func(done, total int64) error {
		if done > a.Size {
			once.Do(func() { close(extracting); <-release })
		}
		return nil
	}
	errs := make(chan error, 2)
	go func() { _, err := v.InstallFromArchive(context.Background(), first); errs <- err }()
	<-extracting
	go func() { _, err := v.InstallFromArchive(context.Background(), in); errs <- err }()
	time.Sleep(200 * time.Millisecond)
	close(release)
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatalf("a concurrent install failed: %v", err)
		}
	}
	if got := names(t, root); got != "ggml.dll,llama-server.exe,version.txt" {
		t.Fatalf("installed %s", got)
	}
	absent(t, root+".partial", root+".previous")
}

// Cancelling stops the install and leaves nothing behind.
func TestInstallFromArchiveStopsWhenCancelled(t *testing.T) {
	a := writeArchive(t, llamaLike...)
	in, root := llamaInstall(t, a)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := NewVerifier(Options{ACL: newFakeACL()}).InstallFromArchive(ctx, in); !errors.Is(err, context.Canceled) {
		t.Fatalf("a cancelled install: %v", err)
	}
	absent(t, root, root+".partial")
}

func TestArchiveCancellationKeepsTheStartedStage(t *testing.T) {
	a := writeArchive(t, llamaLike...)
	in, root := llamaInstall(t, a)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	in.Progress = func(done, _ int64) error {
		if done > a.Size {
			cancel()
			return ctx.Err()
		}
		return nil
	}
	if _, err := NewVerifier(Options{ACL: newFakeACL()}).InstallFromArchive(ctx, in); !errors.Is(err, context.Canceled) {
		t.Fatalf("a cancelled unpack reported %v", err)
	}
	stage := onlyArchiveSibling(t, root+".partial-*")
	if data, err := os.ReadFile(filepath.Join(stage, "llama-server.exe")); err != nil || string(data) != "server" {
		t.Fatalf("the started archive stage was changed: %q, %v", data, err)
	}
	absent(t, root, in.Tree.Record)
}

// A package archive's other build folder is skipped whole, including files
// only that build's tree manifest lists.
func TestInstallFromArchiveSkipsExcludedFolders(t *testing.T) {
	skipElevated(t)
	a := writeArchive(t,
		zipEntry{name: "oa-engine.json", content: "{}"},
		zipEntry{name: "windows-x64-cpu/llama-server.exe", content: "server"},
		zipEntry{name: "windows-x64-cpu/ggml.dll", content: "ggml"},
		zipEntry{name: "windows-x64-vulkan/", dir: true},
		zipEntry{name: "windows-x64-vulkan/lib/only-in-its-tree.dll", content: "tree"})
	base := archiveTestDir(t)
	root := filepath.Join(base, "pkg", "windows-x64-cpu")
	in := ArchiveInstall{Archive: a, Prefix: "windows-x64-cpu/", Excluded: []string{"oa-engine.json"},
		Tree: Tree{Name: "cpu", Root: root, Manifest: pinnedFiles(map[string]string{"llama-server.exe": "server", "ggml.dll": "ggml"}), Record: filepath.Join(base, "state", "cpu.files")}}
	v := NewVerifier(Options{ACL: newFakeACL()})
	if _, err := v.InstallFromArchive(t.Context(), in); err == nil {
		t.Fatal("an unpinned file in another build's folder was accepted")
	}
	in.ExcludedFolders = []string{"windows-x64-vulkan"}
	if _, err := v.InstallFromArchive(t.Context(), in); err != nil {
		t.Fatal(err)
	}
	if got := names(t, root); got != "ggml.dll,llama-server.exe" {
		t.Fatalf("installed %s", got)
	}
}
