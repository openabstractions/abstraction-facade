package applications

import (
	"strings"
	"unicode"

	wire "github.com/openabstractions/abstraction-facade/go/abstraction/facade"
	identity "github.com/openabstractions/abstraction-identity"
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

// IntegrationTitle reports whether title is the title of OpenAbstractions'
// integration for the app titled app: "OpenAbstractions for <app>", compared
// folded. app is the catalogue title of the integration whose name the
// registry holds (integrations.AdmittedTitle); an empty app matches nothing.
func IntegrationTitle(title, app string) bool {
	return strings.TrimSpace(app) != "" && SameFoldedName(title, "OpenAbstractions for "+app)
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
// reads as l. The accented letters of Latin-1 and Latin Extended-A fold to
// their base letter. Compatibility forms come from nfkcLatin first.
var titleConfusables = map[rune]rune{
	'ԁ': 'd', 'ᴅ': 'd', 'х': 'x', 'χ': 'x', 'υ': 'u', 'ս': 'u', 'ᴜ': 'u',
	'l': 'i', '1': 'i', 'ӏ': 'i', 'ʟ': 'i', 'ǀ': 'i',
	'а': 'a', 'в': 'b', 'е': 'e', 'н': 'n', 'о': 'o', 'р': 'p', 'с': 'c', 'т': 't', 'і': 'i', 'ѕ': 's', 'ј': 'j',
	'α': 'a', 'β': 'b', 'ε': 'e', 'η': 'n', 'ι': 'i', 'ο': 'o', 'ρ': 'p', 'τ': 't', 'ν': 'v',
	'ᴀ': 'a', 'ʙ': 'b', 'ᴄ': 'c', 'ᴇ': 'e', 'ɪ': 'i', 'ɴ': 'n', 'ᴏ': 'o', 'ᴘ': 'p', 'ʀ': 'r', 'ꜱ': 's', 'ᴛ': 't',
	'м': 'm', 'ԝ': 'w', 'ո': 'n', 'ɑ': 'a', 'ѵ': 'v', 'ԛ': 'q',
	'0': 'o',
	'à': 'a', 'á': 'a', 'â': 'a', 'ã': 'a', 'ä': 'a', 'å': 'a', 'ā': 'a', 'ă': 'a', 'ą': 'a',
	'ç': 'c', 'ć': 'c', 'ĉ': 'c', 'ċ': 'c', 'č': 'c',
	'ď': 'd', 'đ': 'd', 'ð': 'd',
	'è': 'e', 'é': 'e', 'ê': 'e', 'ë': 'e', 'ē': 'e', 'ĕ': 'e', 'ė': 'e', 'ę': 'e', 'ě': 'e',
	'ĝ': 'g', 'ğ': 'g', 'ġ': 'g', 'ģ': 'g',
	'ĥ': 'h', 'ħ': 'h',
	'ì': 'i', 'í': 'i', 'î': 'i', 'ï': 'i', 'ĩ': 'i', 'ī': 'i', 'ĭ': 'i', 'į': 'i', 'ĺ': 'i', 'ļ': 'i', 'ľ': 'i', 'ł': 'i', 'ı': 'i', 'ŀ': 'i',
	'ĵ': 'j',
	'ķ': 'k',
	'ñ': 'n', 'ń': 'n', 'ņ': 'n', 'ň': 'n',
	'ò': 'o', 'ó': 'o', 'ô': 'o', 'õ': 'o', 'ö': 'o', 'ō': 'o', 'ŏ': 'o', 'ő': 'o', 'ø': 'o',
	'ŕ': 'r', 'ŗ': 'r', 'ř': 'r',
	'ś': 's', 'ŝ': 's', 'ş': 's', 'š': 's',
	'ţ': 't', 'ť': 't', 'ŧ': 't',
	'ù': 'u', 'ú': 'u', 'û': 'u', 'ü': 'u', 'ũ': 'u', 'ū': 'u', 'ŭ': 'u', 'ů': 'u', 'ű': 'u', 'ų': 'u',
	'ŵ': 'w',
	'ý': 'y', 'ÿ': 'y', 'ŷ': 'y',
	'ź': 'z', 'ż': 'z', 'ž': 'z',
}

// foldTitle is the form ReservedApplicationTitle, SameFoldedName and
// TitleReadsAs compare: every compatibility form of a Latin letter or digit
// as that letter (nfkcLatin), the confusable letters above, letters and
// digits only (spaces, punctuation, joiners and other format characters,
// blank letters and combining marks dropped), and case folded.
func foldTitle(title string) string {
	var b strings.Builder
	for _, r := range title {
		if blankLetter(r) {
			continue
		}
		if r = foldRune(r); unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// foldRune is one character as foldTitle compares it.
func foldRune(r rune) rune {
	if latin, ok := nfkcLatin[r]; ok {
		r = latin
	}
	r = unicode.ToLower(unicode.ToUpper(r))
	if mapped, ok := titleConfusables[r]; ok {
		r = mapped
	}
	return r
}

// titleWords are a title's words as foldTitle folds them. Spaces and
// punctuation end a word; format characters, blank letters and combining
// marks do not. A
// run of one-letter words reads as one word ("W i n d o w s"). In each word
// "vv" reads as w and "rn" as m. With byCase, a lowercase letter followed by
// an uppercase one also ends a word ("WindowsSecurity").
func titleWords(title string, byCase bool) []string {
	var words []string
	var word strings.Builder
	end := func() {
		if word.Len() > 0 {
			words = append(words, word.String())
			word.Reset()
		}
	}
	var before rune
	for _, r := range title {
		if byCase && unicode.IsLower(before) && unicode.IsUpper(r) {
			end()
		}
		if blankLetter(r) {
			continue
		}
		before = r
		switch r = foldRune(r); {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			word.WriteRune(r)
		case unicode.Is(unicode.Cf, r) || unicode.IsMark(r):
		default:
			end()
		}
	}
	end()
	var joined []string
	for i := 0; i < len(words); i++ {
		w := words[i]
		if len([]rune(w)) == 1 {
			for i+1 < len(words) && len([]rune(words[i+1])) == 1 {
				i++
				w += words[i]
			}
		}
		joined = append(joined, readWord(w))
	}
	return joined
}

// readWord folds the letter pairs that read as one letter.
func readWord(w string) string {
	return strings.ReplaceAll(strings.ReplaceAll(w, "vv", "w"), "rn", "m")
}

// holdsMark reports a title whose first folded word, or for a mark that may
// stand anywhere any whole folded word, is the folded mark. The words are
// read once as written and once also ended at each change from a lowercase
// to an uppercase letter, so a mark with such a change of its own ("macOS")
// and one run into the next word ("WindowsSecurity") both count.
func holdsMark(title string, mark identity.TitleMark) bool {
	return holdsMarkIn(titleWords(title, false), mark) || holdsMarkIn(titleWords(title, true), mark)
}

func holdsMarkIn(words []string, mark identity.TitleMark) bool {
	want := readWord(foldTitle(mark.Word))
	for i, w := range words {
		if i > 0 && mark.First {
			break
		}
		if want != "" && w == want {
			return true
		}
	}
	return false
}

// TitleFacts are what DisplayTitle needs besides the descriptor. Publisher
// is the verified signer of the app's program (identity.VerifiedPublisher),
// empty when unsigned. Integration is the catalogue title of the
// OpenAbstractions integration the app's registered name belongs to
// (integrations.AdmittedTitle), empty for every other app. Shared is true
// when another app of the account has a title that folds to the same name
// (SameFoldedName); SameFile is true when such an app's program also has
// the same file name. TakenTitles are the shown titles of the account's
// other apps and of OpenAbstractions' integrations.
type TitleFacts struct {
	Publisher   string
	Integration string
	Shared      bool
	SameFile    bool
	TakenTitles []string
}

// DisplayTitle is the one name a person reads for a registered app, in the
// Panel and in every popup: its registered title as CleanTitleText holds it,
// else its registered name. An integration's own title (IntegrationTitle of
// facts.Integration) shows as it is. Any other title that reads as
// OpenAbstractions (ReservedApplicationTitle), or that holds a platform mark
// (identity.TitleMarks) on a program its owner did not sign, shows as the
// program's file name and "(registered app)", else as its registered name,
// else as its folder's name, the first of them that passes the same checks
// and folds to none of facts.TakenTitles unless it folds to the app's own
// integration title. A title another app shares shows with the program's file name in
// parentheses, or with its folder's name when the file names match too; a
// file or folder name that fails the checks, or is empty, is left out.
func DisplayTitle(d wire.ApplicationDescriptor, facts TitleFacts) string {
	title := CleanTitleText(d.Title)
	if title == "" {
		title = d.Name
	}
	if IntegrationTitle(title, facts.Integration) {
		return title
	}
	if ReservedApplicationTitle(title) || markedTitle(title, facts.Publisher) {
		for _, name := range []string{programStem(d.Program), d.Name, programFolder(d.Program)} {
			if usable := usableName(name, facts.Publisher); usable != "" && !facts.taken(usable) {
				return usable + " (registered app)"
			}
		}
		return unknownAppTitle
	}
	if facts.Shared && facts.SameFile {
		if folder := usableName(programFolder(d.Program), facts.Publisher); folder != "" {
			return title + " (" + folder + ")"
		}
	}
	if facts.Shared {
		if stem := usableName(programStem(d.Program), facts.Publisher); stem != "" {
			return title + " (" + stem + ")"
		}
	}
	return title
}

// unknownAppTitle names a registered app whose title, file name, registered
// name and folder name all fail the title checks, in the Panel's words for a
// program without a name.
const unknownAppTitle = "Unknown app"

// maxTitleBytes is the longest title a registration holds
// (facade.thrift ApplicationDescriptor.title).
const maxTitleBytes = 256

// usableName is a file or folder name as CleanTitleText holds it, or empty
// when it is longer than a title may be, reads as OpenAbstractions or holds
// a platform mark whose owner is not publisher.
func usableName(name, publisher string) string {
	name = CleanTitleText(name)
	if len(name) > maxTitleBytes || ReservedApplicationTitle(name) || markedTitle(name, publisher) {
		return ""
	}
	return name
}

// taken reports a name that folds to one of the TakenTitles and to no
// integration title of the app's own.
func (f TitleFacts) taken(name string) bool {
	if SameFoldedName(name, f.Integration) {
		return false
	}
	for _, title := range f.TakenTitles {
		if SameFoldedName(name, title) {
			return true
		}
	}
	return false
}

// markedTitle reports a title holding a platform mark whose owner is not
// publisher.
func markedTitle(title, publisher string) bool {
	return markedAmong(title, publisher, identity.TitleMarks())
}

// markedAmong reports a title holding one of marks (holdsMark) whose owner
// is not publisher.
func markedAmong(title, publisher string, marks []identity.TitleMark) bool {
	for _, mark := range marks {
		if holdsMark(title, mark) && publisher != mark.Owner {
			return true
		}
	}
	return false
}

// TitleHoldsMark reports a title holding one of this platform's marks,
// whatever signed the program.
func TitleHoldsMark(title string) bool {
	for _, mark := range identity.TitleMarks() {
		if holdsMark(title, mark) {
			return true
		}
	}
	return false
}

// TitleFactsOf computes d's TitleFacts among the account's registered apps,
// all. An entry with d's name or program is d itself. An earlier version,
// the same file in a sibling folder signed by the same maker, adds no
// TakenTitles and counts for Shared and SameFile like any other app. It
// verifies d's program when its title holds a platform mark or a sibling
// version stands beside it; publisher reads a program's verified signer, and
// nil uses identity.VerifiedPublisher. The checks read the shown text: the
// title, or the name for an empty title.
func TitleFactsOf(d wire.ApplicationDescriptor, all []wire.ApplicationDescriptor, publisher func(program string) string) TitleFacts {
	var facts TitleFacts
	if publisher == nil {
		publisher = identity.VerifiedPublisher
	}
	shown := shownTitleText(d)
	for _, other := range all {
		// Another entry of the same program is the same app.
		if other.Name == d.Name || d.Program != "" && identity.SameSubjectProgram(other.Program, d.Program) {
			continue
		}
		if title := shownTitleText(other); title != "" && !sameMakersVersions(d.Program, other.Program, publisher) {
			facts.TakenTitles = append(facts.TakenTitles, title)
		}
		if shown != "" && SameFoldedName(shownTitleText(other), shown) {
			facts.Shared = true
			if stem := programStem(d.Program); stem != "" && strings.EqualFold(stem, programStem(other.Program)) {
				facts.SameFile = true
			}
		}
	}
	if d.Program != "" && TitleHoldsMark(shown) {
		facts.Publisher = publisher(d.Program)
	}
	return facts
}

// sameMakersVersions reports two sibling versions (siblingVersions) whose
// programs carry the same verified maker.
func sameMakersVersions(a, b string, publisher func(program string) string) bool {
	if !siblingVersions(a, b) {
		return false
	}
	maker := publisher(a)
	return maker != "" && maker == publisher(b)
}

// siblingVersions reports two programs with the same file name in two
// folders of one parent folder, as an app that takes a new folder for each
// version places them.
func siblingVersions(a, b string) bool {
	ia, ib := strings.LastIndexAny(a, `/\`), strings.LastIndexAny(b, `/\`)
	if ia < 0 || ib < 0 || !identity.SamePathName(a[ia+1:], b[ib+1:]) {
		return false
	}
	fa, fb := a[:ia], b[:ib]
	ja, jb := strings.LastIndexAny(fa, `/\`), strings.LastIndexAny(fb, `/\`)
	return ja >= 0 && jb >= 0 && !identity.SamePathName(fa, fb) && identity.SamePathName(fa[:ja], fb[:jb])
}

// shownTitleText is the text an app shows before the title checks: its
// title, or its name when the title is empty.
func shownTitleText(d wire.ApplicationDescriptor) string {
	if title := CleanTitleText(d.Title); title != "" {
		return title
	}
	return strings.TrimSpace(d.Name)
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

// programFolder is the name of the folder that holds a program, split on
// either path separator.
func programFolder(program string) string {
	i := strings.LastIndexAny(program, `/\`)
	if i < 0 {
		return ""
	}
	folder := program[:i]
	if j := strings.LastIndexAny(folder, `/\`); j >= 0 {
		folder = folder[j+1:]
	}
	return folder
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

// blankLetter reports a character that shows as nothing or as blank space:
// the Hangul fillers, the braille blank and every other default-ignorable
// code point Unicode lists outside the format characters.
func blankLetter(r rune) bool {
	switch r {
	case 0x115F, 0x1160, 0x3164, 0xFFA0, 0x2800:
		return true
	}
	return unicode.Is(unicode.Other_Default_Ignorable_Code_Point, r)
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
