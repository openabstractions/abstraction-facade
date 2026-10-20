package supervision

import (
	"context"
	"fmt"
	"sync"
	"time"

	"golang.org/x/sys/windows"
)

// RetainedProcess owns the launcher observation and the handle of an
// independent job that can outlive its launching program.
type RetainedProcess struct {
	pid     int
	started time.Time
	job     windows.Handle
	closed  sync.Once
	done    chan struct{}
	code    int
	err     error
}

// StartRetained uses the same atomic job assignment and handle inheritance as
// Start. Its independent job survives Release and launcher exit. The context
// bounds creation. The process's own shutdown path controls its lifetime.
func StartRetained(ctx context.Context, options Options) (*RetainedProcess, error) {
	process, err := startProcess(ctx, options, true)
	if err != nil {
		return nil, err
	}
	retained := &RetainedProcess{pid: process.id, started: process.started, job: process.job, done: make(chan struct{})}
	go func() {
		defer close(retained.done)
		defer windows.CloseHandle(process.handle)
		event, err := windows.WaitForSingleObject(process.handle, windows.INFINITE)
		if err != nil {
			retained.err = err
			return
		}
		if event != windows.WAIT_OBJECT_0 {
			retained.err = fmt.Errorf("supervision: retained launcher wait returned 0x%x", event)
			return
		}
		var code uint32
		retained.err = windows.GetExitCodeProcess(process.handle, &code)
		retained.code = int(code)
	}()
	return retained, nil
}

func (p *RetainedProcess) PID() int           { return p.pid }
func (p *RetainedProcess) Started() time.Time { return p.started }

// Wait reports the launcher's exit. Its descendants' lifetime is independent.
func (p *RetainedProcess) Wait() (int, error) {
	<-p.done
	return p.code, p.err
}

// Release closes the caller's job handle while its members keep running.
func (p *RetainedProcess) Release() {
	p.closed.Do(func() { _ = windows.CloseHandle(p.job) })
}
