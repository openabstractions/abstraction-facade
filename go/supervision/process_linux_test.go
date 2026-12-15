//go:build linux

package supervision

import (
	"errors"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// awaitGone waits for pid, no child of this process, to end on its pidfd's
// exit event, until the test's deadline.
func awaitGone(t *testing.T, pid int, what string) {
	t.Helper()
	fd, err := unix.PidfdOpen(pid, 0)
	if err != nil {
		if gone(pid) {
			return
		}
		t.Fatalf("%s %d: %v", what, pid, err)
	}
	defer unix.Close(fd)
	deadline, ok := t.Deadline()
	for {
		ms := -1
		if ok {
			ms = int(time.Until(deadline) / time.Millisecond)
			if ms <= 0 {
				t.Fatalf("%s %d still runs at the test's deadline", what, pid)
			}
		}
		n, err := unix.Poll([]unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}, ms)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if n > 0 {
			return
		}
	}
}

// zombie reports whether pid has exited and waits to be reaped.
func zombie(pid int) bool {
	fields, err := statFields(pid)
	return err == nil && len(fields) > 0 && string(fields[0]) == "Z"
}
