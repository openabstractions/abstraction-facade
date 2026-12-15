package supervision

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The breakaway tests (FAC-P5) run this test binary as their own helper
// processes. OA_SUPERVISION_BREAKAWAY selects the helper's part, and
// TestBreakawayHelperProcess is the entry point each helper runs:
//
//	try    start a sleeping grandchild with CREATE_BREAKAWAY_FROM_JOB and
//	       write "pid=<n> err=<errno>" (pid 0 when the start failed) to the
//	       file OA_SUPERVISION_BREAKAWAY_RESULT names, then sleep until stopped
//	nested start a "try" helper through Start with default Options (a
//	       provider inside this helper's job), then sleep until stopped
//	sleep  sleep until stopped
//
// The tests read the line from that file. It travels by name, since a
// helper's own standard handles do not pass into a nested Start's handle list.
const (
	breakawayHelperEnv = "OA_SUPERVISION_BREAKAWAY"
	breakawayResultEnv = "OA_SUPERVISION_BREAKAWAY_RESULT"
)

func breakawayReport(line string) {
	_ = os.WriteFile(os.Getenv(breakawayResultEnv), []byte(line+"\n"), 0o600)
}

func TestBreakawayHelperProcess(t *testing.T) {
	switch os.Getenv(breakawayHelperEnv) {
	case "":
		return
	case "sleep":
		if err := os.WriteFile(os.Getenv(breakawayResultEnv)+".ready", []byte("ready\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	case "try":
		self, _ := os.Executable()
		child := exec.Command(self, "-test.run=^TestBreakawayHelperProcess$")
		child.Env = breakawayEnv("sleep")
		child.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_BREAKAWAY_FROM_JOB}
		pid, code := 0, 0
		if err := child.Start(); err != nil {
			var errno syscall.Errno
			if !errors.As(err, &errno) {
				errno = 1
			}
			code = int(errno)
		} else {
			pid = child.Process.Pid
		}
		breakawayReport(fmt.Sprintf("pid=%d err=%d", pid, code))
	case "retained":
		self, _ := os.Executable()
		child, err := StartRetained(context.Background(), Options{Executable: self, Args: []string{"-test.run=^TestBreakawayHelperProcess$"},
			Env: breakawayEnv("sleep")})
		if err != nil {
			var errno syscall.Errno
			if !errors.As(err, &errno) {
				errno = 1
			}
			breakawayReport(fmt.Sprintf("pid=0 err=%d", int(errno)))
		} else {
			breakawayReport(fmt.Sprintf("pid=%d err=0", child.PID()))
			child.Release()
		}
	case "nested":
		self, _ := os.Executable()
		if _, err := Start(context.Background(), Options{Executable: self, Args: []string{"-test.run=^TestBreakawayHelperProcess$"},
			Env: breakawayEnv("try"), ForceTimeout: 3 * time.Second}); err != nil {
			breakawayReport(fmt.Sprintf("pid=0 err=-1 %v", err))
		}
	}
	for {
		time.Sleep(time.Hour)
	}
}

// breakawayResult starts the helper part under Start with allow and reads
// its "pid=<n> err=<errno>" line. The tree is stopped when the test ends.
func breakawayResult(t *testing.T, part string, allow bool) (*Process, int, syscall.Errno, string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	result := filepath.Join(t.TempDir(), "result.txt")
	p, err := Start(context.Background(), Options{Executable: exe, Args: []string{"-test.run=^TestBreakawayHelperProcess$"},
		Env: append(os.Environ(), breakawayHelperEnv+"="+part, breakawayResultEnv+"="+result), ForceTimeout: 3 * time.Second, AllowBreakaway: allow})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Stop(); p.Wait() })
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		data, _ := os.ReadFile(result)
		line, _, complete := strings.Cut(string(data), "\n")
		if !complete {
			continue
		}
		var pid, code int
		if _, err := fmt.Sscanf(line, "pid=%d err=%d", &pid, &code); err != nil {
			t.Fatalf("helper line %q: %v", line, err)
		}
		if code < 0 {
			t.Fatalf("the helper could not start its part: %s", line)
		}
		return p, pid, syscall.Errno(code), result
	}
	t.Fatal("the helper printed no result")
	return nil, 0, 0, ""
}

// requireBreakawayHere skips when a job above this test process refuses
// breakaway: then no job this package creates can grant it.
func requireBreakawayHere(t *testing.T) {
	t.Helper()
	cmd := exec.Command(filepath.Join(os.Getenv("SystemRoot"), "System32", "whoami.exe"))
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_BREAKAWAY_FROM_JOB | windows.CREATE_SUSPENDED}
	if err := cmd.Start(); err != nil {
		t.Skipf("this test process cannot break away from its own job: %v", err)
	}
	cmd.Process.Kill()
	cmd.Wait()
}

var isProcessInJobTest = windows.NewLazySystemDLL("kernel32.dll").NewProc("IsProcessInJob")

func breakawayGrandchild(t *testing.T, pid int) windows.Handle {
	t.Helper()
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE|windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		t.Fatalf("open grandchild %d: %v", pid, err)
	}
	t.Cleanup(func() { windows.TerminateProcess(h, 1); windows.CloseHandle(h) })
	return h
}

// FAC-P5: with AllowBreakaway a member's start that asks for breakaway
// leaves the job and survives the tree's Stop.
func TestAllowBreakawayLetsAnAskingChildLeaveAndOutliveTheTree(t *testing.T) {
	requireBreakawayHere(t)
	p, pid, code, result := breakawayResult(t, "try", true)
	if pid == 0 {
		t.Fatalf("an allowing job refused the breakaway start: errno %d", code)
	}
	h := breakawayGrandchild(t, pid)
	// CreateProcess returns before DLL initialization. Verify the grandchild
	// is running its helper before stopping the supervised parent.
	for deadline := time.Now().Add(10 * time.Second); ; {
		ready, _ := os.ReadFile(result + ".ready")
		if string(ready) == "ready\n" {
			break
		}
		event, err := windows.WaitForSingleObject(h, 20)
		if event != uint32(windows.WAIT_TIMEOUT) || err != nil || time.Now().After(deadline) {
			var exit uint32
			readErr := windows.GetExitCodeProcess(h, &exit)
			t.Fatalf("the grandchild did not become ready: event %#x %v, exit %#x %v", event, err, exit, readErr)
		}
	}
	var inJob uint32
	if r, _, err := isProcessInJobTest.Call(uintptr(h), uintptr(p.job), uintptr(unsafe.Pointer(&inJob))); r == 0 || inJob != 0 {
		t.Fatalf("the grandchild is in the tree's job: %v %v", inJob, err)
	}
	if err := p.Stop(); err != nil {
		t.Fatal(err)
	}
	p.Wait()
	if event, err := windows.WaitForSingleObject(h, 500); err != nil || event != uint32(windows.WAIT_TIMEOUT) {
		var exit uint32
		readErr := windows.GetExitCodeProcess(h, &exit)
		t.Fatalf("the grandchild ended with the tree: event %#x %v, exit %#x %v", event, err, exit, readErr)
	}
}

// FAC-P5: by default the same start is refused with access denied.
func TestDefaultJobRefusesBreakaway(t *testing.T) {
	requireBreakawayHere(t)
	_, pid, code, _ := breakawayResult(t, "try", false)
	if pid != 0 || code != windows.ERROR_ACCESS_DENIED {
		if pid != 0 {
			breakawayGrandchild(t, pid)
		}
		t.Fatalf("a default job let a child break away: pid %d errno %d", pid, code)
	}
}

// FAC-P5: a provider supervised inside an allowing job keeps the default and
// cannot leave its own nested job.
func TestProviderInsideAnAllowingJobCannotBreakAway(t *testing.T) {
	requireBreakawayHere(t)
	_, pid, code, _ := breakawayResult(t, "nested", true)
	if pid != 0 || code != windows.ERROR_ACCESS_DENIED {
		if pid != 0 {
			breakawayGrandchild(t, pid)
		}
		t.Fatalf("a provider broke away from its nested job: pid %d errno %d", pid, code)
	}
}

// A contained start never allows breakaway.
func TestContainedStartRefusesAllowBreakaway(t *testing.T) {
	_, err := Start(context.Background(), Options{Executable: `C:\Windows\System32\whoami.exe`, Container: "S-1-15-2-1-2-3-4-5-6-7", AllowBreakaway: true, ForceTimeout: time.Second})
	if !errors.Is(err, ErrContainer) {
		t.Fatalf("a contained start with AllowBreakaway: %v", err)
	}
}

// breakawayEnv is this process's environment with the helper part set to
// part. A repeated name in a Windows environment block makes CreateProcess
// with an extended startup refuse the start (ERROR_NOT_SUPPORTED).
func breakawayEnv(part string) []string {
	env := slices.DeleteFunc(os.Environ(), func(kv string) bool { return strings.HasPrefix(kv, breakawayHelperEnv+"=") })
	return append(env, breakawayHelperEnv+"="+part)
}

// A program in a job that refuses breakaway, as an owned application launch
// is, starts a retained child in a job nested under its own. The child stays
// a member of the caller's job, and the caller's stop ends it.
func TestRetainedStartInsideARefusingJobNests(t *testing.T) {
	p, pid, code, _ := breakawayResult(t, "retained", false)
	if pid == 0 || code != 0 {
		t.Fatalf("a retained start inside a refusing job failed: errno %d", code)
	}
	h := breakawayGrandchild(t, pid)
	var inJob int32
	if r, _, err := isProcessInJobTest.Call(uintptr(h), uintptr(p.job), uintptr(unsafe.Pointer(&inJob))); r == 0 || inJob == 0 {
		t.Fatalf("the retained child left the caller's job: %v", err)
	}
	if err := p.Stop(); err != nil {
		t.Fatal(err)
	}
	p.Wait()
	wait := uint32(windows.INFINITE)
	if deadline, ok := t.Deadline(); ok {
		wait = uint32(max(time.Until(deadline).Milliseconds(), 0))
	}
	if event, err := windows.WaitForSingleObject(h, wait); err != nil || event != windows.WAIT_OBJECT_0 {
		t.Fatalf("the retained child outlived the caller's stop: event %#x %v", event, err)
	}
}
