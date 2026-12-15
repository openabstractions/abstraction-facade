package redact

import (
	"regexp"
	"sort"
	"strings"
)

// anchoredRule is a rule whose every match starts at one of its literals. It
// finds the same non-overlapping leftmost matches its whole expression would,
// running the expression, anchored with \A, only where a literal stands. Work
// is bounded per character of the text.
type anchoredRule struct {
	// re is the rule anchored with \A and without its leading \b.
	re *regexp.Regexp
	// literals open every match; fold compares them without case.
	literals []string
	fold     bool
	// boundary requires a word boundary before the match.
	boundary bool
	// starts, when set, gives the candidate starts in place of literals.
	starts func(text string) []int
	// find, when set, finds the matches in place of re.
	find func(text string) [][]int
}

func (a *anchoredRule) candidates(text string) []int {
	if a.starts != nil {
		return a.starts(text)
	}
	haystack := text
	if a.fold {
		haystack = asciiLower(text)
	}
	var out []int
	for _, literal := range a.literals {
		for offset := 0; ; {
			at := strings.Index(haystack[offset:], literal)
			if at < 0 {
				break
			}
			out = append(out, offset+at)
			offset += at + 1
		}
	}
	sort.Ints(out)
	return out
}

// FindAllStringSubmatchIndex returns each match with its groups, as
// regexp's method of the same name does with n < 0.
func (a *anchoredRule) FindAllStringSubmatchIndex(text string) [][]int {
	if a.find != nil {
		return a.find(text)
	}
	var out [][]int
	last := 0
	for _, c := range a.candidates(text) {
		if c < last || a.boundary && !boundary(text, c) {
			continue
		}
		loc := a.re.FindStringSubmatchIndex(text[c:])
		if loc == nil {
			continue
		}
		for i := range loc {
			if loc[i] >= 0 {
				loc[i] += c
			}
		}
		out = append(out, loc)
		last = loc[1]
	}
	return out
}

// FindAllStringIndex is FindAllStringSubmatchIndex without groups; n is
// ignored.
func (a *anchoredRule) FindAllStringIndex(text string, _ int) [][]int {
	matches := a.FindAllStringSubmatchIndex(text)
	for i, m := range matches {
		matches[i] = m[:2]
	}
	return matches
}

// replace puts Placeholder in place of each match, after its first group
// when keepGroup is set, and before after.
func (a *anchoredRule) replace(text string, keepGroup bool, after string) string {
	matches := a.FindAllStringSubmatchIndex(text)
	if len(matches) == 0 {
		return text
	}
	var b strings.Builder
	last := 0
	for _, m := range matches {
		b.WriteString(text[last:m[0]])
		if keepGroup {
			b.WriteString(text[m[2]:m[3]])
		}
		b.WriteString(Placeholder)
		b.WriteString(after)
		last = m[1]
	}
	b.WriteString(text[last:])
	return b.String()
}

// asciiLower lowers ASCII letters only, keeping every byte offset.
func asciiLower(text string) string {
	for i := 0; i < len(text); i++ {
		if c := text[i]; c >= 'A' && c <= 'Z' {
			b := []byte(text)
			for j := i; j < len(b); j++ {
				if b[j] >= 'A' && b[j] <= 'Z' {
					b[j] += 'a' - 'A'
				}
			}
			return string(b)
		}
	}
	return text
}

func schemeChar(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '+' || c == '.' || c == '-'
}

func letter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

// urlStarts is, for each ://, the leftmost place its scheme can start: a
// letter at a word boundary within the scheme characters before it.
func urlStarts(text string) []int {
	var out []int
	from := 0
	for offset := 0; ; {
		at := strings.Index(text[offset:], "://")
		if at < 0 {
			return out
		}
		k := offset + at
		r := k
		for r > from && schemeChar(text[r-1]) {
			r--
		}
		for p := r; p < k; p++ {
			if letter(text[p]) && boundary(text, p) {
				out = append(out, p)
				break
			}
		}
		from = k + 3
		offset = k + 1
	}
}

// longTokenRuns are the runs of 32 or more characters of
// [A-Za-z0-9+/=_%-], as start and end.
func longTokenRuns(text string) [][]int {
	var out [][]int
	for i := 0; i < len(text); {
		if !tokenChar(text[i]) {
			i++
			continue
		}
		j := i
		for j < len(text) && tokenChar(text[j]) {
			j++
		}
		if j-i >= 32 {
			out = append(out, []int{i, j})
		}
		i = j
	}
	return out
}

func tokenChar(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '+' || c == '/' || c == '=' || c == '_' || c == '%' || c == '-'
}

var (
	authorizationName = &anchoredRule{
		re:       regexp.MustCompile(`(?i)\A(?:(?:proxy-)?authorization|(?:set-)?cookie)(?:\\?["'])?\s*[:=]\s*`),
		literals: []string{"proxy-authorization", "authorization", "set-cookie", "cookie"}, fold: true, boundary: true,
	}
	// "Authorization Basic <credential>" with no separator: redacted when
	// the word after the name is an auth scheme (valueSchemeRest).
	authorizationBare = &anchoredRule{
		re:       regexp.MustCompile(`(?i)\A(?:proxy-)?authorization\s+`),
		literals: []string{"proxy-authorization", "authorization"}, fold: true, boundary: true,
	}
	bearerName = &anchoredRule{
		re:       regexp.MustCompile(`(?i)\A(?:bearer\b[\s:=]*|bearer)`),
		literals: []string{"bearer"}, fold: true, boundary: true,
	}
	// User information holds no quote or backslash, so a match never runs
	// from one quoted JSON value into the next.
	urlCredentials = &anchoredRule{
		re:     regexp.MustCompile(`(?i)\A([a-z][a-z0-9+.-]*://)[^/\s@"'\\]+@`),
		starts: urlStarts,
	}
	prefixedKey = &anchoredRule{
		re: regexp.MustCompile(`\A(hf_|sk-|gh[pousr]_|github_pat_|glpat-|xox[abprs]-)[A-Za-z0-9_\-]+`),
		literals: []string{"hf_", "sk-", "ghp_", "gho_", "ghu_", "ghs_", "ghr_", "github_pat_", "glpat-",
			"xoxa-", "xoxb-", "xoxp-", "xoxr-", "xoxs-"}, boundary: true,
	}
	// eyJ at a word boundary, four or more of [A-Za-z0-9_-], a dot, four or
	// more, a dot, and any more.
	jwt      = &anchoredRule{find: jwtMatches}
	awsKeyID = &anchoredRule{
		re:       regexp.MustCompile(`\A(?:AKIA|ASIA)[A-Z0-9]{16}\b`),
		literals: []string{"AKIA", "ASIA"}, boundary: true,
	}
	googleKey = &anchoredRule{
		re:       regexp.MustCompile(`\AAIza[0-9A-Za-z_-]{35}\b`),
		literals: []string{"AIza"}, boundary: true,
	}
)

// jwtMatches finds jwt's matches. Each part ends at the first character
// outside [A-Za-z0-9_-], so the starts that share a first part share its
// end and the part after it, which are found once: "eyJa-" repeated
// costs one pass.
func jwtMatches(text string) [][]int {
	partEnd := func(i int) int {
		for i < len(text) && (wordChar(text[i]) || text[i] == '-') {
			i++
		}
		return i
	}
	var out [][]int
	last, first, second := 0, -1, -1
	for offset := 0; ; {
		at := strings.Index(text[offset:], "eyJ")
		if at < 0 {
			return out
		}
		c := offset + at
		offset = c + 1
		if c < last || !boundary(text, c) {
			continue
		}
		if c+3 > first {
			first, second = partEnd(c+3), -1
			if first < len(text) && text[first] == '.' {
				second = partEnd(first + 1)
			}
		}
		if first-(c+3) < 4 || second < 0 || second-first-1 < 4 || second >= len(text) || text[second] != '.' {
			continue
		}
		end := partEnd(second + 1)
		out = append(out, []int{c, end})
		last = end
	}
}
