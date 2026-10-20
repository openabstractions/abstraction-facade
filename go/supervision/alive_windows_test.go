package supervision

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const aliveFixtureResult = "OA_SUPERVISION_ALIVE_RESULT"

func TestProcessAliveHelperProcess(t *testing.T) {
	result := os.Getenv(aliveFixtureResult)
	if result == "" {
		return
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	child := exec.Command(self, "-test.run=^TestBreakawayHelperProcess$")
	child.Env = append(breakawayEnv("sleep"), breakawayResultEnv+"="+result)
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	if err := child.Process.Release(); err != nil {
		t.Fatal(err)
	}
	var release [1]byte
	if _, err := io.ReadFull(os.Stdin, release[:]); err != nil {
		t.Fatal(err)
	}
	// This real exit code can also appear in GetExitCodeProcess while a
	// process is running. The signal distinguishes the two cases.
	os.Exit(259)
}

func TestProcessAliveBeforeJoinedExit(t *testing.T) {
	const fixtureBudget = 30 * time.Second
	ctx, cancel := context.WithTimeout(t.Context(), fixtureBudget)
	defer cancel()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	result := filepath.Join(t.TempDir(), "child")
	in, release, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	defer release.Close()
	p, err := Start(ctx, Options{Executable: self, Args: []string{"-test.run=^TestProcessAliveHelperProcess$"},
		Env: append(os.Environ(), aliveFixtureResult+"="+result), Stdin: in, ForceTimeout: fixtureBudget})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Stop(); p.Wait() })
	waitReady(t, result+".ready")

	checkAlive := func(want bool) {
		t.Helper()
		checked := make(chan error, 1)
		go func() {
			alive, err := p.Alive()
			if err != nil || alive != want {
				checked <- fmt.Errorf("Alive = %t, %v, want %t", alive, err, want)
				return
			}
			checked <- nil
		}()
		select {
		case err := <-checked:
			if err != nil {
				t.Fatal(err)
			}
		case <-ctx.Done():
			t.Fatal("Alive waited for the job lock")
		}
	}

	checkedThroughClose := make(chan error, 1)
	func() {
		// Stop and Wait's descendant cleanup share this lock. Holding it
		// keeps the real descendant running after the root signals.
		p.mu.Lock()
		defer p.mu.Unlock()
		checkAlive(true)
		go p.Wait()
		if _, err := release.Write([]byte{1}); err != nil {
			t.Fatal(err)
		}
		status, err := windows.WaitForSingleObject(p.handle, uint32(fixtureBudget.Milliseconds()))
		if err != nil || status != windows.WAIT_OBJECT_0 {
			t.Fatalf("root signal = %#x, %v", status, err)
		}
		var accounting jobAccounting
		if err := queryJob(p.job, windows.JobObjectBasicAccountingInformation, unsafe.Pointer(&accounting), uint32(unsafe.Sizeof(accounting))); err != nil || accounting.ActiveProcesses == 0 {
			t.Fatalf("the fixture descendant did not remain live: %d, %v", accounting.ActiveProcesses, err)
		}
		if _, known := p.Exit(); known {
			t.Fatal("Wait reported a joined exit before descendant cleanup")
		}
		checkAlive(false)
		go func() {
			for {
				if alive, err := p.Alive(); alive || err != nil {
					checkedThroughClose <- fmt.Errorf("Alive after signal = %t, %v", alive, err)
					return
				}
				select {
				case <-p.waitDone:
					checkedThroughClose <- nil
					return
				default:
					runtime.Gosched()
				}
			}
		}()
	}()

	select {
	case err := <-checkedThroughClose:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("the fixture job did not finish")
	}
	if code, err := p.Wait(); code != 259 || err != nil {
		t.Fatalf("Wait = %d, %v, want exit code 259", code, err)
	}
	if exit, known := p.Exit(); !known || exit.Code != 259 {
		t.Fatalf("Exit = %+v, %t", exit, known)
	}
	checkAlive(false)
}

func TestProcessAliveRefusesInvalidHandle(t *testing.T) {
	var p Process
	if alive, err := p.Alive(); alive || !errors.Is(err, windows.ERROR_INVALID_HANDLE) {
		t.Fatalf("Alive with an invalid handle = %t, %v", alive, err)
	}
}
