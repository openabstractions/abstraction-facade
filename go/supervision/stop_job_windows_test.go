package supervision

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// sleepHelper returns a command for this test binary's "sleep" helper and
// the file it writes once it runs.
func sleepHelper(t *testing.T) (string, []string, []string, string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	result := filepath.Join(t.TempDir(), "result")
	env := append(breakawayEnv("sleep"), breakawayResultEnv+"="+result)
	return self, []string{"-test.run=^TestBreakawayHelperProcess$"}, env, result + ".ready"
}

func waitReady(t *testing.T, ready string) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		if _, err := os.Stat(ready); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the helper did not start")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestStopJobEndsARecordedJob(t *testing.T) {
	self, args, env, ready := sleepHelper(t)
	var recorded uintptr
	p, err := Start(context.Background(), Options{Executable: self, Args: args, Env: env, ForceTimeout: 3 * time.Second,
		BeforeRun: func(job uintptr) error { recorded = job; return nil }})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Stop()
	defer windows.CloseHandle(windows.Handle(recorded))
	waitReady(t, ready)
	if err := StopJob(windows.CurrentProcess(), recorded); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { p.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("the job's process still runs after StopJob")
	}
}

func TestStopJobRefusesABreakawayJob(t *testing.T) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(job)
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_BREAKAWAY_OK
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		t.Fatal(err)
	}
	self, args, env, ready := sleepHelper(t)
	cmd := exec.Command(self, args...)
	cmd.Env = env
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	process, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, uint32(cmd.Process.Pid))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(process)
	if err := windows.AssignProcessToJobObject(job, process); err != nil {
		t.Fatal(err)
	}
	waitReady(t, ready)
	if err := StopJob(windows.CurrentProcess(), uintptr(job)); err == nil {
		t.Fatal("StopJob ended a job that lets members break away")
	}
	if event, _ := windows.WaitForSingleObject(process, 500); event != uint32(windows.WAIT_TIMEOUT) {
		t.Fatal("the breakaway job's process ended after a refused StopJob")
	}
}

func TestStopJobInvalidValue(t *testing.T) {
	if err := StopJob(windows.CurrentProcess(), 0); err == nil {
		t.Fatal("StopJob accepted the value 0")
	}
	if err := StopJob(windows.CurrentProcess(), 0xFFFC); err == nil {
		t.Fatal("StopJob accepted a value no handle holds")
	}
}
