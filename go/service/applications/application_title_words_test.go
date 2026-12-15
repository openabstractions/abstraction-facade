package applications

import (
	"path/filepath"
	"testing"

	wire "github.com/openabstractions/abstraction-facade/go/abstraction/facade"
	identity "github.com/openabstractions/abstraction-identity"
)

// A vendor's mark counts as a whole folded word: "Windows" as the first word,
// "Microsoft" as any word, and "macOS" and "Apple" as the first word.
func TestVendorMarkIsAWholeWord(t *testing.T) {
	windows := []identity.TitleMark{{Word: "Windows", Owner: "v", First: true}, {Word: "Microsoft", Owner: "v"}}
	apple := []identity.TitleMark{{Word: "Apple", Owner: "v", First: true}, {Word: "macOS", Owner: "v", First: true}}
	for _, c := range []struct {
		title  string
		marks  []identity.TitleMark
		marked bool
	}{
		{"Windows Security", windows, true},
		{"Wíndows Security", windows, true},
		{"Windöws Security", windows, true},
		{"VVindows Security", windows, true},
		{"Ԝindows Security", windows, true},
		{"Wiոdows Security", windows, true},
		{"Wind0ws Security", windows, true},
		{"Ｗｉｎｄｏｗｓ Security", windows, true},
		{"W i n d o w s Security", windows, true},
		{"Win\u200Bdows Security", windows, true},
		{"Windows of Opportunity", windows, true},
		{"Мicrosoft Defender", windows, true},
		{"rnicrosoft defender", windows, true},
		{"Defender by Microsoft", windows, true},
		{"WindowsSecurity", windows, true},
		{"MicrosoftDefender", windows, true},
		{"GitForWindows", windows, false},
		{"Git for Windows", windows, false},
		{"Window Sizer", windows, false},
		{"Chat Check", windows, false},
		{"Apple Notes", apple, true},
		{"macOS Helper", apple, true},
		{"Pineapple Notes", apple, false},
		{"Notes for macOS", apple, false},
	} {
		if got := markedAmong(c.title, "", c.marks); got != c.marked {
			t.Errorf("%q marked %v, want %v", c.title, got, c.marked)
		}
	}
}

// Two apps that share a title and a file name read by their folders' names.
func TestSharedTitleAndFileNameNameTheFolders(t *testing.T) {
	dir := t.TempDir()
	a := wire.ApplicationDescriptor{Name: "notes", Title: "Notes", Program: filepath.Join(dir, "Acme", "notes.exe")}
	b := wire.ApplicationDescriptor{Name: "other-notes", Title: "Notes", Program: filepath.Join(dir, "Other", "notes.exe")}
	all := []wire.ApplicationDescriptor{a, b}
	if got := DisplayTitle(a, TitleFactsOf(a, all, nil)); got != "Notes (Acme)" {
		t.Fatalf("the first app reads %q", got)
	}
	if got := DisplayTitle(b, TitleFactsOf(b, all, nil)); got != "Notes (Other)" {
		t.Fatalf("the second app reads %q", got)
	}
}
