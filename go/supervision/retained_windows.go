package supervision

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// RetainedProcess owns the launcher observation and the handle of an
// independent job that can outlive its launching program.
type RetainedProcess struct {
	childJob uintptr
	pid      int
	started  time.Time
	// mu guards job, which Release closes; Stop and WaitTree use it until
	// then. stopped holds the processes Stop ended, until Release.
	mu       sync.Mutex
	job      windows.Handle
	stopped  []windows.Handle
	released bool
	done     chan struct{}
	code     int
	err      error
}

// StartRetained uses the same atomic job assignment and handle inheritance as
// Start. Its independent job survives Release and launcher exit. The process
// leaves the caller's job when the jobs around the caller allow breakaway;
// otherwise its job nests under the caller's, whose kill-on-close, limits
// and stop still reach the process. AllowBreakaway lets the retained job's
// members start retained processes that leave it in turn. The context bounds
// creation. The process's own shutdown path controls its lifetime.
func StartRetained(ctx context.Context, options Options) (*RetainedProcess, error) {
	process, err := startProcess(ctx, options, true)
	if err != nil {
		return nil, err
	}
	retained := &RetainedProcess{childJob: process.heldJob, pid: process.id, started: process.started, job: process.job, done: make(chan struct{})}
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

// QueryJob is a handle to the retained job with JOB_OBJECT_QUERY access
// alone, as Options.BeforeRun receives one. The caller closes it.
func (p *RetainedProcess) QueryJob() (uintptr, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.released {
		return 0, errRetainedReleased
	}
	var query windows.Handle
	if err := windows.DuplicateHandle(windows.CurrentProcess(), p.job, windows.CurrentProcess(), &query, jobObjectQuery, false, 0); err != nil {
		return 0, err
	}
	return uintptr(query), nil
}

// HeldJob is the value of the job handle the first process holds with
// HoldJob, 0 without it. It names a handle in that process, never in the
// caller.
func (p *RetainedProcess) HeldJob() uintptr { return p.childJob }

// OpenHeldJob duplicates the job handle value that process pid, started at
// started, holds (Options.HoldJob) with JOB_OBJECT_QUERY access alone, and
// proves pid a member of that job. A reused process id, another object or
// another job is refused. The caller closes the returned handle.
func OpenHeldJob(pid int, started time.Time, value uintptr) (uintptr, error) {
	if pid <= 0 || value == 0 {
		return 0, errors.New("supervision: no held job")
	}
	process, err := windows.OpenProcess(windows.PROCESS_DUP_HANDLE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(process)
	var creation, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(process, &creation, &exited, &kernel, &user); err != nil {
		return 0, err
	}
	if !time.Unix(0, creation.Nanoseconds()).Equal(started) {
		return 0, errors.New("supervision: the process id names another process")
	}
	var job windows.Handle
	if err := windows.DuplicateHandle(process, windows.Handle(value), windows.CurrentProcess(), &job, jobObjectQuery, false, 0); err != nil {
		return 0, err
	}
	var in int32
	if r, _, _ := isProcessInJobProc.Call(uintptr(process), uintptr(job), uintptr(unsafe.Pointer(&in))); r == 0 || in == 0 {
		windows.CloseHandle(job)
		return 0, errors.New("supervision: the held handle is no job of the process")
	}
	return uintptr(job), nil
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
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.released {
		p.released = true
		//unchecked: the handle is this value's own; a failed close leaves nothing to undo
		_ = windows.CloseHandle(p.job)
		for _, h := range p.stopped {
			//unchecked: as above
			_ = windows.CloseHandle(h)
		}
		p.stopped = nil
	}
}

// errRetainedReleased refuses Stop and WaitTree after Release.
var errRetainedReleased = errors.New("supervision: the retained job was released")

// heldJob duplicates the job handle and the handles of the processes Stop
// ended under the lock, so a Release meanwhile leaves the caller's copies
// open.
func (p *RetainedProcess) heldJob() (windows.Handle, []windows.Handle, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.released {
		return 0, nil, errRetainedReleased
	}
	var job windows.Handle
	if err := windows.DuplicateHandle(windows.CurrentProcess(), p.job, windows.CurrentProcess(), &job, 0, false, windows.DUPLICATE_SAME_ACCESS); err != nil {
		return 0, nil, err
	}
	stopped := make([]windows.Handle, 0, len(p.stopped))
	for _, h := range p.stopped {
		var copied windows.Handle
		if err := windows.DuplicateHandle(windows.CurrentProcess(), h, windows.CurrentProcess(), &copied, 0, false, windows.DUPLICATE_SAME_ACCESS); err != nil {
			closeHandles(append(stopped, job))
			return 0, nil, err
		}
		stopped = append(stopped, copied)
	}
	return job, stopped, nil
}

func closeHandles(handles []windows.Handle) {
	for _, h := range handles {
		//unchecked: each handle is the caller's own copy
		_ = windows.CloseHandle(h)
	}
}

// Stop terminates every process of the retained job through the job handle:
// the launcher and every descendant, none of which can have left the job
// (FAC-P5). The job's count drops before a terminated process has exited, so
// Stop keeps the members it ended for WaitTree to wait on.
func (p *RetainedProcess) Stop() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.released {
		return errRetainedReleased
	}
	// A member list that cannot be read still stops the job; WaitTree then
	// reads the job's count alone.
	//unchecked: the error leaves members empty
	members, _ := jobMembers(p.job)
	if err := windows.TerminateJobObject(p.job, stopCode); err != nil {
		closeHandles(members)
		return err
	}
	p.stopped = append(p.stopped, members...)
	return nil
}

// WaitTree returns once the retained job holds no process, the launcher and
// its descendants alike, and every process Stop ended has exited, or with
// ctx's error. It waits on the members' own process handles and reads the
// job's count after each exit.
func (p *RetainedProcess) WaitTree(ctx context.Context) error {
	job, stopped, err := p.heldJob()
	if err != nil {
		return err
	}
	defer closeHandles(append(stopped, job))
	if err := waitJobEmpty(ctx, job); err != nil {
		return err
	}
	return waitExited(ctx, stopped)
}

// jobMembers opens the processes job holds, at most one wait's worth.
func jobMembers(job windows.Handle) ([]windows.Handle, error) {
	// One wait holds at most MAXIMUM_WAIT_OBJECTS handles, one of them the
	// caller's cancel event.
	capacity := 63
	data := make([]uintptr, capacity+2)
	err := queryJob(job, windows.JobObjectBasicProcessIdList, unsafe.Pointer(&data[0]), uint32(8+capacity*int(unsafe.Sizeof(uintptr(0)))))
	if err != nil && !errors.Is(err, windows.ERROR_MORE_DATA) {
		return nil, err
	}
	counts := (*[2]uint32)(unsafe.Pointer(&data[0]))
	var members []windows.Handle
	for _, id := range unsafe.Slice((*uintptr)(unsafe.Add(unsafe.Pointer(&data[0]), 8)), int(min(counts[1], uint32(capacity)))) {
		// A process whose id another took meanwhile is no member.
		h, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(id))
		if err != nil {
			continue
		}
		var in uint32
		if r, _, _ := isProcessInJobProc.Call(uintptr(h), uintptr(job), uintptr(unsafe.Pointer(&in))); r == 0 || in == 0 {
			windows.CloseHandle(h)
			continue
		}
		members = append(members, h)
	}
	return members, nil
}

// waitExited returns once every process of handles has exited, or with
// ctx's error.
func waitExited(ctx context.Context, handles []windows.Handle) error {
	if len(handles) == 0 {
		return nil
	}
	cancelled, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(cancelled)
	//unchecked: SetEvent on an event this call owns until it returns
	stop := context.AfterFunc(ctx, func() { _ = windows.SetEvent(cancelled) })
	defer stop()
	for _, h := range handles {
		event, err := windows.WaitForMultipleObjects([]windows.Handle{cancelled, h}, false, windows.INFINITE)
		if err != nil {
			return err
		}
		if event == windows.WAIT_OBJECT_0 {
			return ctx.Err()
		}
	}
	return nil
}

// waitJobEmpty returns once job holds no process, or with ctx's error.
func waitJobEmpty(ctx context.Context, job windows.Handle) error {
	cancelled, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(cancelled)
	//unchecked: SetEvent on an event this call owns until it returns
	stop := context.AfterFunc(ctx, func() { _ = windows.SetEvent(cancelled) })
	defer stop()
	for {
		var accounting jobAccounting
		if err := queryJob(job, windows.JobObjectBasicAccountingInformation, unsafe.Pointer(&accounting), uint32(unsafe.Sizeof(accounting))); err != nil {
			return err
		}
		if accounting.ActiveProcesses == 0 {
			return nil
		}
		// Any member's exit reads the count again.
		members, err := jobMembers(job)
		if err != nil {
			return err
		}
		handles := append([]windows.Handle{cancelled}, members...)
		timeout := uint32(windows.INFINITE)
		if len(handles) == 1 {
			// Every member was already gone or could not be opened: read
			// the count again shortly.
			timeout = 10
		}
		event, err := windows.WaitForMultipleObjects(handles, false, timeout)
		for _, h := range handles[1:] {
			windows.CloseHandle(h)
		}
		if err != nil {
			return err
		}
		if event == windows.WAIT_OBJECT_0 {
			return ctx.Err()
		}
	}
}
