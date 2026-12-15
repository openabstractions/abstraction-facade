package applications

import (
	"path/filepath"
	"strings"
	"testing"

	wire "github.com/openabstractions/abstraction-facade/go/abstraction/facade"
)

// shownFallback is DisplayTitle of d among all, with signer naming each
// program's verified publisher.
func shownFallback(d wire.ApplicationDescriptor, all []wire.ApplicationDescriptor, signer map[string]string) string {
	return DisplayTitle(d, TitleFactsOf(d, append(all, d), func(program string) string { return signer[program] }))
}

// A name that stands in for a title is left out when it reads as another
// registered app's title.
func TestFallbackFileNameReadingAsAnotherAppIsLeftOut(t *testing.T) {
	dir := t.TempDir()
	d := wire.ApplicationDescriptor{Name: "helper", Title: "OpenAbstractions", Program: filepath.Join(dir, "a", "Chat Check.exe")}
	other := wire.ApplicationDescriptor{Name: "chatcheck", Title: "Chat Check", Program: filepath.Join(dir, "b", "chat.exe")}
	if got := shownFallback(d, []wire.ApplicationDescriptor{other}, nil); got != "helper (registered app)" {
		t.Fatalf("a file name that reads as another app shows %q", got)
	}
}

func TestFallbackRegisteredNameReadingAsAnotherAppIsLeftOut(t *testing.T) {
	dir := t.TempDir()
	d := wire.ApplicationDescriptor{Name: "notes", Title: "OpenAbstractions", Program: filepath.Join(dir, "Writer", "OpenAbstractions.exe")}
	other := wire.ApplicationDescriptor{Name: "acme-notes", Title: "Notes", Program: filepath.Join(dir, "Acme", "acme.exe")}
	if got := shownFallback(d, []wire.ApplicationDescriptor{other}, nil); got != "Writer (registered app)" {
		t.Fatalf("a registered name that reads as another app shows %q", got)
	}
}

func TestFallbackFolderNameReadingAsAnotherAppIsLeftOut(t *testing.T) {
	dir := t.TempDir()
	d := wire.ApplicationDescriptor{Name: "openabstractions-x", Title: "OpenAbstractions", Program: filepath.Join(dir, "Notes", "OpenAbstractions.exe")}
	other := wire.ApplicationDescriptor{Name: "acme-notes", Title: "Notes", Program: filepath.Join(dir, "Acme", "acme.exe")}
	if got := shownFallback(d, []wire.ApplicationDescriptor{other}, nil); got != unknownAppTitle {
		t.Fatalf("a folder name that reads as another app shows %q", got)
	}
}

// A folder name longer than a registered title may be is left out.
func TestFallbackFolderNameLongerThanATitleIsLeftOut(t *testing.T) {
	folder := strings.Repeat("é", 130)
	d := wire.ApplicationDescriptor{Name: "openabstractions-x", Title: "OpenAbstractions", Program: `C:\Apps\` + folder + `\OpenAbstractions.exe`}
	if got := shownFallback(d, nil, nil); got != unknownAppTitle {
		t.Fatalf("a %d-byte folder name shows %q", len(folder), got)
	}
}

// An app never collides with itself, with another entry of its program, or
// with its earlier version's registration in the sibling folder its maker
// signed.
func TestFallbackNameKeepsTheAppsOwnName(t *testing.T) {
	root := t.TempDir()
	d := wire.ApplicationDescriptor{Name: "notes-2", Title: "OpenAbstractions", Program: filepath.Join(root, "2.0", "notes.exe")}
	same := wire.ApplicationDescriptor{Name: "notes-copy", Title: "notes", Program: d.Program}
	if got := shownFallback(d, []wire.ApplicationDescriptor{same}, nil); got != "notes (registered app)" {
		t.Fatalf("an entry of the same program took the name: %q", got)
	}
	earlier := wire.ApplicationDescriptor{Name: "notes", Program: filepath.Join(root, "1.0", "notes.exe")}
	signed := map[string]string{d.Program: "Acme", earlier.Program: "Acme"}
	if got := shownFallback(d, []wire.ApplicationDescriptor{earlier}, signed); got != "notes (registered app)" {
		t.Fatalf("the earlier version took the name: %q", got)
	}
	titled := wire.ApplicationDescriptor{Name: "acme-2", Title: "Acme", Program: d.Program}
	titledEarlier := wire.ApplicationDescriptor{Name: "acme", Title: "Acme", Program: earlier.Program}
	if got := shownFallback(titled, []wire.ApplicationDescriptor{titledEarlier}, signed); got != "Acme (2.0)" {
		t.Fatalf("two versions with one title lost their folders: %q", got)
	}
	signed[earlier.Program] = "Other maker"
	if got := shownFallback(d, []wire.ApplicationDescriptor{earlier}, signed); got != "notes-2 (registered app)" {
		t.Fatalf("another maker's program in the sibling folder shows %q", got)
	}
}
