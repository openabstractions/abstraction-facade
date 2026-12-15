package redact

import (
	"encoding/json"
	"strings"
	"testing"
)

// A JSON object or array after a secret-looking name stays whole and valid;
// a secret member inside it is redacted by its own name.
func TestValuesKeepsAStructureAfterASecretName(t *testing.T) {
	line := `{"output_tokens_details": {"reasoning_tokens": 7}, "token": {"api_key": "Inv3ntedKeyValue123"}, "max_tokens": 512}`
	got := Values(line)
	var v any
	if err := json.Unmarshal([]byte(got), &v); err != nil {
		t.Fatalf("invalid JSON %v: %s", err, got)
	}
	if !strings.Contains(got, `"reasoning_tokens": 7`) || !strings.Contains(got, `"max_tokens": 512`) || strings.Contains(got, "Inv3ntedKeyValue123") {
		t.Fatalf("got %s", got)
	}
}
