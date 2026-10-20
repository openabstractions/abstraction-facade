package runtime

import (
	"context"
	"testing"
	"time"
)

// testContext bounds a test's own calls by the test's deadline, a second
// before it so the test reports what it waited on. Under parallel load a
// runtime start and its first calls can take longer than any fixed budget.
func testContext(t *testing.T) (context.Context, context.CancelFunc) {
	t.Helper()
	if deadline, ok := t.Deadline(); ok {
		return context.WithDeadline(context.Background(), deadline.Add(-time.Second))
	}
	return context.WithCancel(context.Background())
}
