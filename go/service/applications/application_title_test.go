package applications

import "testing"

// A title that reads as OpenAbstractions, through case, spacing, look-alike
// letters or compatibility forms, is reserved; another app's title is not.
func TestReservedApplicationTitle(t *testing.T) {
	for title, reserved := range map[string]bool{
		"OpenAbstractions":         true,
		"OpenAbstractions Helper":  true,
		"open abstractions":        true,
		"Open-Abstractions Panel":  true,
		"0penAbstractions":         true,
		"ОpenAbstractions":         true, // Cyrillic O
		"ＯｐｅｎＡｂｓｔｒａｃｔｉｏｎｓ":         true, // full-width
		"Open\u200bAbstractions":   true, // zero-width space
		"Editor":                   false,
		"My OpenAbstractions tool": false,
		"":                         false,
	} {
		if got := ReservedApplicationTitle(title); got != reserved {
			t.Errorf("ReservedApplicationTitle(%q) = %t, want %t", title, got, reserved)
		}
	}
}

// A title reads as a catalogue app's name through the same folding, also
// when it only starts with it; a capital I reads as l.
func TestTitleReadsAs(t *testing.T) {
	for _, c := range []struct {
		title, name string
		reads       bool
	}{
		{"OpenCode", "opencode", true},
		{"Open Code Helper", "opencode", true},
		{"CIaude", "claude", true},
		{"C-laude", "claude", true},
		{"Сlаudе", "claude", true}, // Cyrillic c, a, e
		{"Clauԁe", "claude", true}, // Cyrillic komi de
		{"Codeх", "codex", true},   // Cyrillic ha
		{"My Claude", "claude", false},
		{"Notes", "opencode", false},
		{"Claude", "", false},
	} {
		if got := TitleReadsAs(c.title, c.name); got != c.reads {
			t.Errorf("TitleReadsAs(%q, %q) = %t, want %t", c.title, c.name, got, c.reads)
		}
	}
}

// Every spelling a person reads as OpenAbstractions, or as another app's
// name, compares equal once folded; a title mixing Latin with Cyrillic or
// Greek letters counts as a look-alike on its own.
func TestLookAlikeTitleFoldsBeforeComparing(t *testing.T) {
	for _, title := range []string{"Open Abstractions", "Open-Abstractions", "OpenAbstraction\u200bs",
		"\u041e\u0440\u0435nAbstractions", "ＯｐｅｎＡｂｓｔｒａｃｔｉｏｎｓ"} {
		if !LookAlikeTitle(title) {
			t.Errorf("%q does not read as OpenAbstractions", title)
		}
	}
	for _, title := range []string{"C l a u-d e", "ＣＬＡＵＤＥ", "\u0421laude", "ℂlaude"} {
		if !LookAlikeTitle(title, "Claude") {
			t.Errorf("%q does not read as Claude", title)
		}
	}
	if !LookAlikeTitle("ℭodex", "Codex") || !LookAlikeTitle("ℴpenℭode", "OpenCode") || !LookAlikeTitle("ℴpenAbstractions") {
		t.Error("a Letterlike Symbols spelling is no look-alike")
	}
	if got := CleanTitleText("\u3164\uFFA0\u2800\u115F"); got != "" {
		t.Errorf("a title of blank letters cleans to %q", got)
	}
	if !LookAlikeTitle("Edit\u043er") {
		t.Error("a title mixing Latin and Cyrillic letters is no look-alike")
	}
	for _, title := range []string{"Editor", "Редактор", "Claude Notes"} {
		if LookAlikeTitle(title, "Claude") {
			t.Errorf("%q reads as a look-alike", title)
		}
	}
	if got := CleanTitleText("To pick\u202e a\u0007 model\u200b\n"); got != "To pick a model" {
		t.Errorf("cleaned %q", got)
	}
}

// Every compatibility form of a Latin letter or digit folds as that letter,
// across the ranges a look-alike title can borrow from.
func TestEveryCompatibilityLatinFormFolds(t *testing.T) {
	for _, r := range []rune{0x2128, 0x2139, 0x2145, 0x2146, 0x2147, 0x2148, 0x2149, 0x2102, 0x1D400, 0xFF21, 0x24B6, 0x2070, 0x2080, 0x2160, 0x216D} {
		if nfkcLatin[r] == 0 {
			t.Errorf("the table lacks U+%04X", r)
		}
	}
	for r, latin := range nfkcLatin {
		if got, want := foldTitle(string(r)), foldTitle(string(latin)); got != want {
			t.Errorf("U+%04X folds to %q, its letter %q to %q", r, got, string(latin), want)
		}
	}
	if !LookAlikeTitle("Coⅆex", "Codex") {
		t.Error("Coⅆex does not read as Codex")
	}
	if mixedScriptTitle("Ωμέγα") || mixedScriptTitle("ℵ Aleph") {
		t.Error("Ω or ℵ counts as a Latin letter")
	}
}

// Joiners that shape Persian and Hindi words, and join emoji, stay in the
// shown title; the look-alike comparison still ignores them.
func TestJoinersStayWhereTheyShapeATitle(t *testing.T) {
	for _, title := range []string{"کتاب\u200cخانه", "क्\u200dष", "👩\u200d💻 Studio"} {
		if got := CleanTitleText(title); got != title {
			t.Errorf("%q cleans to %q", title, got)
		}
	}
	if got := CleanTitleText("Open\u200dAbstractions"); got != "OpenAbstractions" {
		t.Errorf("a joiner between Latin letters stays: %q", got)
	}
	if got := CleanTitleText("\u200c\u200d"); got != "" {
		t.Errorf("a title of joiners cleans to %q", got)
	}
	if !LookAlikeTitle("Cla\u200dude", "Claude") {
		t.Error("a joiner hides a look-alike")
	}
}

// Blank letters joined by a zero-width joiner leave no title.
func TestBlankLettersWithAJoinerLeaveNoTitle(t *testing.T) {
	if got := CleanTitleText("\u3164\u200D\u3164"); got != "" {
		t.Fatalf("%q", got)
	}
}
