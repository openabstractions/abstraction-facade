package applications

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	wire "github.com/openabstractions/abstraction-facade/go/abstraction/facade"
	identity "github.com/openabstractions/abstraction-identity"
)

// markedTitleOrSkip is a title holding this platform's first vendor mark.
func markedTitleOrSkip(t *testing.T) (string, identity.TitleMark) {
	t.Helper()
	marks := identity.TitleMarks()
	if len(marks) == 0 {
		t.Skip("no vendor owns a mark on this platform")
	}
	return marks[0].Word + " Security", marks[0]
}

func TestPlatformSignedKeepsItsTitle(t *testing.T) {
	title, mark := markedTitleOrSkip(t)
	d := wire.ApplicationDescriptor{Name: "security", Title: title, Program: filepath.Join(t.TempDir(), "security.exe")}
	vendor := func(string) string { return mark.Owner }
	if got := DisplayTitle(d, TitleFactsOf(d, []wire.ApplicationDescriptor{d}, vendor)); got != title {
		t.Fatalf("the vendor's own program reads %q", got)
	}
	if runtime.GOOS != "windows" {
		return
	}
	// A program of Windows itself carries Microsoft's signature.
	explorer := filepath.Join(os.Getenv("WINDIR"), "explorer.exe")
	if got := identity.VerifiedPublisher(explorer); got != mark.Owner {
		t.Fatalf("explorer.exe's signer reads %q, want %q", got, mark.Owner)
	}
	d.Program = explorer
	if got := DisplayTitle(d, TitleFactsOf(d, nil, nil)); got != title {
		t.Fatalf("explorer.exe titled %q reads %q", title, got)
	}
}

func TestSharedTitleNamesBothFiles(t *testing.T) {
	dir := t.TempDir()
	a := wire.ApplicationDescriptor{Name: "notes", Title: "Notes", Program: filepath.Join(dir, "notes.exe")}
	b := wire.ApplicationDescriptor{Name: "notes-helper", Title: "notes", Program: filepath.Join(dir, "notes-helper.exe")}
	all := []wire.ApplicationDescriptor{a, b}
	if got := DisplayTitle(a, TitleFactsOf(a, all, nil)); got != "Notes (notes)" {
		t.Fatalf("the first app reads %q", got)
	}
	if got := DisplayTitle(b, TitleFactsOf(b, all, nil)); got != "notes (notes-helper)" {
		t.Fatalf("the second app reads %q", got)
	}
}

func TestOrdinaryTitleUnchanged(t *testing.T) {
	d := wire.ApplicationDescriptor{Name: "chat", Title: "Chat Check", Program: filepath.Join(t.TempDir(), "chat.exe")}
	other := wire.ApplicationDescriptor{Name: "paint", Title: "Paint Studio", Program: filepath.Join(t.TempDir(), "paint.exe")}
	unsigned := func(string) string { t.Fatal("an ordinary title verified its program"); return "" }
	if got := DisplayTitle(d, TitleFactsOf(d, []wire.ApplicationDescriptor{d, other}, unsigned)); got != "Chat Check" {
		t.Fatalf("an ordinary title reads %q", got)
	}
}
