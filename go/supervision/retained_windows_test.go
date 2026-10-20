package supervision

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// FAC-P5: RetainedProcess.WaitTree waits on the job until it holds no
// process. A job whose process still runs keeps it waiting until its
// context ends; once the job's processes are stopped, the wait returns.
// The wait is read on a job Start made, since a retained start needs a
// test process that may break away from its own job.
func TestAJobWaitEndsWhenTheJobHoldsNoProcess(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	result := filepath.Join(t.TempDir(), "result")
	t.Setenv(breakawayResultEnv, result)
	p, err := Start(t.Context(), Options{Executable: self, Args: []string{"-test.run=^TestBreakawayHelperProcess$"},
		Env: breakawayEnv("sleep"), ForceTimeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Wait()
	defer p.Stop()
	running, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond) // product wait: a job that still holds its process keeps the wait until its context ends.
	defer cancel()
	if err := waitJobEmpty(running, p.job); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a running job's wait returned %v", err)
	}
	if err := p.Stop(); err != nil {
		t.Fatal(err)
	}
	if err := waitJobEmpty(t.Context(), p.job); err != nil {
		t.Fatalf("a stopped job's wait returned %v", err)
	}
}
