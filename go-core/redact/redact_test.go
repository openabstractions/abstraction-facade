package redact_test

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/openabstractions/abstraction-facade/go-core/redact"
	"github.com/openabstractions/abstraction-facade/go-core/redact/redacttest"
)

// Every row of the bypass table gives its text, and no secret of the table
// survives in any answer.
func TestLine(t *testing.T) {
	for _, c := range redacttest.Cases {
		got := redact.Line(c.In, 0)
		if got != c.Want {
			t.Errorf("Line(%q) = %q, want %q", c.In, got, c.Want)
		}
		for _, secret := range redacttest.Secrets {
			if strings.Contains(got, secret) {
				t.Errorf("Line(%q) = %q keeps %q", c.In, got, secret)
			}
		}
	}
}

// A limit cuts on a character boundary after redaction, so a cut never
// splits a secret into a part the rules no longer see.
func TestLineLimit(t *testing.T) {
	long := strings.Repeat("\u00e9", 300)
	if got := redact.Line(long, 240); len(got) > 240 || !utf8.ValidString(got) {
		t.Fatalf("Line cut to %d bytes, valid %v", len(got), utf8.ValidString(got))
	}
	secret := strings.Repeat("x", 200) + " token=abcdefghijk"
	if got := redact.Line(secret, 210); strings.Contains(got, "abc") {
		t.Fatalf("Line(%q, 210) = %q keeps the start of the value", secret, got)
	}
	if got := redact.Line("plain", 0); got != "plain" {
		t.Fatalf("Line(plain, 0) = %q", got)
	}
}

func TestLineWithSecretsRedactsNormalizedValuesBeforeTruncation(t *testing.T) {
	exact := []string{"opaque-prefix", "prefix\u200b-tail", "two\twords", "redacted"}
	text := "Saw opaque-pre\u200bfix-tail and two  words."
	if got := redact.LineWithSecrets(text, 0, exact); got != "Saw [redacted] and [redacted]." {
		t.Fatalf("normalized or overlapping value escaped: %q", got)
	}
	if got := redact.LineWithSecrets(text, len("Saw [redacted]"), exact); got != "Saw [redacted]" {
		t.Fatalf("diagnostic retained a partial value at the limit: %q", got)
	}
}

// A literal replacement character stays; an invalid byte is a separator.
func TestLineInvalidBytes(t *testing.T) {
	if got := redact.Line("Bearer\xfftok3n", 0); strings.Contains(got, "tok3n") {
		t.Fatalf("an invalid byte joined bearer and its value: %q", got)
	}
	if got := redact.Line("a \ufffd b", 0); got != "a \ufffd b" {
		t.Fatalf("Line kept %q", got)
	}
}

// Values redacts what Line redacts, line by line, keeping newlines, spacing
// and long runs that carry no credential's name or prefix.
func TestValues(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"DB_PASSWORD=hunter2hunter2", "DB_PASSWORD=[redacted]"},
		{"AWS_SECRET_ACCESS_KEY=wJalrXUtnFEMI", "AWS_SECRET_ACCESS_KEY=[redacted]"},
		{`{"password": "correct horse battery staple"}`, `{"password": "[redacted]"}`},
		{`{"note":"password=\"abcdefgh\""}`, `{"note":"password=\"[redacted]\""}`},
		{`{"a":"see x://foo:","b":"bar@baz"}`, `{"a":"see x://foo:","b":"bar@baz"}`},
		{"Authorization: Bearer abc.def.ghi\nnext line stays", "Authorization: [redacted]\nnext line stays"},
		{"tokens: 512  and\ttabs", "tokens: 512  and\ttabs"},
		{"model sha256:" + strings.Repeat("ab", 32) + " and run " + strings.Repeat("a1", 20), "model sha256:" + strings.Repeat("ab", 32) + " and run " + strings.Repeat("a1", 20)},
	} {
		if got := redact.Values(c.in); got != c.want {
			t.Errorf("Values(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
