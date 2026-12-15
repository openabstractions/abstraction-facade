//go:build linux || darwin

package supervision

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	identity "github.com/openabstractions/abstraction-identity"
	"golang.org/x/sys/unix"
)

// unixRole selects what the test binary does when a test starts it as a
// program of a tree.
const unixRole = "OA_SUPERVISION_UNIX_ROLE"

// helperLifetime is longer than any test of this file waits; a helper no
// test killed ends then.
const helperLifetime = 5 * time.Minute

// waitForKill keeps a helper running until it is killed. A timer holds it: the
// Go runtime ends a program whose goroutines all block for good with code 2.
func waitForKill() {
	time.Sleep(helperLifetime)
	os.Exit(9)
}

// TestUnixHelper is the started program, by role. It does nothing in a
// test run of its own.
func TestUnixHelper(t *testing.T) {
	switch os.Getenv(unixRole) {
	case "":
		return
	case "sleeper":
		// Ends when killed.
		waitForKill()
	case "parent":
		// Starts a grandchild in its own group, prints its id and waits.
		child := startSelf(t, "sleeper", false)
		fmt.Println(child)
		waitForKill()
	case "parent-exits":
		child := startSelf(t, "sleeper", false)
		fmt.Println(child)
		os.Stdout.Sync()
		//unchecked: the parent ends with its own code
		_, _ = io.Copy(io.Discard, os.Stdin)
		os.Exit(3)
	case "parent-setsid":
		child := startSelf(t, "sleeper", true)
		fmt.Println(child)
		waitForKill()
	case "setsid-self":
		// Leaves the group with a session of its own, then waits.
		if _, err := syscall.Setsid(); err != nil {
			fmt.Println("error", err)
			os.Exit(6)
		}
		fmt.Println("left")
		waitForKill()
	case "orphaner":
		// A middle helper starts a sleeper and exits; the sleeper's parent
		// becomes init. Prints the sleeper's id and waits.
		cmd := exec.Command(self(t), helperArgs()...)
		cmd.Env = helperEnv("middle")
		out, err := cmd.StdoutPipe()
		if err != nil || cmd.Start() != nil {
			os.Exit(7)
		}
		line := readLine(t, out)
		//unchecked: the middle helper exits by itself
		_ = cmd.Wait()
		fmt.Println(line)
		waitForKill()
	case "middle":
		fmt.Println(startSelf(t, "sleeper", false))
		os.Exit(0)
	case "inherit":
		fd, _ := strconv.Atoi(os.Getenv("OA_SUPERVISION_INHERIT_FD"))
		f := os.NewFile(uintptr(fd), "inherited")
		if _, err := f.WriteString("same number"); err != nil {
			os.Exit(4)
		}
		os.Exit(0)
	case "image":
		// Prints its executable, argv[0] and every descriptor above 2 that
		// still names its own image.
		exe, _ := os.Executable()
		held := ""
		entries, _ := os.ReadDir("/proc/self/fd")
		own, _ := os.Stat("/proc/self/exe")
		for _, e := range entries {
			n, _ := strconv.Atoi(e.Name())
			if n <= 2 {
				continue
			}
			if info, err := os.Stat("/proc/self/fd/" + e.Name()); err == nil && own != nil && os.SameFile(info, own) {
				held += " " + e.Name()
			}
		}
		fmt.Printf("%s\t%s\tfds=%s\n", exe, os.Args[0], strings.TrimSpace(held))
		os.Exit(0)
	case "marker":
		//unchecked: the test reads the marker's absence
		_ = os.WriteFile(os.Getenv("OA_SUPERVISION_MARKER"), nil, 0o600)
		os.Exit(0)
	case "supervisor":
		// Starts a tree, prints the program's and the grandchild's ids,
		// and waits to be killed.
		out, in := pipe(t)
		p, err := Start(context.Background(), Options{Executable: self(t), Args: helperArgs(),
			Env: helperEnv("parent"), Stdout: in})
		if err != nil {
			fmt.Println("error", err)
			os.Exit(5)
		}
		in.Close()
		grandchild := readLine(t, out)
		fmt.Println(p.PID(), grandchild)
		waitForKill()
	}
}

func self(t testing.TB) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return exe
}

func helperArgs() []string { return []string{"-test.run=^TestUnixHelper$"} }

// helperEnv is this process's environment with role in place of its own:
// os.StartProcess keeps a repeated name, and the child reads the first.
func helperEnv(role string, extra ...string) []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, unixRole+"=") {
			env = append(env, kv)
		}
	}
	return append(append(env, unixRole+"="+role), extra...)
}

// startSelf starts the test binary in role, outside supervision; setsid
// moves it to a session and group of its own.
func startSelf(t testing.TB, role string, setsid bool) int {
	t.Helper()
	cmd := exec.Command(self(t), helperArgs()...)
	cmd.Env = helperEnv(role)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: setsid}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	return cmd.Process.Pid
}

func pipe(t testing.TB) (*os.File, *os.File) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	return r, w
}

func readLine(t testing.TB, r io.Reader) string {
	t.Helper()
	line, err := bufio.NewReader(r).ReadString('\n')
	if err != nil {
		t.Fatalf("read the helper's line: %v", err)
	}
	return strings.TrimSpace(line)
}

// startTree starts the test binary in role under supervision and returns it
// with the first line it prints.
func startTree(t *testing.T, role string, stdin *os.File) (*Process, string) {
	t.Helper()
	out, in := pipe(t)
	defer out.Close()
	p, err := Start(t.Context(), Options{Executable: self(t), Args: helperArgs(), Env: helperEnv(role), Stdin: stdin, Stdout: in})
	in.Close()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		//unchecked: the tree may already have ended
		_ = p.Stop()
		//unchecked: cleanup of a tree the test already judged
		_, _ = p.Wait()
	})
	return p, readLine(t, out)
}

// gone reports whether pid no longer runs: it does not exist or is a
// zombie.
func gone(pid int) bool {
	if err := unix.Kill(pid, 0); errors.Is(err, unix.ESRCH) {
		return true
	}
	return zombie(pid)
}

func TestUnixStopEndsGroup(t *testing.T) {
	p, line := startTree(t, "parent", nil)
	grandchild, err := strconv.Atoi(line)
	if err != nil {
		t.Fatal(line)
	}
	if err := p.Stop(); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Wait(); err != nil {
		t.Fatal(err)
	}
	exit, ok := p.Exit()
	if !ok || !exit.Stopped || exit.Signal != "SIGKILL" || exit.Crashed() {
		t.Fatalf("exit after Stop: %+v %t", exit, ok)
	}
	if !gone(grandchild) {
		t.Fatalf("grandchild %d outlived Stop", grandchild)
	}
}

func TestUnixStopEndsProgramThatLeftItsGroup(t *testing.T) {
	p, line := startTree(t, "setsid-self", nil)
	if line != "left" {
		t.Fatal(line)
	}
	if group, err := processGroup(p.PID()); err != nil || group == p.group {
		t.Fatalf("the program's group %d, %v", group, err)
	}
	if err := p.Stop(); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Wait(); err != nil {
		t.Fatal(err)
	}
	if exit, _ := p.Exit(); !exit.Stopped || exit.Signal != "SIGKILL" {
		t.Fatalf("exit: %+v", exit)
	}
	if err := p.Stop(); err != nil {
		t.Fatalf("Stop after Wait: %v", err)
	}
}

func TestUnixParentExitEndsGroup(t *testing.T) {
	stdinRead, stdinWrite := pipe(t)
	p, line := startTree(t, "parent-exits", stdinRead)
	stdinRead.Close()
	grandchild, err := strconv.Atoi(line)
	if err != nil {
		t.Fatal(line)
	}
	stdinWrite.Close()
	code, err := p.Wait()
	if err != nil || code != 3 {
		t.Fatalf("Wait = %d, %v, want 3", code, err)
	}
	if exit, _ := p.Exit(); exit.Stopped || exit.Signal != "" || exit.Code != 3 {
		t.Fatalf("exit: %+v", exit)
	}
	if !gone(grandchild) {
		t.Fatalf("grandchild %d outlived its parent's exit", grandchild)
	}
}

func TestUnixSupervisorDeathEndsGroup(t *testing.T) {
	cmd := exec.Command(self(t), helperArgs()...)
	cmd.Env = helperEnv("supervisor")
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		//unchecked: the supervisor is already killed by the test
		_ = cmd.Process.Kill()
		//unchecked: reaping the killed supervisor
		_ = cmd.Wait()
	})
	fields := strings.Fields(readLine(t, out))
	if len(fields) != 2 {
		t.Fatalf("supervisor said %q", fields)
	}
	program, _ := strconv.Atoi(fields[0])
	grandchild, _ := strconv.Atoi(fields[1])
	if err := unix.Kill(cmd.Process.Pid, unix.SIGKILL); err != nil {
		t.Fatal(err)
	}
	awaitGone(t, program, "program")
	awaitGone(t, grandchild, "grandchild")
}

func TestUnixContainsByStartTime(t *testing.T) {
	p, line := startTree(t, "parent", nil)
	grandchild := pidOf(t, line)
	if in, err := p.Contains(p.PID(), p.StartTime()); err != nil || !in {
		t.Fatalf("the program: %t %v", in, err)
	}
	if in, _ := p.Contains(p.PID(), p.StartTime().Add(time.Second)); in {
		t.Fatal("another start time counted as the program")
	}
	if in, err := p.Contains(grandchild, startTimeAt(t, grandchild)); err != nil || !in {
		t.Fatalf("the grandchild: %t %v", in, err)
	}
	if in, _ := p.Contains(p.keeper.Pid, startTimeAt(t, p.keeper.Pid)); in {
		t.Fatal("the keeper counted as a member")
	}

	// A sibling of the program that joins its group from outside.
	cmd := exec.Command(self(t), helperArgs()...)
	cmd.Env = helperEnv("sleeper")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pgid: p.group}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		//unchecked: the joiner is the test's own child, ended by PID
		_ = cmd.Process.Kill()
		//unchecked: reaping the test's own child
		_ = cmd.Wait()
	})
	if group, err := processGroup(cmd.Process.Pid); err != nil || group != p.group {
		t.Fatalf("the joiner's group %d, %v", group, err)
	}
	if in, _ := p.Contains(cmd.Process.Pid, startTimeAt(t, cmd.Process.Pid)); in {
		t.Fatal("a process that joined the group from outside counted as a member")
	}

	// A helper whose parent ended hangs under init.
	q, line := startTree(t, "orphaner", nil)
	orphan := pidOf(t, line)
	if in, _ := q.Contains(orphan, startTimeAt(t, orphan)); in {
		t.Fatal("a helper whose parent ended counted as a member")
	}

	// The program after its own setsid.
	r, line := startTree(t, "setsid-self", nil)
	if line != "left" {
		t.Fatal(line)
	}
	if in, err := r.Contains(r.PID(), r.StartTime()); err != nil || !in {
		t.Fatalf("the program after setsid: %t %v", in, err)
	}
}

// A parent younger than its child is a reused id: the walk answers false.
func TestUnixContainsRefusesYoungerParent(t *testing.T) {
	tree := treeIdentity{program: 10, group: 10, start: 100}
	table := map[int]procStat{
		10: {ppid: 1, group: 10, start: 100},
		20: {ppid: 10, group: 10, start: 300},
		30: {ppid: 20, group: 10, start: 400},
	}
	read := func(pid int) (procStat, error) {
		s, ok := table[pid]
		if !ok {
			return procStat{}, unix.ESRCH
		}
		return s, nil
	}
	any := func(int64) bool { return true }
	if !containsByDescent(read, tree, 30, any) {
		t.Fatal("a grandchild with older parents")
	}
	table[20] = procStat{ppid: 10, group: 10, start: 500}
	if containsByDescent(read, tree, 30, any) {
		t.Fatal("a younger parent counted")
	}
	table[20] = procStat{ppid: 10, group: 10, start: 300}
	table[10] = procStat{ppid: 1, group: 10, start: 101}
	if containsByDescent(read, tree, 30, any) {
		t.Fatal("a program id with another start counted")
	}
}

func pidOf(t *testing.T, line string) int {
	t.Helper()
	pid, err := strconv.Atoi(line)
	if err != nil {
		t.Fatal(line)
	}
	return pid
}

func startTimeAt(t *testing.T, pid int) time.Time {
	t.Helper()
	found, err := os.FindProcess(pid)
	if err != nil {
		t.Fatal(err)
	}
	return startTimeOf(t, found)
}

func startTimeOf(t *testing.T, p *os.Process) time.Time {
	t.Helper()
	instance, err := identity.ProcessInstance(p)
	if err != nil {
		t.Fatal(err)
	}
	return instance.StartTime
}

func TestUnixUnsupportedOptionsNamed(t *testing.T) {
	called := false
	beforeProgramStart = func(*os.Process) { called = true }
	t.Cleanup(func() { beforeProgramStart = nil })
	exe := self(t)
	for name, o := range map[string]Options{
		"ProcessMemoryLimit": {ProcessMemoryLimit: 1 << 30},
		"WindowsCmdLine":     {WindowsCmdLine: "x"},
		"Container":          {Container: "S-1-15-2-1"},
		"AppCapability":      {AppCapability: "app"},
		"AllowBreakaway":     {AllowBreakaway: true},
		"HoldJob":            {HoldJob: true},
		"BeforeRun":          {BeforeRun: func(uintptr) error { return nil }},
		"InheritConsole":     {InheritConsole: true},
	} {
		o.Executable = exe
		p, err := Start(t.Context(), o)
		if p != nil || !errors.Is(err, ErrUnsupported) || !strings.Contains(err.Error(), "Options."+name+" on ") {
			t.Errorf("%s: %v", name, err)
		}
	}
	if called {
		t.Fatal("a refused option started a keeper")
	}
}

func TestUnixInheritSameNumber(t *testing.T) {
	r, w := pipe(t)
	defer r.Close()
	const number = 20
	if err := unix.Dup2(int(w.Fd()), number); err != nil {
		t.Fatal(err)
	}
	w.Close()
	p, err := Start(t.Context(), Options{Executable: self(t), Args: helperArgs(),
		Env: helperEnv("inherit", "OA_SUPERVISION_INHERIT_FD="+strconv.Itoa(number)), Inherit: []uintptr{number}})
	unix.Close(number)
	if err != nil {
		t.Fatal(err)
	}
	if code, err := p.Wait(); err != nil || code != 0 {
		t.Fatalf("Wait = %d, %v", code, err)
	}
	got, err := io.ReadAll(r)
	if err != nil || string(got) != "same number" {
		t.Fatalf("read %q, %v", got, err)
	}
	for _, fd := range []uintptr{0, 1, 2} {
		if _, err := Start(t.Context(), Options{Executable: self(t), Inherit: []uintptr{fd}}); !errors.Is(err, ErrInherit) {
			t.Errorf("descriptor %d: %v", fd, err)
		}
	}
}

func TestUnixKeeperGoneBeforeProgramRefuses(t *testing.T) {
	marker := t.TempDir() + "/ran"
	beforeProgramStart = func(keeper *os.Process) {
		if err := keeper.Signal(unix.SIGKILL); err != nil {
			t.Error(err)
		}
		if err := observeExit(keeper); err != nil {
			t.Error(err)
		}
	}
	t.Cleanup(func() { beforeProgramStart = nil })
	p, err := Start(t.Context(), Options{Executable: self(t), Args: helperArgs(),
		Env: helperEnv("marker", "OA_SUPERVISION_MARKER="+marker)})
	if p != nil || !errors.Is(err, errKeeperEnded) {
		t.Fatalf("Start = %v, %v", p, err)
	}
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the program ran: %v", err)
	}
}
