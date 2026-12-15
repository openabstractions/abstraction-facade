package applications

import (
	"path/filepath"
	"testing"

	wire "github.com/openabstractions/abstraction-facade/go/abstraction/facade"
)

// A title is compared as a person sees it: characters that show as nothing
// are left out before the reserved and mark checks.
func TestTitleIsComparedAsAPersonSeesIt(t *testing.T) {
	for _, blank := range []rune{0x115F, 0x1160, 0x3164, 0xFFA0, 0x034F, 0x2065} {
		title := "Open" + string(blank) + "Abstractions"
		if !ReservedApplicationTitle(title) {
			t.Errorf("%q with U+%04X reads apart from OpenAbstractions", title, blank)
		}
	}
	d := wire.ApplicationDescriptor{Name: "notes", Title: "Notes\u3164", Program: filepath.Join(t.TempDir(), "notes.exe")}
	if got := DisplayTitle(d, TitleFacts{}); got != "Notes" {
		t.Fatalf("a title with a blank letter shows %q", got)
	}
	title, _ := markedTitleOrSkip(t)
	marked := wire.ApplicationDescriptor{Name: "s", Title: "x", Program: filepath.Join(t.TempDir(), title[:len(title)-len(" Security")]+"\u3164 Security.exe")}
	marked.Title = title
	if got := DisplayTitle(marked, TitleFacts{}); got != "s (registered app)" {
		t.Fatalf("a marked title on a marked file name shows %q", got)
	}
}

// A program's file name stands in for a title only when it passes the same
// checks a title passes; the registered name stands in next.
func TestFileNameStandsInOnlyWhenItPassesTheTitleChecks(t *testing.T) {
	dir := t.TempDir()
	d := wire.ApplicationDescriptor{Name: "a", Title: "OpenAbstractions", Program: filepath.Join(dir, "OpenAbstractions Helper.exe")}
	if got := DisplayTitle(d, TitleFacts{}); got != "a (registered app)" {
		t.Fatalf("a reserved file name shows %q", got)
	}
	d.Program = filepath.Join(dir, "helper.exe")
	if got := DisplayTitle(d, TitleFacts{}); got != "helper (registered app)" {
		t.Fatalf("an ordinary file name shows %q", got)
	}
	shared := wire.ApplicationDescriptor{Name: "b", Title: "Notes", Program: filepath.Join(dir, "0penAbstractions.exe")}
	if got := DisplayTitle(shared, TitleFacts{Shared: true}); got != "Notes" {
		t.Fatalf("a shared title with a reserved file name shows %q", got)
	}
}

func TestNameShownForAnEmptyTitlePassesTheTitleChecks(t *testing.T) {
	d := wire.ApplicationDescriptor{Name: "openabstractions", Program: filepath.Join(t.TempDir(), "helper.exe")}
	if got := DisplayTitle(d, TitleFactsOf(d, []wire.ApplicationDescriptor{d}, nil)); got != "helper (registered app)" {
		t.Fatalf("an app with no title, named as OpenAbstractions, reads %q", got)
	}
}

func TestNameShownForAnEmptyTitleMeetsTheSharedNameCheck(t *testing.T) {
	dir := t.TempDir()
	d := wire.ApplicationDescriptor{Name: "notes", Program: filepath.Join(dir, "a", "notes.exe")}
	other := wire.ApplicationDescriptor{Name: "other", Title: "Notes", Program: filepath.Join(dir, "b", "notes.exe")}
	facts := TitleFactsOf(d, []wire.ApplicationDescriptor{d, other}, nil)
	if !facts.Shared || !facts.SameFile {
		t.Fatalf("an empty title shown as a name another app shows was not checked: %+v", facts)
	}
}
