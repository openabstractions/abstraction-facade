//go:build linux

package supervision

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	identity "github.com/openabstractions/abstraction-identity"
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

// TestLinuxImageStartsTheHeldFile: the test binary is copied to a path and
// held open; another file is renamed over the path; Start with the held
// file runs the test binary, whose os.Executable and argv[0] are the path
// and which holds no descriptor of its image.
func TestLinuxImageStartsTheHeldFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "helper")
	data, err := os.ReadFile(self(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o700); err != nil {
		t.Fatal(err)
	}
	held, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	other := filepath.Join(dir, "other")
	if err := os.WriteFile(other, []byte("#!/bin/sh\necho swapped\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(other, path); err != nil {
		t.Fatal(err)
	}
	out, in := pipe(t)
	defer out.Close()
	p, err := Start(t.Context(), Options{Executable: path, Image: held, Args: helperArgs(), Env: helperEnv("image"), Stdout: in})
	in.Close()
	if err != nil {
		t.Fatal(err)
	}
	line := readLine(t, out)
	if _, err := p.Wait(); err != nil {
		t.Fatal(err)
	}
	fields := strings.Split(line, "\t")
	if len(fields) != 3 {
		t.Fatalf("helper printed %q", line)
	}
	if fields[0] != path || fields[1] != path {
		t.Errorf("executable %q argv[0] %q, want both %q", fields[0], fields[1], path)
	}
	if fields[2] != "fds=" {
		t.Errorf("the child holds its image at descriptors %s", fields[2])
	}
}

// TestLinuxBindStartedBindsTheProgram: BindStarted binds the program, never
// the keeper; the binding outlives Wait and then answers ErrPeerGone; a bind
// after the reap is refused with ErrPeerGone.
func TestLinuxBindStartedBindsTheProgram(t *testing.T) {
	p, err := Start(t.Context(), Options{Executable: self(t), Args: helperArgs(), Env: helperEnv("sleeper")})
	if err != nil {
		t.Fatal(err)
	}
	pin, err := p.BindStarted()
	if err != nil {
		t.Fatal(err)
	}
	defer pin.Close()
	peer, err := pin.Peer()
	if err != nil {
		t.Fatal(err)
	}
	bound, err := peer.Process.AtLeast(identity.ProofBound)
	if err != nil || bound.PID != p.PID() || bound.PID == p.group {
		t.Fatalf("bound %+v (%v), program %d, keeper %d", bound, err, p.PID(), p.group)
	}
	image, err := os.Open(self(t))
	if err != nil {
		t.Fatal(err)
	}
	defer image.Close()
	if err := pin.RunsFile(image); err != nil {
		t.Fatalf("RunsFile while running: %v", err)
	}
	if err := p.Stop(); err != nil {
		t.Fatal(err)
	}
	//unchecked: a stopped program's code is its signal
	_, _ = p.Wait()
	if err := pin.RunsFile(image); !errors.Is(err, identity.ErrPeerGone) {
		t.Fatalf("RunsFile after Wait = %v, want ErrPeerGone", err)
	}
	if again, err := p.BindStarted(); again != nil || !errors.Is(err, identity.ErrPeerGone) {
		t.Fatalf("BindStarted after Wait = %v, want ErrPeerGone", err)
	}
}

// TestLinuxBindStartedRacingTheReapRefusesAfterIt: a program that ends at
// once is reaped by Wait while BindStarted runs. A bind that wins the race
// binds the program and reads it gone once Wait returned; a bind after the
// reap refuses with ErrPeerGone. Neither binds another process.
func TestLinuxBindStartedRacingTheReapRefusesAfterIt(t *testing.T) {
	image, err := os.Open("/bin/true")
	if err != nil {
		t.Skip(err)
	}
	defer image.Close()
	p, err := Start(t.Context(), Options{Executable: "/bin/true"})
	if err != nil {
		t.Fatal(err)
	}
	reaped := make(chan struct{})
	go func() {
		//unchecked: the program's code is not under test
		_, _ = p.Wait()
		close(reaped)
	}()
	pin, err := p.BindStarted()
	<-reaped
	switch {
	case err == nil:
		defer pin.Close()
		peer, perr := pin.Peer()
		if perr != nil {
			t.Fatal(perr)
		}
		if bound, berr := peer.Process.AtLeast(identity.ProofBound); berr != nil || bound.PID != p.PID() {
			t.Fatalf("the bind won the race and bound %+v (%v), program %d", bound, berr, p.PID())
		}
		if err := pin.RunsFile(image); !errors.Is(err, identity.ErrPeerGone) {
			t.Fatalf("RunsFile after the reap = %v, want ErrPeerGone", err)
		}
	case !errors.Is(err, identity.ErrPeerGone):
		t.Fatalf("BindStarted racing the reap = %v, want a binding or ErrPeerGone", err)
	}
	if again, err := p.BindStarted(); again != nil || !errors.Is(err, identity.ErrPeerGone) {
		t.Fatalf("BindStarted after the reap = %v, want ErrPeerGone", err)
	}
}
