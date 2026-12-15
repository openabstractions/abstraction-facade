package runtime_test

import (
	"context"
	"testing"
	"time"
)

// testContext ends a second before the test's own deadline, so a test under
// parallel load waits as long as its run allows and still reports what it
// waited on.
func testContext(t *testing.T) (context.Context, context.CancelFunc) {
	t.Helper()
	if deadline, ok := t.Deadline(); ok {
		return context.WithDeadline(context.Background(), deadline.Add(-time.Second))
	}
	return context.WithCancel(context.Background())
}
