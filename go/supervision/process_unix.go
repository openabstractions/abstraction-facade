//go:build linux || darwin

package supervision

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	identity "github.com/openabstractions/abstraction-identity"
	"golang.org/x/sys/unix"
)

// keeperShell is the keeper's interpreter. The keeper reads its descriptor
// 3 until end of file, which comes when the supervisor's process ends by
// any cause, and then kills its whole process group.
const (
	keeperShell  = "/bin/sh"
	keeperScript = "read -r x <&3; kill -s KILL 0"
)

// defaultForceTimeout bounds the confirmation that no member remains when
// the caller names no ForceTimeout.
const defaultForceTimeout = 10 * time.Second

// errKeeperEnded is Start's error when the keeper ended before the program
// joined its group.
var errKeeperEnded = errors.New("supervision: the keeper ended before the program joined its group")

// beforeProgramStart, when set by a test, runs after the keeper started and
// before the program does.
var beforeProgramStart func(keeper *os.Process)

// Process is a program started as a member of its own process group, with a
// keeper that ends the group when the supervisor's process ends.
//
// The program and the keeper are started with os.StartProcess and observed
// with waitid(WEXITED|WNOWAIT) or kqueue, never reaped by os/exec's
// Cmd.Wait: supervision reaps them itself, and only once the group is
// confirmed empty, so their process group id cannot be reused while Stop or
// Wait still signals it.
type Process struct {
	program, keeper *os.Process
	keeperHold      *os.File
	id, group       int
	started         time.Time
	startKey        int64
	budget          time.Duration

	exited    chan struct{}
	exitedAt  time.Time
	watchErr  error
	keeperEnd chan struct{}

	mu       sync.Mutex
	stopping bool
	stopAt   time.Time
	// reaped is set, under mu, before Wait or a failed start reaps the
	// program and the keeper; from then on their ids and the group id may
	// name other processes, and nothing signals them.
	reaped bool

	waitOnce sync.Once
	waitDone chan struct{}
	code     int
	waitErr  error
	exit     Exit
}

func (p *Process) PID() int             { return p.id }
func (p *Process) StartTime() time.Time { return p.started }

// Exit is what the supervisor observed once Wait has returned, and false
// before then.
func (p *Process) Exit() (Exit, bool) {
	select {
	case <-p.waitDone:
		return p.exit, true
	default:
		return Exit{}, false
	}
}

// Alive reports whether the program is still running, without reaping it.
func (p *Process) Alive() (bool, error) {
	select {
	case <-p.exited:
		return false, nil
	default:
		return true, nil
	}
}

// BindStarted binds the program, never its keeper: the direct child Start
// ran, which the supervisor has not yet reaped, through
// identity.BindStartedProcess. Wait marks the program reaped under the same
// lock before it reaps, so the program cannot be reaped between this check
// and the capture. The binding owns its own pidfd and stays valid after
// Wait. It refuses once Wait or a
// failed start has begun to reap the program. The caller closes the
// binding.
func (p *Process) BindStarted() (*identity.Binding, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.program == nil || p.reaped {
		return nil, fmt.Errorf("%w: the program has been reaped", identity.ErrPeerGone)
	}
	return identity.BindStartedProcess(p.program)
}

// Lend is unsupported: a child on Linux or macOS receives descriptors
// through Options.Inherit or over its channel.
func (*Process) Lend(uintptr, uint32) (uintptr, error) {
	return 0, fmt.Errorf("%w: Lend on %s", ErrUnsupported, runtime.GOOS)
}

// LendTo is unsupported for the same reason as Lend.
func (*Process) LendTo(uintptr, uint32, int) (uintptr, error) {
	return 0, fmt.Errorf("%w: LendTo on %s", ErrUnsupported, runtime.GOOS)
}

// AppCapabilitySID is a Windows capability SID; no other platform has one.
func AppCapabilitySID(string) (string, error) {
	return "", fmt.Errorf("%w: AppCapabilitySID on %s", ErrUnsupported, runtime.GOOS)
}

// unsupportedOption names the first option Start answers ErrUnsupported
// for on this platform, or "" when there is none.
func unsupportedOption(o Options) string {
	switch {
	case o.ProcessMemoryLimit != 0:
		return "ProcessMemoryLimit"
	case o.WindowsCmdLine != "":
		return "WindowsCmdLine"
	case o.Container != "":
		return "Container"
	case o.AppCapability != "":
		return "AppCapability"
	case o.AllowBreakaway:
		return "AllowBreakaway"
	case o.HoldJob:
		return "HoldJob"
	case o.BeforeRun != nil:
		return "BeforeRun"
	case o.InheritConsole:
		return "InheritConsole"
	case o.Image != nil && runtime.GOOS != "linux":
		return "Image"
	}
	return ""
}

// checkInherit refuses descriptors 0 to 2, a descriptor named twice and one
// that is not open.
func checkInherit(inherit []uintptr) error {
	seen := make(map[uintptr]bool, len(inherit))
	for _, fd := range inherit {
		if fd <= 2 || fd > uintptr(^uint32(0)>>1) {
			return fmt.Errorf("%w: descriptor %d", ErrInherit, fd)
		}
		if seen[fd] {
			return fmt.Errorf("%w: descriptor %d named twice", ErrInherit, fd)
		}
		seen[fd] = true
		if _, err := unix.FcntlInt(fd, unix.F_GETFD, 0); err != nil {
			return fmt.Errorf("%w: descriptor %d: %w", ErrInherit, fd, err)
		}
	}
	return nil
}

// checkKeeperShell requires the keeper's interpreter to be a regular file
// root owns that no one else may change.
func checkKeeperShell() error {
	info, err := os.Stat(keeperShell)
	if err != nil {
		return fmt.Errorf("supervision: keeper %s: %w", keeperShell, err)
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.Mode().IsRegular() || st.Uid != 0 || info.Mode().Perm()&0o022 != 0 {
		return fmt.Errorf("supervision: keeper %s is not a file root alone can change", keeperShell)
	}
	return nil
}

// Start starts o.Executable as a member of a new process group whose keeper
// ends the group when this process ends.
func Start(ctx context.Context, o Options) (_ *Process, err error) {
	if !filepath.IsAbs(o.Executable) || strings.IndexByte(o.Executable, 0) >= 0 {
		return nil, errors.New("supervision: executable must be an absolute path without NUL")
	}
	if name := unsupportedOption(o); name != "" {
		return nil, fmt.Errorf("%w: Options.%s on %s", ErrUnsupported, name, runtime.GOOS)
	}
	if err := checkInherit(o.Inherit); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := checkKeeperShell(); err != nil {
		return nil, err
	}
	devNull, err := os.Open(os.DevNull)
	if err != nil {
		return nil, err
	}
	defer devNull.Close()

	// The supervisor holds the write end alone; os.Pipe marks both ends
	// close-on-exec, and the keeper receives the read end at descriptor 3.
	keeperRead, keeperHold, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	keeper, err := os.StartProcess(keeperShell, []string{"sh", "-c", keeperScript}, &os.ProcAttr{
		Dir:   "/",
		Env:   []string{},
		Files: []*os.File{devNull, devNull, devNull, keeperRead},
		Sys:   &syscall.SysProcAttr{Setpgid: true},
	})
	keeperRead.Close()
	if err != nil {
		keeperHold.Close()
		return nil, fmt.Errorf("supervision: start the keeper: %w", err)
	}
	p := &Process{keeper: keeper, keeperHold: keeperHold, group: keeper.Pid, budget: o.ForceTimeout,
		exited: make(chan struct{}), keeperEnd: make(chan struct{}), waitDone: make(chan struct{})}
	if p.budget <= 0 {
		p.budget = defaultForceTimeout
	}
	go p.watchKeeper()
	defer func() {
		if err != nil {
			p.abandon()
		}
	}()
	if beforeProgramStart != nil {
		beforeProgramStart(keeper)
	}
	if ended, err := p.keeperEnded(); err != nil || ended {
		if err == nil {
			err = errKeeperEnded
		}
		return nil, err
	}

	files, closeFiles, err := programFiles(o, devNull)
	if err != nil {
		return nil, err
	}
	executable, argv := o.Executable, append([]string{o.Executable}, o.Args...)
	if o.Image != nil {
		image, err := imageDescriptor(o.Image, len(files))
		if err != nil {
			closeFiles()
			return nil, err
		}
		defer image.Close()
		executable = "/proc/self/fd/" + strconv.Itoa(int(image.Fd()))
	}
	attr := &syscall.SysProcAttr{Setpgid: true, Pgid: p.group}
	if o.DenyNetwork {
		if executable, argv, err = denyNetwork(attr, executable, argv); err != nil {
			closeFiles()
			return nil, err
		}
	}
	program, err := os.StartProcess(executable, argv, &os.ProcAttr{
		Dir:   o.Dir,
		Env:   o.Env,
		Files: files,
		Sys:   attr,
	})
	closeFiles()
	if err != nil {
		if o.DenyNetwork {
			return nil, deniedStart(err)
		}
		return nil, err
	}
	p.mu.Lock()
	p.program, p.id = program, program.Pid
	p.mu.Unlock()
	go p.watchProgram()
	// The program joined the keeper's group. A keeper that had already
	// ended, even unreaped, guards nothing: Start ends the program.
	if ended, err := p.keeperEnded(); err != nil || ended {
		if err == nil {
			err = errKeeperEnded
		}
		return nil, err
	}
	instance, err := identity.ProcessInstance(program)
	if err != nil {
		return nil, fmt.Errorf("supervision: read the program's start time: %w", err)
	}
	p.started = instance.StartTime
	stat, err := readProc(p.id)
	if err != nil {
		return nil, fmt.Errorf("supervision: read the program's start: %w", err)
	}
	p.startKey = stat.start
	return p, nil
}

// imageDescriptor duplicates image, close-on-exec, at a number the child's
// descriptor setup never writes: above twice its table, where the fork's
// own moves of low descriptors land. The child execs it by that number.
func imageDescriptor(image *os.File, table int) (*os.File, error) {
	var st unix.Stat_t
	if err := unix.Fstat(int(image.Fd()), &st); err != nil {
		return nil, fmt.Errorf("supervision: Options.Image %s: %w", image.Name(), err)
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG {
		return nil, fmt.Errorf("supervision: Options.Image %s is not a regular file", image.Name())
	}
	fd, err := unix.FcntlInt(image.Fd(), unix.F_DUPFD_CLOEXEC, 2*table+8)
	if err != nil {
		return nil, fmt.Errorf("supervision: Options.Image %s: %w", image.Name(), err)
	}
	return os.NewFile(uintptr(fd), image.Name()), nil
}

// programFiles is the program's descriptor table: its standard files, then
// each inherited descriptor at its own number through a duplicate this
// process closes once the program has started.
func programFiles(o Options, devNull *os.File) ([]*os.File, func(), error) {
	standard := func(f *os.File) *os.File {
		if f == nil {
			return devNull
		}
		return f
	}
	files := []*os.File{standard(o.Stdin), standard(o.Stdout), standard(o.Stderr)}
	var dups []*os.File
	closeFiles := func() {
		for _, f := range dups {
			f.Close()
		}
	}
	for _, fd := range o.Inherit {
		dup, err := unix.FcntlInt(fd, unix.F_DUPFD_CLOEXEC, 0)
		if err != nil {
			closeFiles()
			return nil, nil, fmt.Errorf("%w: descriptor %d: %w", ErrInherit, fd, err)
		}
		f := os.NewFile(uintptr(dup), fmt.Sprintf("inherit-%d", fd))
		dups = append(dups, f)
		for len(files) <= int(fd) {
			files = append(files, nil)
		}
		files[fd] = f
	}
	return files, closeFiles, nil
}

// watchProgram observes the program's exit without reaping it.
func (p *Process) watchProgram() {
	err := observeExit(p.program)
	p.exitedAt = time.Now()
	p.watchErr = err
	close(p.exited)
}

// watchKeeper observes the keeper's exit without reaping it, and logs a
// keeper that ends while its tree still runs: that tree has no death guard.
func (p *Process) watchKeeper() {
	err := observeExit(p.keeper)
	close(p.keeperEnd)
	if err != nil {
		return
	}
	p.mu.Lock()
	stopping, started := p.stopping, p.program != nil
	p.mu.Unlock()
	select {
	case <-p.exited:
	default:
		if !stopping && started {
			log.Printf("supervision: the keeper of process group %d ended before its tree; program %d runs without a death guard", p.group, p.id)
		}
	}
}

// keeperEnded reports whether the keeper has ended, reaped or not.
func (p *Process) keeperEnded() (bool, error) {
	select {
	case <-p.keeperEnd:
		return true, nil
	default:
	}
	return exitedNow(p.keeper)
}

// abandon ends a start that failed: the group is killed, confirmed empty
// and reaped.
func (p *Process) abandon() {
	p.mu.Lock()
	//unchecked: the group may already be empty
	_ = p.killTree()
	p.mu.Unlock()
	p.keeperHold.Close()
	//unchecked: the start already failed with its own error
	_ = p.confirmEmpty(time.Now().Add(p.budget))
	p.mu.Lock()
	p.reaped = true
	p.mu.Unlock()
	if p.program != nil {
		//unchecked: the program is reaped; its status is not part of the failed start
		_, _ = p.program.Wait()
	}
	//unchecked: the keeper is reaped; its status is not part of the failed start
	_, _ = p.keeper.Wait()
}

// Stop sends SIGKILL to the whole group, which takes the keeper with it.
func (p *Process) Stop() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.reaped {
		return nil
	}
	if !p.stopping {
		p.stopping = true
		p.stopAt = time.Now()
	}
	return p.killTree()
}

// Contains reports whether pid, started at started, belongs to the tree.
// Membership is by descent, because any process of the same session can
// join a process group with setpgid. The program answers by its id and
// start time alone, in its group or after its own setsid. Any other
// process answers true when one read of it gives started and the tree's
// group, its parent chain reaches the program's id and start time with no
// parent younger than its child, and a second read gives the same start
// time and parent. The keeper, a process that joined the group from
// outside, a helper whose parent ended and any failed read answer false.
func (p *Process) Contains(pid int, started time.Time) (bool, error) {
	if pid <= 0 || pid == p.keeper.Pid {
		return false, nil
	}
	p.mu.Lock()
	reaped := p.reaped
	p.mu.Unlock()
	if reaped {
		return false, nil
	}
	tree := treeIdentity{program: p.id, group: p.group, start: p.startKey}
	return containsByDescent(readProc, tree, pid, func(key int64) bool { return p.keyTime(key).Equal(started) }), nil
}

// procStat is one read of a process: its parent, its group and its start
// in the platform's own units, ticks since boot on Linux and microseconds
// since the epoch on macOS.
type procStat struct {
	ppid, group int
	start       int64
}

// treeIdentity is what descent is checked against.
type treeIdentity struct {
	program, group int
	start          int64
}

// maxDescent bounds the parent walk; a chain longer than any process table
// is a read that changed under the walk.
const maxDescent = 1 << 16

// containsByDescent applies Contains's rule through read. startedIs
// answers whether a start key is the caller's start time.
func containsByDescent(read func(int) (procStat, error), tree treeIdentity, pid int, startedIs func(int64) bool) bool {
	first, err := read(pid)
	if err != nil || !startedIs(first.start) {
		return false
	}
	if pid == tree.program {
		return first.start == tree.start
	}
	if first.group != tree.group {
		return false
	}
	child := first
	for range maxDescent {
		if child.ppid <= 1 {
			return false
		}
		parent, err := read(child.ppid)
		if err != nil || parent.start > child.start {
			return false
		}
		if child.ppid == tree.program {
			if parent.start != tree.start {
				return false
			}
			again, err := read(pid)
			return err == nil && again.start == first.start && again.ppid == first.ppid
		}
		child = parent
	}
	return false
}

// Wait returns once the program has exited and its group is confirmed
// empty, then reaps the program and the keeper. A program that exits by
// itself ends the rest of its group.
func (p *Process) Wait() (int, error) {
	p.waitOnce.Do(func() {
		p.code, p.waitErr = p.wait()
		close(p.waitDone)
	})
	<-p.waitDone
	return p.code, p.waitErr
}

func (p *Process) wait() (int, error) {
	<-p.exited
	p.mu.Lock()
	stopped := p.stopping
	if !p.stopping {
		p.stopping = true
	}
	//unchecked: the group may already be empty
	_ = p.killTree()
	p.mu.Unlock()
	p.keeperHold.Close()
	confirmErr := p.confirmEmpty(time.Now().Add(p.budget))
	p.mu.Lock()
	p.reaped = true
	p.mu.Unlock()
	state, reapErr := p.program.Wait()
	//unchecked: the keeper's own status is not the tree's
	_, _ = p.keeper.Wait()
	if reapErr != nil || state == nil {
		p.exit = Exit{Unknown: fmt.Sprint("supervision: reap the program: ", reapErr)}
		return 0, errors.Join(reapErr, confirmErr)
	}
	p.exit = exitOf(state, stopped, p.started, p.exitedAt)
	return int(p.exit.Code), confirmErr
}

// exitOf reads the program's end from its wait status.
func exitOf(state *os.ProcessState, stopped bool, started, exitedAt time.Time) Exit {
	e := Exit{}
	if !started.IsZero() && exitedAt.After(started) {
		e.Runtime = exitedAt.Sub(started)
	}
	status, _ := state.Sys().(syscall.WaitStatus)
	switch {
	case status.Signaled():
		signal := status.Signal()
		e.Signal = signalName(signal)
		e.Code = 128 + uint32(signal)
		e.Stopped = stopped && signal == syscall.SIGKILL
	default:
		e.Code = uint32(status.ExitStatus())
	}
	return e
}

// confirmEmpty waits until no process but the supervisor's own unreaped
// children remains in the group, reading membership only while it waits.
func (p *Process) confirmEmpty(deadline time.Time) error {
	skip := map[int]bool{p.keeper.Pid: true}
	if p.program != nil {
		skip[p.program.Pid] = true
	}
	pause := time.Millisecond
	for {
		members, err := groupMembers(p.group, skip)
		if err != nil {
			return fmt.Errorf("supervision: read process group %d: %w", p.group, err)
		}
		if len(members) == 0 {
			return nil
		}
		if !time.Now().Before(deadline) {
			return fmt.Errorf("supervision: process group %d still holds %v after the force deadline", p.group, members)
		}
		// The unreaped keeper pins the group id: the signal reaches this
		// group alone.
		//unchecked: the group may empty between the read and the signal
		_ = unix.Kill(-p.group, unix.SIGKILL)
		time.Sleep(min(pause, time.Until(deadline)))
		pause = min(2*pause, 50*time.Millisecond)
	}
}

// killTree sends SIGKILL to the group and to the program, which a setsid
// or setpgid of its own takes out of the group. Both ids stay pinned while
// the program and the keeper are unreaped; the caller holds p.mu and has
// checked reaped.
func (p *Process) killTree() error {
	err := unix.Kill(-p.group, unix.SIGKILL)
	if errors.Is(err, unix.ESRCH) {
		err = nil
	}
	if p.program != nil {
		if perr := unix.Kill(p.program.Pid, unix.SIGKILL); perr != nil && !errors.Is(perr, unix.ESRCH) {
			err = errors.Join(err, perr)
		}
	}
	if err != nil {
		return fmt.Errorf("supervision: stop process group %d: %w", p.group, err)
	}
	return nil
}

// signalName names a signal as SIGNAME, or "signal N" for one unix does
// not name.
func signalName(signal syscall.Signal) string {
	if name := unix.SignalName(signal); name != "" {
		return name
	}
	return fmt.Sprintf("signal %d", int(signal))
}
