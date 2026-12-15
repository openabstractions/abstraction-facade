package redact

import (
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/openabstractions/abstraction-facade/go-core/redact/redacttest"
)

// The expressions findNames replaced, kept as the reference it must equal.
const oldSecretName = `(?:[\w.-]{0,64}(?:token|key|secret|passw(?:or)?d|passphrase|credential|signature|cookie|authorization)[\w.-]{0,64}|(?:[\w.-]{0,64}[_.-])?(?:auth|pass|pwd|pw|sig)(?:[_.-][\w.-]{0,64})?\b)`

var oldRules = map[nameRule]*regexp.Regexp{
	ruleFlag:   regexp.MustCompile(`(?i)(?:^|\s)--?` + oldSecretName + `(?:\s*=\s*|\s+)`),
	ruleField:  regexp.MustCompile(`(?i)\b` + oldSecretName + `(?:\\?["'])?\s*(?:=>|[:=>])\s*`),
	rulePhrase: regexp.MustCompile(`(?i)\b` + oldSecretName + `\s+(?:is|was|are)(?:\s*:)?\s+`),
}

var oldAnchored = map[*anchoredRule]*regexp.Regexp{
	authorizationName: regexp.MustCompile(`(?i)\b(?:(?:proxy-)?authorization|(?:set-)?cookie)(?:\\?["'])?\s*[:=]\s*`),
	authorizationBare: regexp.MustCompile(`(?i)\b(?:proxy-)?authorization\s+`),
	bearerName:        regexp.MustCompile(`(?i)\bbearer\b[\s:=]*|\bbearer`),
	urlCredentials:    regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.-]*://)[^/\s@"'\\]+@`),
	prefixedKey:       regexp.MustCompile(`\b(hf_|sk-|gh[pousr]_|github_pat_|glpat-|xox[abprs]-)[A-Za-z0-9_\-]+`),
	jwt:               regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{4,}\.[A-Za-z0-9_-]{4,}\.[A-Za-z0-9_-]*`),
	awsKeyID:          regexp.MustCompile(`\b(?:AKIA|ASIA)[A-Z0-9]{16}\b`),
	googleKey:         regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}\b`),
}

var oldLongToken = regexp.MustCompile(`[A-Za-z0-9+/=_%-]{32,}`)

func sameMatches(t *testing.T, line string) bool {
	t.Helper()
	for rule, old := range oldRules {
		want, got := old.FindAllStringIndex(line, -1), findNames(line, rule)
		if len(want) != len(got) {
			t.Errorf("rule %d %q: old %v new %v", rule, line, want, got)
			return false
		}
		for i := range want {
			if want[i][0] != got[i][0] || want[i][1] != got[i][1] {
				t.Errorf("rule %d %q: old %v new %v", rule, line, want, got)
				return false
			}
		}
	}
	for rule, old := range oldAnchored {
		want, got := old.FindAllStringSubmatchIndex(line, -1), rule.FindAllStringSubmatchIndex(line)
		if fmtIndex(want) != fmtIndex(got) {
			t.Errorf("%s %q: old %v new %v", old, line, want, got)
			return false
		}
	}
	if want, got := oldLongToken.FindAllStringIndex(line, -1), longTokenRuns(line); fmtIndex(want) != fmtIndex(got) {
		t.Errorf("long token %q: old %v new %v", line, want, got)
		return false
	}
	return true
}

func fmtIndex(m [][]int) string {
	var b strings.Builder
	for _, x := range m {
		for _, i := range x {
			b.WriteString(strconv.Itoa(i) + ",")
		}
		b.WriteString(";")
	}
	return b.String()
}

func TestNameMatcherEqualsTheExpressions(t *testing.T) {
	var lines []string
	for _, c := range redacttest.Cases {
		lines = append(lines, c.In)
	}
	lines = append(lines, redacttest.Shapes()...)
	lines = append(lines, redacttest.NamedLines()...)
	lines = append(lines, redacttest.RandomLines(300000)...)
	failed := 0
	for _, line := range lines {
		if !sameMatches(t, line) {
			if failed++; failed > 20 {
				t.Fatal("too many differences")
			}
		}
	}
}

// Time per byte stays flat when the input doubles, for the worst inputs
// the expressions had.
func TestNameMatcherTimePerByteStaysFlat(t *testing.T) {
	for _, unit := range []string{"-pw", " -pw", "pw=", "token ", "a"} {
		perByte := func(size int) float64 {
			text := strings.Repeat(unit, size/len(unit))
			at := time.Now()
			Values(text)
			Line(text, 0)
			return float64(time.Since(at)) / float64(len(text))
		}
		perByte(1 << 16)
		small, large := perByte(1<<18), perByte(1<<20)
		if large > 3*small+5 {
			t.Errorf("%q: %.1f ns/byte at 256 KB, %.1f at 1 MB", unit, small, large)
		}
		t.Logf("%q: %.1f ns/byte at 256 KB, %.1f at 1 MB", unit, small, large)
	}
}

// JWT starts that never complete one, and many content digests, cost time
// that grows with the text's length.
func TestJWTAndDigestRunsTimePerByteStaysFlat(t *testing.T) {
	hex := strings.Repeat("0123456789abcdef", 4)
	for _, unit := range []string{"eyJa-", hex + " ", "x sha256:" + hex + " "} {
		// Each reading repeats the work for at least 20 ms, so a fast run is
		// measured above the clock's step.
		perByte := func(size int) float64 {
			text := strings.Repeat(unit, size/len(unit))
			at, runs := time.Now(), 0
			for ; runs == 0 || time.Since(at) < 20*time.Millisecond; runs++ {
				Values(text)
				Line(text, 0)
			}
			return float64(time.Since(at)) / float64(runs*len(text))
		}
		perByte(1 << 12)
		small, large := perByte(1<<12), perByte(1<<15)
		if large > 3*small+5 {
			t.Errorf("%q: %.1f ns/byte at 4 KB, %.1f at 32 KB", unit[:5], small, large)
		}
		t.Logf("%q: %.1f ns/byte at 4 KB, %.1f at 32 KB", unit[:5], small, large)
	}
}
