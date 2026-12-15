//go:build darwin

package supervision

import (
	"os"
	"testing"
)

// awaitGone waits for pid, no child of this process, to end on a kqueue
// NOTE_EXIT watch.
func awaitGone(t *testing.T, pid int, what string) {
	t.Helper()
	if err := observeExit(&os.Process{Pid: pid}); err != nil && !gone(pid) {
		t.Fatalf("%s %d: %v", what, pid, err)
	}
}

// zombie reports whether pid has exited and waits to be reaped.
func zombie(pid int) bool {
	ended, err := exitedNow(&os.Process{Pid: pid})
	return err == nil && ended
}
