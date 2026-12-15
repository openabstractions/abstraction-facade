package redact

import "strings"

// A secret name is a run of name characters ([A-Za-z0-9_.-]) that ends where
// the run ends, because every separator after a name (a quote, a space, :,
// =, >) is outside that set. Within the run the name starts at p and is one
// of two forms, matched without case:
//
//   - nameWordForm: up to 64 name characters, a textSecretWords entry, up to 64
//     name characters;
//   - namePartForm: optionally up to 64 name characters and one of _ . -,
//     a textSecretParts entry, optionally one of _ . - and up to 64 name
//     characters ending on a word character.
//
// nameMatcher finds the leftmost such name followed by its rule's separator
// in one pass over the text, with work bounded per character.

// nameRule is what surrounds a secret name.
type nameRule int

const (
	// ruleField: a word boundary, the name, an optional quote (also
	// escaped), spaces, => or one of : = >, spaces.
	ruleField nameRule = iota
	// ruleFlag: the text start or a space, one or two dashes, the name, then
	// spaces, = and spaces, or spaces alone.
	ruleFlag
	// rulePhrase: a word boundary, the name, spaces, is, was or are, an
	// optional colon after spaces, spaces.
	rulePhrase
)

var (
	textSecretWords = []string{"token", "key", "secret", "password", "passwd", "passphrase", "credential", "signature", "cookie", "authorization"}
	textSecretParts = []string{"auth", "pass", "pwd", "pw", "sig"}
	phraseVerbs     = []string{"is", "was", "are"}
)

// nameBound is how many name characters may stand before or after the
// secret word.
const nameBound = 64

func nameChar(c byte) bool { return wordChar(c) || c == '.' || c == '-' }

func wordChar(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_'
}

// spaceChar is Go regexp's \s.
func spaceChar(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\f' || c == '\r' }

func partSeparator(c byte) bool { return c == '_' || c == '.' || c == '-' }

// boundary reports a word boundary at i.
func boundary(text string, i int) bool {
	before := i > 0 && wordChar(text[i-1])
	after := i < len(text) && wordChar(text[i])
	return before != after
}

func skipSpaces(text string, i int) int {
	for i < len(text) && spaceChar(text[i]) {
		i++
	}
	return i
}

// hasFold reports whether text holds word at i, without case.
func hasFold(text string, i int, word string) bool {
	return i+len(word) <= len(text) && strings.EqualFold(text[i:i+len(word)], word)
}

// separatorEnd is where rule's separator after a name ending at e ends, or
// -1 when none follows.
func separatorEnd(text string, e int, rule nameRule) int {
	n := len(text)
	switch rule {
	case ruleField:
		k := e
		if k+1 < n && text[k] == '\\' && (text[k+1] == '"' || text[k+1] == '\'') {
			k += 2
		} else if k < n && (text[k] == '"' || text[k] == '\'') {
			k++
		}
		k = skipSpaces(text, k)
		switch {
		case strings.HasPrefix(text[k:], "=>"):
			k += 2
		case k < n && (text[k] == ':' || text[k] == '=' || text[k] == '>'):
			k++
		default:
			return -1
		}
		return skipSpaces(text, k)
	case ruleFlag:
		j := skipSpaces(text, e)
		if j < n && text[j] == '=' {
			return skipSpaces(text, j+1)
		}
		if j > e {
			return j
		}
		return -1
	}
	j := skipSpaces(text, e)
	if j == e {
		return -1
	}
	w := -1
	for _, verb := range phraseVerbs {
		if hasFold(text, j, verb) {
			w = j + len(verb)
			break
		}
	}
	if w < 0 {
		return -1
	}
	if c := skipSpaces(text, w); c < n && text[c] == ':' {
		if t := skipSpaces(text, c+1); t > c+1 {
			return t
		}
	}
	if t := skipSpaces(text, w); t > w {
		return t
	}
	return -1
}

// startWindow is how far before a run's end a name can start.
const startWindow = 2*nameBound + 16

// nameStarts marks, for the run [r0, e), every p at which a name ending at
// e starts: valid[p-base] for p in [base, e).
func nameStarts(text, low string, r0, e int, valid *[startWindow]bool) (base int) {
	base = max(r0, e-startWindow)
	clear(valid[:e-base])
	mark := func(from, to int) {
		for p := max(from, base); p <= to && p < e; p++ {
			valid[p-base] = true
		}
	}
	for i := max(r0, e-nameBound-16); i < e; i++ {
		switch low[i] {
		case 't', 'k', 's', 'p', 'c', 'a':
		default:
			continue
		}
		for _, word := range textSecretWords {
			if strings.HasPrefix(low[i:], word) && e-(i+len(word)) <= nameBound {
				mark(i-nameBound, i)
			}
		}
		for _, part := range textSecretParts {
			if !strings.HasPrefix(low[i:], part) {
				continue
			}
			j := i + len(part)
			if j != e && !(partSeparator(text[j]) && e-j-1 <= nameBound && wordChar(text[e-1])) {
				continue
			}
			mark(i, i)
			if i > r0 && partSeparator(text[i-1]) {
				mark(i-nameBound-1, i-1)
			}
		}
	}
	return base
}

// findNames returns the start and end of each non-overlapping rule match in
// text, leftmost first, as regexp's FindAllStringIndex does.
func findNames(text string, rule nameRule) [][]int {
	var out [][]int
	low := asciiLower(text)
	pos := 0
	for r0 := 0; r0 < len(text); {
		if !nameChar(text[r0]) {
			r0++
			continue
		}
		e := r0
		for e < len(text) && nameChar(text[e]) {
			e++
		}
		start, end := matchRun(text, low, r0, e, pos, rule)
		if start >= 0 {
			out = append(out, []int{start, end})
			pos = end
			r0 = max(e, end)
			continue
		}
		r0 = e
	}
	return out
}

// matchRun is the leftmost match whose name ends at e, the end of the run
// starting at r0, and which starts at or after pos; -1 when there is none.
func matchRun(text, low string, r0, e, pos int, rule nameRule) (int, int) {
	if rule == ruleFlag && (text[r0] != '-' || r0 > 0 && !spaceChar(text[r0-1])) {
		return -1, -1
	}
	end := separatorEnd(text, e, rule)
	if end < 0 {
		return -1, -1
	}
	if rule == ruleFlag {
		// The dashes open the run: a space or the text start before them.
		s := r0 - 1
		if r0 == 0 || r0 == 1 && spaceChar(text[0]) {
			s = 0
		}
		if s < pos || r0 > 0 && !spaceChar(text[r0-1]) || text[r0] != '-' {
			return -1, -1
		}
		var valid [startWindow]bool
		base := nameStarts(text, low, r0, e, &valid)
		for _, p := range []int{r0 + 1, r0 + 2} {
			if p == r0+2 && (p > e || text[r0+1] != '-') {
				continue
			}
			if p >= base && p < e && valid[p-base] {
				return s, end
			}
		}
		return -1, -1
	}
	var valid [startWindow]bool
	base := nameStarts(text, low, r0, e, &valid)
	for p := max(base, pos); p < e; p++ {
		if valid[p-base] && boundary(text, p) {
			return p, end
		}
	}
	return -1, -1
}
