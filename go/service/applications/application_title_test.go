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
