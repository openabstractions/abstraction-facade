package applications

import (
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// applications@3 keys are timed (idempotency_key_form = "timed"): the service
// reads the issued time from a3.<unix ms>.<nonce> to refuse a stale retry.
func TestNewIdempotencyKeyIsTimed(t *testing.T) {
	form := regexp.MustCompile(`^a3\.([0-9]{13})\.[A-Za-z0-9_-]{32}$`)
	before := time.Now().UnixMilli()
	a, err := NewIdempotencyKey()
	if err != nil {
		t.Fatal(err)
	}
	after := time.Now().UnixMilli()
	m := form.FindStringSubmatch(a)
	if m == nil {
		t.Fatalf("key %q is not a3.<unix ms>.<32 base64url characters>", a)
	}
	issued, _ := strconv.ParseInt(m[1], 10, 64)
	if issued < before || issued > after {
		t.Fatalf("issued %d outside %d..%d", issued, before, after)
	}
	b, err := NewIdempotencyKey()
	if err != nil || a == b || strings.Count(b, ".") != 2 {
		t.Fatalf("fresh keys: %q %q %v", a, b, err)
	}
}
