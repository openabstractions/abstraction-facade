// Package redact owns how OA shows text a provider or engine printed: one
// line, with terminal escapes and invisible characters gone and anything
// shaped like a credential replaced by [redacted]. Every place that carries
// such text beyond the provider's own log (an exit reason, a refused check,
// a relayed reply) passes it through Line.
package redact

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Placeholder replaces each redacted value.
const Placeholder = "[redacted]"

// Line is text as OA may show it: terminal escape sequences, control
// characters, invalid bytes and Unicode separators each become a space,
// format characters (Unicode Cf: bidi overrides, zero-width characters) are
// removed, runs of spaces become one, and credential-shaped values are
// redacted. A positive limit then cuts the result to at most limit bytes on
// a character boundary.
//
// Redacted are: the whole value of an Authorization, Proxy-Authorization,
// Cookie or Set-Cookie header, also "Authorization Basic ..." with no
// separator; a bearer credential; the value of a field (name: value,
// name=value, name => value, <name>value), flag or phrase (name is value)
// whose name is a secretName, quoted (also with escaped quotes) or not, with
// the credential after an auth scheme word; URL user information; a JWT;
// keys with a known prefix (hf_, sk-, ghp_ and the other GitHub forms,
// glpat-, xox?-); AWS access key ids; Google API keys; and any run of 32 or more base64, hex
// or percent-encoded characters that holds a digit and 16 or more
// characters without a separator.
//
// Kept readable: a count of at most eight digits after a name whose only
// secret word is key or token (tokens: 4096), and a sha256:<64 hex> digest.
// Every such choice is a row of redacttest.Cases.
func Line(text string, limit int) string {
	return LineWithSecrets(text, limit, nil)
}

// LineWithSecrets applies Line's display rules and also redacts the normalized
// spelling of each known value. Exact matching precedes heuristic redaction and
// the byte limit, which could otherwise hide part of a match.
func LineWithSecrets(text string, limit int, exact []string) string {
	text = redactLongTokens(values(redactExact(normalize(text), exact)))
	if limit > 0 && len(text) > limit {
		cut := limit
		for cut > 0 && !utf8.RuneStart(text[cut]) {
			cut--
		}
		text = strings.TrimSpace(text[:cut])
	}
	return text
}

func redactExact(text string, exact []string) string {
	var matches []int
	for _, value := range exact {
		secret := normalize(value)
		if secret == "" {
			continue
		}
		for offset := 0; offset < len(text); {
			at := strings.Index(text[offset:], secret)
			if at < 0 {
				break
			}
			begin := offset + at
			if matches == nil {
				matches = make([]int, len(text)+1)
			}
			matches[begin]++
			matches[begin+len(secret)]--
			offset = begin + 1
		}
	}
	if matches == nil {
		return text
	}
	// Render the union once. Overlap between known values cannot leave a
	// partial match behind, and replacements never enter the match scan.
	var visible strings.Builder
	active := 0
	for i := range len(text) {
		previous := active
		active += matches[i]
		if active == 0 {
			visible.WriteByte(text[i])
		} else if previous == 0 {
			visible.WriteString(Placeholder)
		}
	}
	return visible.String()
}

// Values redacts the credential-shaped values Line redacts, line by line,
// and keeps every other character of text: nothing is normalised or cut,
// and a long run of letters and digits stays unless a credential's name or
// prefix marks it. The logging service applies it to every record's message
// and attribute values (logging LOG-S19).
func Values(text string) string {
	if !strings.Contains(text, "\n") {
		return values(text)
	}
	lines := strings.SplitAfter(text, "\n")
	for i, line := range lines {
		body := strings.TrimRight(line, "\r\n")
		lines[i] = values(body) + line[len(body):]
	}
	return strings.Join(lines, "")
}

// values is the redaction of one line, before Line's long-run rule. A line
// holding none of shapeHints matches no rule below and is returned as is.
func values(text string) string {
	if !hinted(text) {
		return text
	}
	text = redactValues(text, authorizationName.FindAllStringIndex, valueRest)
	text = redactValues(text, authorizationBare.FindAllStringIndex, valueSchemeRest)
	text = urlCredentials.replace(text, true, "@")
	text = redactValues(text, flagNames, valueWord)
	text = redactValues(text, fieldNames, valueWord)
	text = redactValues(text, phraseNames, valuePhrase)
	text = redactValues(text, bearerName.FindAllStringIndex, valueWord)
	text = prefixedKey.replace(text, true, "")
	text = jwt.replace(text, false, "")
	text = awsKeyID.replace(text, false, "")
	return googleKey.replace(text, false, "")
}

// shapeHints are lower-case fragments, one of which every match of values'
// rules contains: a secret name word, a header name, bearer, a URL, or a key
// prefix.
var shapeHints = []string{"key", "auth", "pass", "pw", "sig", "token", "secret", "credential", "cookie", "bearer", "://", "eyj", "akia", "asia", "hf_", "sk-", "gh", "github_pat_", "glpat-", "xox", "aiza"}

// hinted reports whether text holds a shapeHints fragment, in any case.
func hinted(text string) bool {
	lower := strings.ToLower(text)
	for _, hint := range shapeHints {
		if strings.Contains(lower, hint) {
			return true
		}
	}
	return false
}

// Escape sequences a terminal reads: CSI (ESC [ ... final), OSC (ESC ] ...
// BEL or ST) and any other two-byte escape.
var terminalEscape = regexp.MustCompile("\x1b\\[[0-?]*[ -/]*[@-~]|\x1b\\][^\x07\x1b]*(?:\x07|\x1b\\\\)|\x1b[@-_]")

// normalize makes text one line of visible characters. A removed control or
// escape leaves a space, so it never joins a name to the value after it.
func normalize(text string) string {
	text = terminalEscape.ReplaceAllString(text, " ")
	var b strings.Builder
	b.Grow(len(text))
	space := true
	for i, r := range text {
		switch {
		case r == utf8.RuneError && !strings.HasPrefix(text[i:], "\ufffd"),
			unicode.IsControl(r), unicode.IsSpace(r),
			unicode.In(r, unicode.Zs, unicode.Zl, unicode.Zp):
			if !space {
				b.WriteByte(' ')
				space = true
			}
		case unicode.Is(unicode.Cf, r):
		default:
			b.WriteRune(r)
			space = false
		}
	}
	return strings.TrimSpace(b.String())
}

// strongWords mark a name as a credential's own. A name holding only key or
// token (tokens, monkey, primary key) lets a short count through: weakName.
var strongWords = []string{"secret", "pass", "credential", "auth", "pw", "sig"}

// weakName is a matched name whose only secret word is key or token.
func weakName(name string) bool {
	name = strings.ToLower(name)
	for _, w := range strongWords {
		if strings.Contains(name, w) {
			return false
		}
	}
	return true
}

// shortCount is an all-digit value of at most eight digits: a count or a
// small id, never a credential's whole value.
func shortCount(value string) bool {
	if value == "" || len(value) > 8 {
		return false
	}
	for _, r := range value {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// flagNames, fieldNames and phraseNames find a secret name (names_match.go)
// in a flag, a field and a phrase.
func flagNames(text string, _ int) [][]int   { return findNames(text, ruleFlag) }
func fieldNames(text string, _ int) [][]int  { return findNames(text, ruleField) }
func phraseNames(text string, _ int) [][]int { return findNames(text, rulePhrase) }

// authSchemes are words that open an Authorization value; a field whose value
// starts with one has the credential after it redacted too.
var authSchemes = map[string]bool{"bearer": true, "basic": true, "digest": true, "token": true, "negotiate": true}

// digestBefore reports sha256:, at a word boundary, just before i: a
// content digest names bytes, not a credential, and stays readable. Only
// the seven bytes before i are read.
func digestBefore(text string, i int) bool {
	const prefix = "sha256:"
	n := i - len(prefix)
	return n >= 0 && strings.EqualFold(text[n:i], prefix) && (n == 0 || !wordChar(text[n-1]))
}

// redactLongTokens replaces each secretShaped run, except a 64-hex digest
// right after sha256:.
func redactLongTokens(text string) string {
	var b strings.Builder
	last := 0
	for _, m := range longTokenRuns(text) {
		run := text[m[0]:m[1]]
		if !secretShaped(run) || len(run) == 64 && isHex(run) && digestBefore(text, m[0]) {
			continue
		}
		b.WriteString(text[last:m[0]])
		b.WriteString(Placeholder)
		last = m[1]
	}
	if last == 0 {
		return text
	}
	b.WriteString(text[last:])
	return b.String()
}

func isHex(s string) bool {
	for _, r := range s {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F') {
			return false
		}
	}
	return true
}

// secretShaped is a long run that is not a path, an identifier or a model
// name: it holds a digit and 16 or more characters with no /, _ or - between
// them. A UUID, x86_64-linux-gnu or Qwen2.5-Coder-32B-Instruct stays, and so,
// by the same rule, does a base64url token whose - and _ fall less than 16
// characters apart, and a token of letters alone; a name before either
// still has it redacted.
func secretShaped(run string) bool {
	if !strings.ContainsAny(run, "0123456789") {
		return false
	}
	longest := 0
	for _, part := range strings.FieldsFunc(run, func(r rune) bool { return r == '/' || r == '_' || r == '-' }) {
		longest = max(longest, len(part))
	}
	return longest >= 16
}

// How far a value runs after its name.
type valueForm int

const (
	// valueWord runs to a space or a delimiter.
	valueWord valueForm = iota
	// valueRest runs to the end of the text: a header's whole value.
	valueRest
	// valuePhrase is a valueWord that is not a common word ("the key is
	// missing" names no key).
	valuePhrase
	// valueSchemeRest is a valueRest that starts with an auth scheme word,
	// and nothing otherwise ("Authorization header missing" names none).
	valueSchemeRest
)

// commonWords follow "key is" in messages that name no secret.
var commonWords = map[string]bool{
	"a": true, "an": true, "the": true, "not": true, "no": true, "missing": true, "invalid": true,
	"required": true, "empty": true, "expired": true, "wrong": true, "incorrect": true, "set": true,
	"unset": true, "none": true, "null": true, "too": true, "being": true, "now": true, "already": true,
}

// redactValues replaces the value after each match of name. A quoted value,
// with plain or escaped quotes, is redacted to its closing quote, spaces
// included; an unclosed quote to the end.
func redactValues(text string, name func(string, int) [][]int, form valueForm) string {
	var b strings.Builder
	last := 0
	for _, m := range name(text, -1) {
		if m[0] < last {
			continue
		}
		start, end := valueSpan(text, m[1], form)
		value := text[start:end]
		if value == "" || strings.HasPrefix(text[start:], Placeholder) || form == valuePhrase && commonWords[strings.ToLower(strings.TrimRight(value, ".:!"))] {
			continue
		}
		judged := form != valueRest && form != valueSchemeRest
		name := nameIn(text[m[0]:m[1]])
		// token_id=7, cookie_name=sid: the name describes a secret.
		if judged && DescribedName(name) {
			continue
		}
		// An unquoted { or [ opens a JSON object or array. Under a secret
		// name every value in it is hidden; under any other name each
		// member is judged by its own name. The structure stays valid.
		if judged && start == m[1] && (value[0] == '{' || value[0] == '[') {
			if !SecretName(name) {
				continue
			}
			closed := structureEnd(text, start)
			b.WriteString(text[last:start])
			b.WriteString(hideStructure(text[start:closed], placeholderFor(text[m[0]:m[1]], true)))
			last = closed
			continue
		}
		// tokens: 4096, monkey: 5: a count after a name that only holds key
		// or token. Never after a credential's own name (strongWords).
		// key=asks.app.connect, key=sha256:<hex>: a dotted identifier or a
		// digest after such a name.
		if judged && weakName(text[m[0]:m[1]]) && (shortCount(value) || identifierValue(value)) {
			continue
		}
		b.WriteString(text[last:start])
		b.WriteString(placeholderFor(text[m[0]:m[1]], start == m[1]))
		last = end
	}
	if last == 0 {
		return text
	}
	b.WriteString(text[last:])
	return b.String()
}

// placeholderFor is the placeholder for a value after name. A JSON name in
// quotes whose value had none (a number, true, false or null) gets a quoted
// placeholder, so the JSON stays valid; an escaped quote stays escaped.
func placeholderFor(name string, unquoted bool) string {
	switch {
	case !unquoted:
		return Placeholder
	case strings.Contains(name, `\"`):
		return `\"` + Placeholder + `\"`
	case strings.Contains(name, `"`):
		return `"` + Placeholder + `"`
	}
	return Placeholder
}

// valueSpan is the value starting at i, without its quotes.
func valueSpan(text string, i int, form valueForm) (int, int) {
	rest := text[i:]
	switch {
	case strings.HasPrefix(rest, `\"`):
		if end := strings.Index(rest[2:], `\"`); end >= 0 {
			return i + 2, i + 2 + end
		}
		return i + 2, len(text)
	case strings.HasPrefix(rest, `"`):
		for j := 1; j < len(rest); j++ {
			switch rest[j] {
			case '\\':
				j++
			case '"':
				return i + 1, i + j
			}
		}
		return i + 1, len(text)
	case strings.HasPrefix(rest, `'`):
		if end := strings.IndexByte(rest[1:], '\''); end >= 0 {
			return i + 1, i + 1 + end
		}
		return i + 1, len(text)
	case form == valueRest:
		return i, len(text)
	case form == valueSchemeRest:
		if authSchemes[strings.ToLower(rest[:wordEnd(rest)])] {
			return i, len(text)
		}
		return i, i
	}
	end := wordEnd(rest)
	// "auth: Basic <credential>": the scheme and the credential after it.
	if authSchemes[strings.ToLower(rest[:end])] && strings.HasPrefix(rest[end:], " ") && end+1 < len(rest) {
		end += 1 + wordEnd(rest[end+1:])
	}
	return i, i + end
}

// wordEnd is where an unquoted value starting text ends: at a space or a
// delimiter, or at the end.
func wordEnd(text string) int {
	if end := strings.IndexAny(text, " \"',;&)]}<"); end >= 0 {
		return end
	}
	return len(text)
}

// nameIn is the name inside a matched name and its separator.
func nameIn(match string) string {
	i := 0
	for i < len(match) && !wordChar(match[i]) {
		i++
	}
	j := i
	for j < len(match) && nameChar(match[j]) {
		j++
	}
	return match[i:j]
}

// identifierValue reports a value that names a thing: a dotted identifier
// of letters (asks.app.connect) or a sha256: digest.
func identifierValue(value string) bool {
	if rest, ok := strings.CutPrefix(value, "sha256:"); ok {
		return len(rest) == 64 && strings.Trim(rest, "0123456789abcdefABCDEF") == ""
	}
	if !strings.Contains(value, ".") || strings.HasPrefix(value, ".") || strings.HasSuffix(value, ".") {
		return false
	}
	for i := 0; i < len(value); i++ {
		if c := value[i]; !(c >= 'a' && c <= 'z' || c == '.' || c == '_') {
			return false
		}
	}
	return true
}

// structureEnd is where the JSON object or array opening at start closes,
// or the text's end. Strings, with escaped or plain quotes, are skipped.
func structureEnd(text string, start int) int {
	depth := 0
	for i := start; i < len(text); i++ {
		switch text[i] {
		case '{', '[':
			depth++
		case '}', ']':
			if depth--; depth == 0 {
				return i + 1
			}
		case '"', '\'':
			i = stringEnd(text, i, false) - 1
		case '\\':
			if i+1 < len(text) && text[i+1] == '"' {
				i = stringEnd(text, i, true) - 1
			}
		}
	}
	return len(text)
}

// stringEnd is the end of the string opening at i: after its closing " or
// ', or \" when escaped.
func stringEnd(text string, i int, escaped bool) int {
	if escaped {
		for j := i + 2; j < len(text); j++ {
			if text[j] == '\\' && j+1 < len(text) {
				if text[j+1] == '"' {
					return j + 2
				}
				j++
			}
		}
		return len(text)
	}
	quote := text[i]
	for j := i + 1; j < len(text); j++ {
		switch text[j] {
		case '\\':
			j++
		case quote:
			return j + 1
		}
	}
	return len(text)
}

// hideStructure hides every value in a JSON object or array, or a Python
// one with ' strings and bare words: a string becomes the placeholder in its
// own quotes, a number or other bare word quoted, the placeholder in the
// structure's quoting. Keys, a string or word before :, and true, false,
// null, True, False and None stay.
func hideStructure(s, quoted string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		c := s[i]
		escaped := c == '\\' && i+1 < len(s) && s[i+1] == '"'
		end, value := i+1, quoted
		switch {
		case c == '"' || c == '\'' || escaped:
			end = stringEnd(s, i, escaped)
			q := s[i : i+1]
			if escaped {
				q = s[i : i+2]
			}
			value = q + Placeholder + q
		case strings.IndexByte(structureBytes, c) < 0:
			for end < len(s) && strings.IndexByte(structureBytes, s[end]) < 0 {
				end++
			}
			if structureLiterals[s[i:end]] {
				b.WriteString(s[i:end])
				i = end
				continue
			}
		default:
			b.WriteByte(c)
			i++
			continue
		}
		if k := skipSpaces(s, end); k < len(s) && s[k] == ':' {
			b.WriteString(s[i:end])
		} else {
			b.WriteString(value)
		}
		i = end
	}
	return b.String()
}

// structureBytes end a bare word in a structure.
const structureBytes = "{}[],: \t\n\f\r\"'\\"

var structureLiterals = map[string]bool{"true": true, "false": true, "null": true, "True": true, "False": true, "None": true}
