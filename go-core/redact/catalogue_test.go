package redact_test

import (
	"strings"
	"testing"

	"github.com/openabstractions/abstraction-facade/go-core/redact"
	"github.com/openabstractions/abstraction-facade/go-core/redact/redacttest"
)

func TestOneCatalogueKnowsEveryNameAndShape(t *testing.T) {
	for _, name := range redacttest.SecretNames {
		if !redact.SecretName(name) {
			t.Errorf("SecretName(%q) = false", name)
		}
	}
	for _, name := range redacttest.OrdinaryNames {
		if redact.SecretName(name) {
			t.Errorf("SecretName(%q) = true", name)
		}
	}
	for _, line := range redacttest.NamedLines() {
		for _, got := range []string{redact.Line(line, 0), redact.Values(line)} {
			if strings.Contains(got, redacttest.NameValue) {
				t.Errorf("%q -> %q", line, got)
			}
		}
	}
	for _, line := range redacttest.Shapes() {
		for _, got := range []string{redact.Line(line, 0), redact.Values(line)} {
			if !strings.Contains(got, redact.Placeholder) || strings.Contains(got, redacttest.GoogleKey) {
				t.Errorf("%q -> %q", line, got)
			}
		}
	}
}
