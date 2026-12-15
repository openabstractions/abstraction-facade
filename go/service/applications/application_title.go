package applications

import (
	"strings"
	"unicode"

	wire "github.com/openabstractions/abstraction-facade/go/abstraction/facade"
)

// ReservedApplicationTitle reports a title an application may not register
// under: one that, folded, starts with "openabstractions", so a registered app
// never reads as OpenAbstractions or as a part of it ("OpenAbstractions
// Helper"). The applications service refuses such a title at Register,
// whether an operator or the app itself registers it; an entry stored before
// this check still loads, and a reader shows it under another name.
func ReservedApplicationTitle(title string) bool {
	return TitleReadsAs(title, "openabstractions")
}

// SameFoldedName reports whether a and b fold to the same letters and digits.
func SameFoldedName(a, b string) bool {
	folded := foldTitle(a)
	return folded != "" && folded == foldTitle(b)
}

// TitleReadsAs reports a title that, folded, starts with the folded name, so
// a person reads it as that name or a part of it ("Acme Helper" reads as
// "acme").
func TitleReadsAs(title, name string) bool {
	prefix := foldTitle(name)
	return prefix != "" && strings.HasPrefix(foldTitle(title), prefix)
}

// TitleContains reports a title that, folded, holds the folded name
// anywhere ("My 0pen Abstractions" holds "openabstractions").
func TitleContains(title, name string) bool {
	folded := foldTitle(name)
	return folded != "" && strings.Contains(foldTitle(title), folded)
}

// titleConfusables are characters of other scripts that read as the Latin
// letters of "openabstractions" and of the catalogue apps' names, and small
// capitals, which NFKC keeps apart; the digit zero read as o; and l, the
// digit one and their look-alikes, which fold with i because a capital I
// reads as l. Compatibility forms come from nfkcLatin first.
var titleConfusables = map[rune]rune{
	'ԁ': 'd', 'ᴅ': 'd', 'х': 'x', 'χ': 'x', 'υ': 'u', 'ս': 'u', 'ᴜ': 'u',
	'l': 'i', '1': 'i', 'ӏ': 'i', 'ʟ': 'i', 'ǀ': 'i',
	'а': 'a', 'в': 'b', 'е': 'e', 'н': 'n', 'о': 'o', 'р': 'p', 'с': 'c', 'т': 't', 'і': 'i', 'ѕ': 's', 'ј': 'j',
	'α': 'a', 'β': 'b', 'ε': 'e', 'η': 'n', 'ι': 'i', 'ο': 'o', 'ρ': 'p', 'τ': 't', 'ν': 'v',
	'ᴀ': 'a', 'ʙ': 'b', 'ᴄ': 'c', 'ᴇ': 'e', 'ɪ': 'i', 'ɴ': 'n', 'ᴏ': 'o', 'ᴘ': 'p', 'ʀ': 'r', 'ꜱ': 's', 'ᴛ': 't',
	'0': 'o',
}

// foldTitle is the form ReservedApplicationTitle, SameFoldedName and
// TitleReadsAs compare: every compatibility form of a Latin letter or digit
// as that letter (nfkcLatin), the confusable letters above, letters and
// digits only (spaces, punctuation, joiners and other format characters and
// combining marks dropped), and case folded.
func foldTitle(title string) string {
	var b strings.Builder
	for _, r := range title {
		if latin, ok := nfkcLatin[r]; ok {
			r = latin
		}
		r = unicode.ToLower(unicode.ToUpper(r))
		if mapped, ok := titleConfusables[r]; ok {
			r = mapped
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// DisplayTitle is the one name a person reads for a registered app, in the
// Panel and in every popup: its registered title, else its registered name.
// A title that reads as OpenAbstractions (ReservedApplicationTitle) shows as
// the program's file name and "(registered app)".
func DisplayTitle(d wire.ApplicationDescriptor) string {
	if ReservedApplicationTitle(d.Title) {
		return programStem(d.Program) + " (registered app)"
	}
	if strings.TrimSpace(d.Title) != "" {
		return d.Title
	}
	return d.Name
}

// programStem is a program's file name without its extension, split on
// either path separator, since a record names a Windows program on every
// platform.
func programStem(program string) string {
	if i := strings.LastIndexAny(program, `/\`); i >= 0 {
		program = program[i+1:]
	}
	if i := strings.LastIndex(program, "."); i > 0 {
		program = program[:i]
	}
	return program
}

// CleanTitleText is app-written text as a slot holds it: control and format
// characters and blank letters removed, a joiner kept only between two
// characters of a script that joins or of an emoji, and whitespace runs
// read as one space.
func CleanTitleText(text string) string {
	runes := []rune(text)
	var b strings.Builder
	for i, r := range runes {
		if (r == zwnj || r == zwj) && i > 0 && i+1 < len(runes) && joins(runes[i-1]) && joins(runes[i+1]) {
			b.WriteRune(r)
			continue
		}
		if unicode.IsControl(r) && !unicode.IsSpace(r) || unicode.Is(unicode.Cf, r) || blankLetter(r) {
			continue
		}
		b.WriteRune(r)
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

const (
	zwnj = '\u200C'
	zwj  = '\u200D'
)

// joins reports a character a joiner may stand beside in a title: a letter
// or mark of a script other than Latin, such as Persian or Devanagari, or
// an emoji and its modifiers.
func joins(r rune) bool {
	if blankLetter(r) {
		return false
	}
	if unicode.IsLetter(r) || unicode.IsMark(r) {
		return r > 0x024F && nfkcLatin[r] == 0
	}
	return unicode.Is(unicode.So, r) || unicode.Is(unicode.Sk, r) || r == '\uFE0F'
}

// blankLetter reports a letter that shows as blank space: the Hangul fillers
// and the braille blank.
func blankLetter(r rune) bool {
	switch r {
	case 0x115F, 0x1160, 0x3164, 0xFFA0, 0x2800:
		return true
	}
	return false
}

// mixedScriptTitle reports a title that mixes Latin letters with Cyrillic or
// Greek letters, after the compatibility forms fold to Latin.
func mixedScriptTitle(title string) bool {
	var latin, other bool
	for _, r := range title {
		switch {
		case unicode.Is(unicode.Latin, r):
			latin = true
		case nfkcLatin[r] != 0 && unicode.IsLetter(nfkcLatin[r]):
			latin = true
		case unicode.Is(unicode.Cyrillic, r), unicode.Is(unicode.Greek, r):
			other = true
		}
	}
	return latin && other
}

// LookAlikeTitle reports a title a person could take for OpenAbstractions or
// for one of names: one that mixes scripts, one that folded begins with
// "openabstractions", or one that folded equals a name.
func LookAlikeTitle(title string, names ...string) bool {
	title = CleanTitleText(title)
	if mixedScriptTitle(title) || ReservedApplicationTitle(title) {
		return true
	}
	for _, name := range names {
		if SameFoldedName(title, name) {
			return true
		}
	}
	return false
}
