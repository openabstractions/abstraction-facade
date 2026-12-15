package supervision

import (
	"context"
	"errors"
	"fmt"
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
	"unsafe"

	identity "github.com/openabstractions/abstraction-identity"
)

// PROC_THREAD_ATTRIBUTE_JOB_LIST is documented for Windows10/Server2016 onward.
// x/sys does not currently name it. Assignment is part of CreateProcess, before
// user code executes; unsupported hosts fail without a suspended-child fallback.
const attributeJobList = 0x0002000d

// PROC_THREAD_ATTRIBUTE_SECURITY_CAPABILITIES (winbase.h) starts the child
// inside the AppContainer its SECURITY_CAPABILITIES names (FAC-P3).
const attributeSecurityCapabilities = 0x00020009

// preferSystem32Images is PROCESS_CREATION_MITIGATION_POLICY_IMAGE_LOAD_PREFER_SYSTEM32_ALWAYS_ON
// (winbase.h): the child resolves a DLL name in System32 before its own
// folder, so a DLL placed beside a contained program is never loaded in
// place of the system's.
const preferSystem32Images uint64 = 1 << 60

// imageLoadPolicy is the PROC_THREAD_ATTRIBUTE_MITIGATION_POLICY value a
// start passes, and whether it passes one: a contained start that sets
// PreferSystemImages prefers System32 images.
func imageLoadPolicy(o Options) (uint64, bool) {
	if o.Container == "" || !o.PreferSystemImages {
		return 0, false
	}
	return preferSystem32Images, true
}

// securityCapabilities is SECURITY_CAPABILITIES: the AppContainer's SID and
// its capabilities: Options.AppCapability's, or none.
type securityCapabilities struct {
	AppContainerSid *windows.SID
	Capabilities    *windows.SIDAndAttributes
	CapabilityCount uint32
	Reserved        uint32
}

// containerSID parses an AppContainer's SID: S-1-15-2 followed by seven
// sub-authorities. ALL APPLICATION PACKAGES (S-1-15-2-1) and ALL RESTRICTED
// APPLICATION PACKAGES (S-1-15-2-2) are groups, never a container.
func containerSID(s string, env []string) (*windows.SID, error) {
	sid, err := windows.StringToSid(s)
	if err != nil {
		return nil, fmt.Errorf("%w: %q is no SID: %v", ErrContainer, s, err)
	}
	// Judged on the canonical text, S-1-15-2 and seven numbers: the SID lives
	// outside Go's heap, where x/sys's accessors trip the race detector's
	// pointer checks.
	if parts := strings.Split(sid.String(), "-"); len(parts) != 11 || parts[2] != "15" || parts[3] != "2" {
		return nil, fmt.Errorf("%w: %s is not one AppContainer's SID", ErrContainer, s)
	}
	if !slices.ContainsFunc(env, func(item string) bool { return strings.HasPrefix(item, "LOCALAPPDATA=") }) {
		return nil, fmt.Errorf("%w: the environment names no LOCALAPPDATA, which a contained start needs", ErrContainer)
	}
	return sid, nil
}

var procDeriveCapabilitySids = windows.NewLazySystemDLL("kernelbase.dll").NewProc("DeriveCapabilitySidsFromName")

// AppCapabilitySID is the capability SID Windows derives from the name
// openabstractions.app.<app> (DeriveCapabilitySidsFromName): the one
// capability a box of app carries when its declaration carries the
// ancestor-attributes widening (Options.AppCapability), and the SID the
// per-machine install names on the system drive's root and the profiles
// folder (provider kit KIT-S7). Windows derives it from the name alone, so it
// is the same for every account and workspace.
func AppCapabilitySID(app string) (string, error) {
	if !validCapabilityApp(app) {
		return "", fmt.Errorf("%w: %q is no box app name", ErrContainer, app)
	}
	if err := procDeriveCapabilitySids.Find(); err != nil {
		return "", err
	}
	name, err := windows.UTF16PtrFromString(appCapabilityPrefix + app)
	if err != nil {
		return "", err
	}
	var groups, caps **windows.SID
	var groupCount, capCount uint32
	ok, _, callErr := procDeriveCapabilitySids.Call(uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&groups)), uintptr(unsafe.Pointer(&groupCount)),
		uintptr(unsafe.Pointer(&caps)), uintptr(unsafe.Pointer(&capCount)))
	if ok == 0 {
		return "", fmt.Errorf("supervision: DeriveCapabilitySidsFromName %s: %w", appCapabilityPrefix+app, callErr)
	}
	var got string
	if capCount == 1 {
		got = (*caps).String()
	}
	for _, list := range []struct {
		p **windows.SID
		n uint32
	}{{groups, groupCount}, {caps, capCount}} {
		for _, sid := range unsafe.Slice(list.p, list.n) {
			windows.LocalFree(windows.Handle(unsafe.Pointer(sid)))
		}
		windows.LocalFree(windows.Handle(unsafe.Pointer(list.p)))
	}
	if parts := strings.Split(got, "-"); len(parts) != 13 || !strings.HasPrefix(got, "S-1-15-3-1024-") {
		return "", fmt.Errorf("supervision: %s derives no capability SID (%d)", appCapabilityPrefix+app, capCount)
	}
	return got, nil
}

// appCapability is the SID Options.AppCapability names, or nil.
func appCapability(app, container string) (*windows.SID, error) {
	if app == "" {
		return nil, nil
	}
	if container == "" {
		return nil, fmt.Errorf("%w: an app capability needs a container", ErrContainer)
	}
	value, err := AppCapabilitySID(app)
	if err != nil {
		return nil, fmt.Errorf("%w: the capability of %s: %v", ErrContainer, app, err)
	}
	return windows.StringToSid(value)
}

var queryJobProc = windows.NewLazySystemDLL("kernel32.dll").NewProc("QueryInformationJobObject")
var setJobProc = windows.NewLazySystemDLL("kernel32.dll").NewProc("SetInformationJobObject")
var isProcessInJobProc = windows.NewLazySystemDLL("kernel32.dll").NewProc("IsProcessInJob")
var getHandleInformationProc = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetHandleInformation")
var getQueuedCompletionStatusProc = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetQueuedCompletionStatus")

// stopCode is the exit code Stop ends every process of the tree with:
// "OAST" in ASCII, outside the exception statuses (0xC0000000 and above)
// and outside the small codes programs exit with, so an engine that exits
// 1 by itself is never read as stopped.
const stopCode = 0x4F415354

// The job notifications this package reads from a job's completion port
// (winnt.h JOB_OBJECT_MSG_*). For each, the port's byte count is the
// message and the overlapped pointer carries a process id.
const (
	jobMsgActiveProcessZero   = 4
	jobMsgAbnormalExitProcess = 8
	jobMsgProcessMemoryLimit  = 9
	jobMsgJobMemoryLimit      = 10
)

// jobPortInformation is JOBOBJECT_ASSOCIATE_COMPLETION_PORT; x/sys names
// the class only.
type jobPortInformation struct {
	CompletionKey  uintptr
	CompletionPort windows.Handle
}

// jobMessage reads one notification from port within timeout. The
// overlapped value is a process id, never a pointer, so it is read into a
// uintptr rather than x/sys's **Overlapped, which the garbage collector
// would scan as a pointer.
func jobMessage(port windows.Handle, timeout uint32) (message uint32, pid uintptr, ok bool) {
	var key uintptr
	result, _, _ := getQueuedCompletionStatusProc.Call(uintptr(port), uintptr(unsafe.Pointer(&message)),
		uintptr(unsafe.Pointer(&key)), uintptr(unsafe.Pointer(&pid)), uintptr(timeout))
	return message, pid, result != 0
}

// handleFlags reads a handle's HANDLE_FLAG_* bits; x/sys names only the setter.
func handleFlags(h windows.Handle) (uint32, error) {
	var flags uint32
	result, _, err := getHandleInformationProc.Call(uintptr(h), uintptr(unsafe.Pointer(&flags)))
	if result == 0 {
		return 0, err
	}
	return flags, nil
}

// Keep the pointer typed until LazyProc.Call's uintptr-escape boundary. The
// x/sys uintptr buffer signature can leave a movable Go stack address exposed.
func queryJob(job windows.Handle, class int32, data unsafe.Pointer, size uint32) error {
	result, _, err := queryJobProc.Call(uintptr(job), uintptr(class), uintptr(data), uintptr(size), 0)
	if result == 0 {
		return err
	}
	return nil
}

func setJob(job windows.Handle, class int32, data unsafe.Pointer, size uint32) error {
	result, _, err := setJobProc.Call(uintptr(job), uintptr(class), uintptr(data), uintptr(size))
	if result == 0 {
		return err
	}
	return nil
}

type Process struct {
	handle, job windows.Handle
	// heldJob is the job handle's value in the process, 0 without HoldJob.
	heldJob uintptr
	// rootMu serializes a nonblocking liveness check with the root handle's
	// close. The job and its members have their own lock.
	rootMu              sync.Mutex
	rootClosed          bool
	container           string
	id                  int
	started             time.Time
	budget              time.Duration
	mu                  sync.Mutex
	waitOnce            sync.Once
	waitDone            chan struct{}
	exitCode            int
	waitErr             error
	closed              bool
	terminating         bool
	members             []windows.Handle
	terminationErr      error
	terminationDeadline time.Time
	stopAt              time.Time
	capturedTotal       uint32
	// port receives the job's notifications; zero when it could not be
	// associated. memoryLimit is the job's per-process limit.
	port        windows.Handle
	memoryLimit uint64
	// exit is what Wait observed of the ended tree; exitKnown is false
	// until Wait recorded it, known or not (FAC-P2).
	exit      Exit
	exitKnown bool
}

// Exit is what the supervisor observed once Wait has returned, and false
// before then. Every Wait records exactly one exit: when the parent's end
// could not be read, the record says so in Exit.Unknown (FAC-P2).
func (p *Process) Exit() (Exit, bool) {
	select {
	case <-p.waitDone:
	default:
		return Exit{}, false
	}
	return p.exit, p.exitKnown
}

func (p *Process) PID() int { return p.id }

// BindStarted binds the program through identity on Linux and macOS; a
// Windows caller binds the process handle it is given instead.
func (p *Process) BindStarted() (*identity.Binding, error) {
	return nil, fmt.Errorf("%w: BindStarted on windows", ErrUnsupported)
}
func (p *Process) StartTime() time.Time { return p.started }

// Alive reports whether the started process is still running. It checks
// the held handle without waiting for the process. It doesn't report
// whether the rest of the tree has ended.
func (p *Process) Alive() (bool, error) {
	p.rootMu.Lock()
	defer p.rootMu.Unlock()
	if p.rootClosed {
		return false, nil
	}
	return heldProcessAlive(p.handle)
}

func heldProcessAlive(handle windows.Handle) (bool, error) {
	status, err := windows.WaitForSingleObject(handle, 0)
	if err != nil {
		return false, err
	}
	switch status {
	case uint32(windows.WAIT_TIMEOUT):
		return true, nil
	case windows.WAIT_OBJECT_0:
		return false, nil
	default:
		return false, fmt.Errorf("supervision: process liveness wait returned 0x%x", status)
	}
}

// Contains verifies that the exact PID and creation-time identity is a member
// of this still-owned job. It does not infer ownership from a parent PID.
func (p *Process) Contains(pid int, started time.Time) (bool, error) {
	if pid <= 0 || started.IsZero() {
		return false, nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return false, errors.New("supervision: job already closed")
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return false, err
	}
	defer windows.CloseHandle(h)
	var creation, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(h, &creation, &exited, &kernel, &user); err != nil {
		return false, err
	}
	if !time.Unix(0, creation.Nanoseconds()).Equal(started) {
		return false, nil
	}
	var inJob uint32
	result, _, callErr := isProcessInJobProc.Call(uintptr(h), uintptr(p.job), uintptr(unsafe.Pointer(&inJob)))
	if result == 0 {
		return false, callErr
	}
	return inJob != 0, nil
}

// Lend duplicates h, a handle of this process, into the running child with
// exactly access, and returns the handle's value in the child (FAC-P4). The
// child's copy carries no more than access, whatever h itself may do, and is
// the child's to close; it ends with the child at the latest. The caller
// keeps h. A child whose tree has ended is refused.
func (p *Process) Lend(h uintptr, access uint32) (uintptr, error) {
	return p.LendTo(h, access, p.id)
}

// LendTo duplicates into one live member of this process's owned job. A
// launcher may create the engine that receives a protocol message; its PID
// is accepted only after the opened process handle proves job membership.
// The handle stays open through duplication, so PID reuse cannot redirect it.
func (p *Process) LendTo(h uintptr, access uint32, pid int) (uintptr, error) {
	if h == 0 || windows.Handle(h) == windows.InvalidHandle || access == 0 {
		return 0, errors.New("supervision: lend needs a handle and the access the child gets")
	}
	if pid <= 0 {
		return 0, errors.New("supervision: lend needs a process id")
	}
	// The lock keeps wait from closing the child's handle mid-duplication:
	// closeJob takes it before the handle is closed.
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return 0, errors.New("supervision: the child has ended")
	}
	process, err := windows.OpenProcess(windows.PROCESS_DUP_HANDLE|windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return 0, fmt.Errorf("supervision: open the engine process %d for lending: %w", pid, err)
	}
	defer windows.CloseHandle(process)
	var inJob uint32
	result, _, callErr := isProcessInJobProc.Call(uintptr(process), uintptr(p.job), uintptr(unsafe.Pointer(&inJob)))
	if result == 0 {
		return 0, fmt.Errorf("supervision: prove engine process %d is in the owned job: %w", pid, callErr)
	}
	if inJob == 0 {
		return 0, fmt.Errorf("supervision: process %d is outside the owned job", pid)
	}
	alive, err := heldProcessAlive(process)
	if err != nil {
		return 0, fmt.Errorf("supervision: check engine process %d: %w", pid, err)
	}
	if !alive {
		return 0, fmt.Errorf("supervision: engine process %d has ended", pid)
	}
	container, err := processContainerSID(process)
	if err != nil {
		return 0, fmt.Errorf("supervision: prove engine process %d's container: %w", pid, err)
	}
	if container != p.container {
		return 0, fmt.Errorf("supervision: process %d has another AppContainer identity", pid)
	}
	var target windows.Handle
	if err := windows.DuplicateHandle(windows.CurrentProcess(), windows.Handle(h), process, &target, access, false, 0); err != nil {
		return 0, fmt.Errorf("supervision: lend a handle to the child: %w", err)
	}
	return uintptr(target), nil
}

// processContainerSID reads the token of the same live process handle that
// LendTo uses for its job check and DuplicateHandle destination.
func processContainerSID(process windows.Handle) (string, error) {
	var token windows.Token
	if err := windows.OpenProcessToken(process, windows.TOKEN_QUERY, &token); err != nil {
		return "", err
	}
	defer token.Close()
	const tokenAppContainerSid = 31
	var size uint32
	_ = windows.GetTokenInformation(token, tokenAppContainerSid, nil, 0, &size)
	if size < uint32(unsafe.Sizeof(uintptr(0))) {
		return "", errors.New("the AppContainer token field is absent")
	}
	buf := make([]byte, size)
	if err := windows.GetTokenInformation(token, tokenAppContainerSid, &buf[0], size, &size); err != nil {
		return "", err
	}
	sid := *(**windows.SID)(unsafe.Pointer(&buf[0]))
	if sid == nil {
		return "", nil
	}
	return sid.String(), nil
}

func (p *Process) Stop() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil
	}
	if !p.terminating {
		p.terminating = true
		p.stopAt = time.Now()
		p.terminationDeadline = p.stopAt.Add(p.budget)
		members, err := p.memberHandles()
		p.members = members
		p.terminationErr = errors.Join(err, windows.TerminateJobObject(p.job, stopCode))
	}
	return p.terminationErr
}

// Capture waitable handles before requesting termination: the active-process
// count may reach zero before process objects become signaled.
func (p *Process) memberHandles() ([]windows.Handle, error) {
	var result []windows.Handle
	var before jobAccounting
	if err := queryJob(p.job, windows.JobObjectBasicAccountingInformation, unsafe.Pointer(&before), uint32(unsafe.Sizeof(before))); err != nil {
		return nil, err
	}
	p.capturedTotal = before.TotalProcesses
	for capacity := 16; capacity <= 1<<20; capacity *= 2 {
		if time.Now().After(p.terminationDeadline) {
			return result, errors.New("supervision: member observation deadline")
		}
		data := make([]uintptr, capacity+2)
		err := queryJob(p.job, windows.JobObjectBasicProcessIdList, unsafe.Pointer(&data[0]), uint32(8+capacity*int(unsafe.Sizeof(uintptr(0)))))
		if errors.Is(err, windows.ERROR_MORE_DATA) {
			continue
		}
		if err != nil {
			return nil, err
		}
		// A list that fits is whole: a longer one fails with ERROR_MORE_DATA.
		// The assigned count still includes a member that ended and is being
		// released, the signaled root among them, whose ID the list leaves
		// out.
		counts := (*[2]uint32)(unsafe.Pointer(&data[0]))
		count := counts[1]
		if count > uint32(capacity) || count > counts[0] {
			return nil, errors.New("supervision: job process list is incomplete")
		}
		ids := unsafe.Slice((*uintptr)(unsafe.Add(unsafe.Pointer(&data[0]), 8)), int(count))
		for _, id := range ids {
			if time.Now().After(p.terminationDeadline) {
				return result, errors.New("supervision: member observation deadline")
			}
			h, err := p.openMemberHandle(uint32(id))
			if err != nil {
				return result, err
			}
			if h != 0 {
				result = append(result, h)
			}
		}
		return result, nil
	}
	return nil, errors.New("supervision: job process list exceeds observation bound")
}

// Check the opened process itself before using its signal. A process ID from
// the list does not prove that the process opened under it still belongs to
// this job. A listed process that ended and was released before it was
// opened names no process any more: it answers no handle and no error.
func (p *Process) openMemberHandle(id uint32) (windows.Handle, error) {
	h, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, id)
	if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("supervision: open listed process %d: %w", id, err)
	}
	var inJob uint32
	ok, _, checkErr := isProcessInJobProc.Call(uintptr(h), uintptr(p.job), uintptr(unsafe.Pointer(&inJob)))
	if ok == 0 {
		windows.CloseHandle(h)
		return 0, fmt.Errorf("supervision: check listed process %d's job: %w", id, checkErr)
	}
	if inJob == 0 {
		status, err := windows.WaitForSingleObject(h, 0)
		if err != nil || status != windows.WAIT_OBJECT_0 {
			windows.CloseHandle(h)
			return 0, errors.Join(fmt.Errorf("supervision: listed process %d is outside the job and its exit is unconfirmed", id), err)
		}
	}
	return h, nil
}

func (p *Process) closeJob() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.closed {
		windows.CloseHandle(p.job)
		if p.port != 0 {
			windows.CloseHandle(p.port)
		}
		for _, h := range p.members {
			windows.CloseHandle(h)
		}
		p.closed = true
	}
}

// Native JOBOBJECT_BASIC_ACCOUNTING_INFORMATION has four LARGE_INTEGERs and
// four DWORDs. Querying ActiveProcesses observes descendant termination.
type jobAccounting struct {
	UserTime, KernelTime, UserPeriod, KernelPeriod                   int64
	PageFaults, TotalProcesses, ActiveProcesses, TerminatedProcesses uint32
}

// Wait returns only after the parent and all observed job members have exited.
// A nonzero exit code is returned separately from containment errors.
// Concurrent callers observe the same result.
func (p *Process) Wait() (int, error) {
	p.waitOnce.Do(func() {
		p.exitCode, p.waitErr = p.wait()
		close(p.waitDone)
	})
	<-p.waitDone
	return p.exitCode, p.waitErr
}

func (p *Process) wait() (int, error) {
	defer p.closeRoot()
	defer p.closeJob()
	code, exited, stopped, err := p.waitTree()
	if exited {
		p.observe(code, stopped)
	} else {
		// The parent's end could not be read: still one record, saying so.
		p.exit, p.exitKnown = Exit{Unknown: err.Error(), ProcessMemoryLimit: p.memoryLimit}, true
	}
	return int(code), err
}

func (p *Process) closeRoot() {
	p.rootMu.Lock()
	defer p.rootMu.Unlock()
	p.rootClosed = true
	//unchecked: Wait owns this handle's single close after observing the process
	_ = windows.CloseHandle(p.handle)
}

// stoppedBy decides whether Stop ended the parent: a stop was asked for, the
// parent ended with stopCode, and it ended no earlier than the stop. A
// parent with its own code was already exiting when the stop came.
func stoppedBy(code uint32, stopAsked bool, exitedAt, stopAt time.Time) bool {
	return stopAsked && code == stopCode && !exitedAt.Before(stopAt)
}

// observe records what the job saw of the ended tree (FAC-P2): the
// parent's run time from its process times, the job's memory peaks, and
// the job's notifications, read until the tree's last process is reported
// gone or a second passes. Without a port, a limit counts as hit when the
// peak came within 1/64 of it.
func (p *Process) observe(code uint32, stopped bool) {
	e := Exit{Code: code, ProcessMemoryLimit: p.memoryLimit}
	// Without the exit time, a stop asked for counts when the code is the
	// stop's own.
	exitedAt := p.stopAt
	var creation, exited, kernel, user windows.Filetime
	if windows.GetProcessTimes(p.handle, &creation, &exited, &kernel, &user) == nil {
		e.Runtime = time.Duration(exited.Nanoseconds() - creation.Nanoseconds())
		exitedAt = time.Unix(0, exited.Nanoseconds())
	}
	e.Stopped = stoppedBy(code, stopped, exitedAt, p.stopAt)
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	if queryJob(p.job, windows.JobObjectExtendedLimitInformation, unsafe.Pointer(&info), uint32(unsafe.Sizeof(info))) == nil {
		e.PeakProcessMemory, e.PeakJobMemory = uint64(info.PeakProcessMemoryUsed), uint64(info.PeakJobMemoryUsed)
	}
	switch {
	case p.port != 0:
		e.LimitEvidence = "job message"
		deadline := time.Now().Add(time.Second)
		for zero := false; ; {
			var wait uint32
			if remaining := time.Until(deadline); !zero && remaining > 0 {
				wait = uint32(remaining / time.Millisecond)
			}
			message, pid, ok := jobMessage(p.port, wait)
			if !ok {
				break
			}
			switch message {
			case jobMsgAbnormalExitProcess:
				e.AbnormalExits = append(e.AbnormalExits, int(pid))
			case jobMsgProcessMemoryLimit, jobMsgJobMemoryLimit:
				e.MemoryLimitHit = true
			case jobMsgActiveProcessZero:
				// Every earlier notification is already queued; read
				// what is left without waiting.
				zero = true
			}
		}
	case p.memoryLimit > 0:
		e.LimitEvidence = "peak"
		e.MemoryLimitHit = peakNearLimit(e.PeakProcessMemory, p.memoryLimit)
	}
	p.exit, p.exitKnown = e, true
}

// waitTree waits for the parent, then for every member of its tree; exited
// is true once the parent's exit code was read, and stopped when Stop came
// before the parent's exit.
func (p *Process) waitTree() (code uint32, exited, stopped bool, _ error) {
	status, err := windows.WaitForSingleObject(p.handle, windows.INFINITE)
	if err != nil {
		return 0, false, false, err
	}
	if status != windows.WAIT_OBJECT_0 {
		return 0, false, false, fmt.Errorf("supervision: root process wait returned 0x%x", status)
	}
	pid, err := windows.GetProcessId(p.handle)
	if err != nil {
		return 0, false, false, fmt.Errorf("supervision: read the signaled root identity: %w", err)
	}
	if pid == 0 || int(pid) != p.id {
		return 0, false, false, errors.New("supervision: signaled handle does not name the owned root process")
	}
	if err := windows.GetExitCodeProcess(p.handle, &code); err != nil {
		return 0, false, false, err
	}
	p.mu.Lock()
	stopped = p.terminating
	p.mu.Unlock()
	exited = true
	if err := p.Stop(); err != nil {
		return code, true, stopped, fmt.Errorf("supervision: terminate remaining descendants: %w", err)
	}
	deadline := p.terminationDeadline
	for {
		var accounting jobAccounting
		if err := queryJob(p.job, windows.JobObjectBasicAccountingInformation, unsafe.Pointer(&accounting), uint32(unsafe.Sizeof(accounting))); err != nil {
			return code, true, stopped, err
		}
		if accounting.TotalProcesses != p.capturedTotal {
			return code, true, stopped, fmt.Errorf("supervision: job membership changed during termination (%d -> %d); complete signaling unproven", p.capturedTotal, accounting.TotalProcesses)
		}
		if accounting.ActiveProcesses == 0 {
			break
		}
		if !time.Now().Before(deadline) {
			return code, true, stopped, fmt.Errorf("supervision: descendants remain after force deadline")
		}
		time.Sleep(5 * time.Millisecond)
	}
	return code, true, stopped, waitStoppedMembers(p.members, deadline)
}

// After the force deadline, an exact held signal can still confirm an exit
// without waiting further. An unsignaled member leaves the tree unconfirmed.
func waitStoppedMembers(members []windows.Handle, deadline time.Time) error {
	for _, member := range members {
		var ms uint32
		if remaining := time.Until(deadline); remaining > 0 {
			ms = uint32((remaining + time.Millisecond - 1) / time.Millisecond)
		}
		status, err := windows.WaitForSingleObject(member, ms)
		if err != nil {
			return err
		}
		if status != windows.WAIT_OBJECT_0 {
			if ms == 0 {
				return errors.New("supervision: process signals exceeded force deadline")
			}
			return errors.New("supervision: process termination not signaled within force deadline")
		}
	}
	return nil
}

// checkInherit refuses an Inherit list the handle list cannot carry as given:
// a zero or pseudo handle, one named twice, one that is not open in this
// process, and one not marked inheritable. Start never changes a caller's
// handle, so marking one inheritable is the caller's act (FAC-P1).
func checkInherit(inherit []uintptr) error {
	seen := make(map[uintptr]bool, len(inherit))
	for _, h := range inherit {
		if h == 0 || windows.Handle(h) == windows.InvalidHandle {
			return fmt.Errorf("%w: %#x is not a handle", ErrInherit, h)
		}
		if seen[h] {
			return fmt.Errorf("%w: %#x named twice", ErrInherit, h)
		}
		seen[h] = true
		flags, err := handleFlags(windows.Handle(h))
		if err != nil {
			return fmt.Errorf("%w: %#x: %w", ErrInherit, h, err)
		}
		if flags&windows.HANDLE_FLAG_INHERIT == 0 {
			return fmt.Errorf("%w: %#x is not inheritable", ErrInherit, h)
		}
	}
	return nil
}

func Start(ctx context.Context, o Options) (_ *Process, err error) {
	return startProcess(ctx, o, false)
}

func startProcess(ctx context.Context, o Options, retained bool) (_ *Process, err error) {
	if o.Image != nil {
		return nil, fmt.Errorf("%w: Options.Image on windows", ErrUnsupported)
	}
	if !filepath.IsAbs(o.Executable) || strings.IndexByte(o.Executable, 0) >= 0 {
		return nil, errors.New("supervision: executable must be an absolute path without NUL")
	}
	if o.WindowsCmdLine != "" && len(o.Args) != 0 {
		return nil, errors.New("supervision: Args and WindowsCmdLine are mutually exclusive")
	}
	if strings.IndexByte(o.WindowsCmdLine, 0) >= 0 {
		return nil, errors.New("supervision: NUL in Windows command line")
	}
	if o.DenyNetwork && o.Container == "" {
		return nil, fmt.Errorf("%w: on Windows the AppContainer is the network deny; the start names none", ErrNetworkDeny)
	}
	if !retained && o.HoldJob {
		return nil, errors.New("supervision: only a retained start holds its job")
	}
	if !retained && o.ForceTimeout <= 0 {
		return nil, errors.New("supervision: positive force timeout required")
	}
	if retained && (o.Container != "" || o.InheritConsole || o.BeforeRun != nil) {
		return nil, errors.New("supervision: retained start needs an independent hidden job")
	}
	if strings.IndexByte(o.Dir, 0) >= 0 {
		return nil, errors.New("supervision: invalid working directory")
	}
	if o.Dir != "" && !filepath.IsAbs(o.Dir) {
		return nil, errors.New("supervision: working directory must be absolute")
	}
	for _, arg := range o.Args {
		if strings.IndexByte(arg, 0) >= 0 {
			return nil, errors.New("supervision: NUL in argument")
		}
	}
	for _, env := range o.Env {
		if strings.IndexByte(env, 0) >= 0 {
			return nil, errors.New("supervision: NUL in environment")
		}
	}
	if err := checkInherit(o.Inherit); err != nil {
		return nil, err
	}
	var container *windows.SID
	capability, err := appCapability(o.AppCapability, o.Container)
	if err != nil {
		return nil, err
	}
	if o.Container != "" && o.AllowBreakaway {
		return nil, fmt.Errorf("%w: a contained start never allows breakaway", ErrContainer)
	}
	if o.BeforeRun != nil && o.AllowBreakaway {
		return nil, errors.New("supervision: a start that admits its job before it runs never allows breakaway")
	}
	if o.Container != "" {
		var err error
		if container, err = containerSID(o.Container, o.Env); err != nil {
			return nil, err
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var opened []*os.File
	defer func() {
		for _, f := range opened {
			f.Close()
		}
	}()
	standard := [3]*os.File{o.Stdin, o.Stdout, o.Stderr}
	for i, f := range standard {
		if f == nil {
			mode := os.O_RDONLY
			if i != 0 {
				mode = os.O_WRONLY
			}
			var openErr error
			f, openErr = os.OpenFile(os.DevNull, mode, 0)
			if openErr != nil {
				return nil, openErr
			}
			opened = append(opened, f)
			standard[i] = f
		}
		if _, statErr := f.Stat(); statErr != nil {
			return nil, fmt.Errorf("supervision: standard handle: %w", statErr)
		}
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, err
	}
	success := false
	defer func() {
		if !success {
			windows.CloseHandle(job)
		}
	}()
	limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	if !retained {
		limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	}
	if o.AllowBreakaway {
		// A member leaves only when it asks (FAC-P5); never silently.
		limits.BasicLimitInformation.LimitFlags |= windows.JOB_OBJECT_LIMIT_BREAKAWAY_OK
	}
	if o.ProcessMemoryLimit > 0 {
		limits.BasicLimitInformation.LimitFlags |= windows.JOB_OBJECT_LIMIT_PROCESS_MEMORY
		limits.ProcessMemoryLimit = uintptr(o.ProcessMemoryLimit)
	}
	if err = setJob(job, windows.JobObjectExtendedLimitInformation, unsafe.Pointer(&limits), uint32(unsafe.Sizeof(limits))); err != nil {
		return nil, err
	}
	// The job's notifications go to a port of its own before any process
	// joins it, so none is missed: a refused allocation and an abnormal
	// member exit among them (FAC-P2). A port that cannot be associated
	// leaves the limit inferred from the peak.
	var port windows.Handle
	if !retained {
		candidate, portErr := windows.CreateIoCompletionPort(windows.InvalidHandle, 0, 0, 1)
		if portErr == nil {
			association := jobPortInformation{CompletionPort: candidate}
			if setJob(job, windows.JobObjectAssociateCompletionPortInformation, unsafe.Pointer(&association), uint32(unsafe.Sizeof(association))) == nil {
				port = candidate
			} else {
				windows.CloseHandle(candidate)
			}
		}
	}
	defer func() {
		if !success && port != 0 {
			windows.CloseHandle(port)
		}
	}()
	// Duplicate all standard handles; never change inheritance on caller-owned files.
	handles := make([]windows.Handle, 3)
	defer func() {
		for _, h := range handles {
			if h != 0 {
				windows.CloseHandle(h)
			}
		}
	}()
	for i, f := range standard {
		if err = windows.DuplicateHandle(windows.CurrentProcess(), windows.Handle(f.Fd()), windows.CurrentProcess(), &handles[i], 0, true, windows.DUPLICATE_SAME_ACCESS); err != nil {
			return nil, err
		}
	}
	// The handle list names everything the child inherits: its standard
	// handles and the caller's Inherit handles, which stay the caller's.
	list := slices.Clone(handles)
	var held windows.Handle
	if o.HoldJob {
		if err = windows.DuplicateHandle(windows.CurrentProcess(), job, windows.CurrentProcess(), &held, jobObjectQuery, true, 0); err != nil {
			return nil, fmt.Errorf("supervision: the job handle the process holds: %w", err)
		}
		defer windows.CloseHandle(held)
		list = append(list, held)
	}
	for _, h := range o.Inherit {
		list = append(list, windows.Handle(h))
	}
	attrs, err := windows.NewProcThreadAttributeList(4)
	if err != nil {
		return nil, err
	}
	defer attrs.Delete()
	if err = attrs.Update(windows.PROC_THREAD_ATTRIBUTE_HANDLE_LIST, unsafe.Pointer(&list[0]), uintptr(len(list))*unsafe.Sizeof(list[0])); err != nil {
		return nil, err
	}
	if err = attrs.Update(attributeJobList, unsafe.Pointer(&job), unsafe.Sizeof(job)); err != nil {
		return nil, fmt.Errorf("supervision: atomic job assignment: %w", err)
	}
	// The AppContainer is part of the same CreateProcess: the child's first
	// instruction already runs contained, with the caller's capabilities and
	// no other (FAC-P3).
	var capabilities securityCapabilities
	var granted []windows.SIDAndAttributes
	mitigation, _ := imageLoadPolicy(o)
	if container != nil {
		if capability != nil {
			granted = append(granted, windows.SIDAndAttributes{Sid: capability, Attributes: windows.SE_GROUP_ENABLED})
		}
		capabilities.AppContainerSid = container
		if len(granted) > 0 {
			capabilities.Capabilities, capabilities.CapabilityCount = &granted[0], uint32(len(granted))
		}
		if err = attrs.Update(attributeSecurityCapabilities, unsafe.Pointer(&capabilities), unsafe.Sizeof(capabilities)); err != nil {
			return nil, fmt.Errorf("%w: the AppContainer attribute: %v", ErrContainer, err)
		}
		if err = attrs.Update(windows.PROC_THREAD_ATTRIBUTE_MITIGATION_POLICY, unsafe.Pointer(&mitigation), unsafe.Sizeof(mitigation)); err != nil {
			return nil, fmt.Errorf("%w: the image load policy: %v", ErrContainer, err)
		}
	}
	si := windows.StartupInfoEx{StartupInfo: windows.StartupInfo{Cb: uint32(unsafe.Sizeof(windows.StartupInfoEx{})), Flags: windows.STARTF_USESTDHANDLES, StdInput: handles[0], StdOutput: handles[1], StdErr: handles[2]}, ProcThreadAttributeList: attrs.List()}
	exe, err := windows.UTF16PtrFromString(o.Executable)
	if err != nil {
		return nil, err
	}
	commandLine := o.WindowsCmdLine
	if commandLine == "" {
		args := append([]string{o.Executable}, o.Args...)
		commandLine = windows.ComposeCommandLine(args)
	}
	command, err := windows.UTF16PtrFromString(commandLine)
	if err != nil {
		return nil, err
	}
	var dir *uint16
	if o.Dir != "" {
		dir, err = windows.UTF16PtrFromString(o.Dir)
		if err != nil {
			return nil, err
		}
	}
	var envPtr *uint16
	flags := creationFlags(o)
	if retained {
		// The independent job owns the server from its first instruction.
		// When this process's job lets members leave, the child leaves it;
		// otherwise the new job nests under this process's job, and the child
		// stays a member of both.
		flags |= windows.CREATE_NEW_PROCESS_GROUP
		if breakawayPermitted() {
			flags |= windows.CREATE_BREAKAWAY_FROM_JOB
		}
	}
	if o.BeforeRun != nil {
		flags |= windows.CREATE_SUSPENDED
	}
	var envBlock []uint16
	if o.Env != nil {
		envBlock, err = windowsEnvironmentBlock(o.Env)
		if err != nil {
			return nil, err
		}
		envPtr = &envBlock[0]
		flags |= windows.CREATE_UNICODE_ENVIRONMENT
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	var pi windows.ProcessInformation
	err = windows.CreateProcess(exe, command, nil, nil, true, flags, envPtr, dir, &si.StartupInfo, &pi)
	if err != nil && retained && flags&windows.CREATE_BREAKAWAY_FROM_JOB != 0 && errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		// A job further out refuses breakaway: the new job nests under this
		// process's job instead.
		err = windows.CreateProcess(exe, command, nil, nil, true, flags&^windows.CREATE_BREAKAWAY_FROM_JOB, envPtr, dir, &si.StartupInfo, &pi)
	}
	runtime.KeepAlive(handles)
	runtime.KeepAlive(list)
	runtime.KeepAlive(job)
	runtime.KeepAlive(envBlock)
	runtime.KeepAlive(capabilities)
	runtime.KeepAlive(capability)
	runtime.KeepAlive(granted)
	runtime.KeepAlive(container)
	if err != nil {
		if container != nil {
			return nil, fmt.Errorf("%w: CreateProcess in the AppContainer %s: %v", ErrContainer, o.Container, err)
		}
		return nil, fmt.Errorf("supervision: atomic contained creation: %w", err)
	}
	var creation, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(pi.Process, &creation, &exited, &kernel, &user); err != nil {
		windows.TerminateJobObject(job, 1)
		windows.CloseHandle(pi.Thread)
		windows.CloseHandle(pi.Process)
		return nil, fmt.Errorf("supervision: process creation time: %w", err)
	}
	if o.BeforeRun != nil {
		if err := beforeRun(job, pi.Thread, o.BeforeRun); err != nil {
			windows.TerminateJobObject(job, 1)
			windows.CloseHandle(pi.Thread)
			windows.CloseHandle(pi.Process)
			return nil, err
		}
	}
	windows.CloseHandle(pi.Thread)
	success = true
	containerName := ""
	if container != nil {
		containerName = container.String()
	}
	return &Process{heldJob: uintptr(held), handle: pi.Process, job: job, container: containerName, id: int(pi.ProcessId), started: time.Unix(0, creation.Nanoseconds()), budget: o.ForceTimeout,
		waitDone: make(chan struct{}), port: port, memoryLimit: o.ProcessMemoryLimit}, nil
}

// jobObjectQuery is JOB_OBJECT_QUERY (winnt.h), which x/sys does not name.
const jobObjectQuery = 0x0004

// beforeRun hands a query-only duplicate of job to run while the first
// process waits suspended, and resumes its first thread once run accepts.
func beforeRun(job, thread windows.Handle, run func(uintptr) error) error {
	var query windows.Handle
	if err := windows.DuplicateHandle(windows.CurrentProcess(), job, windows.CurrentProcess(), &query, jobObjectQuery, false, 0); err != nil {
		return fmt.Errorf("supervision: a query handle to the job: %w", err)
	}
	if err := run(uintptr(query)); err != nil {
		return err
	}
	if _, err := windows.ResumeThread(thread); err != nil {
		return fmt.Errorf("supervision: resume the first thread: %w", err)
	}
	return nil
}

func windowsEnvironmentBlock(env []string) ([]uint16, error) {
	entries := slices.Clone(env)
	sortEnvironment(entries)
	if len(entries) == 0 {
		return []uint16{0, 0}, nil
	}
	var block []uint16
	for _, item := range entries {
		part, err := windows.UTF16FromString(item)
		if err != nil {
			return nil, err
		}
		block = append(block, part...)
	}
	return append(block, 0), nil
}

func creationFlags(o Options) uint32 {
	flags := uint32(windows.EXTENDED_STARTUPINFO_PRESENT)
	if !o.InheritConsole {
		flags |= windows.CREATE_NO_WINDOW
	}
	return flags
}

var procIsProcessInJob = windows.NewLazySystemDLL("kernel32.dll").NewProc("IsProcessInJob")

// breakawayPermitted reports whether this process may start a child outside
// its own job: true outside any job, or when its job sets a breakaway limit.
// A query that fails reports false, and the start nests its job instead.
func breakawayPermitted() bool {
	var inJob int32
	if r, _, _ := procIsProcessInJob.Call(uintptr(windows.CurrentProcess()), 0, uintptr(unsafe.Pointer(&inJob))); r == 0 {
		return false
	}
	if inJob == 0 {
		return true
	}
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	if err := windows.QueryInformationJobObject(0, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits)), nil); err != nil {
		return false
	}
	return limits.BasicLimitInformation.LimitFlags&(windows.JOB_OBJECT_LIMIT_BREAKAWAY_OK|windows.JOB_OBJECT_LIMIT_SILENT_BREAKAWAY_OK) != 0
}
