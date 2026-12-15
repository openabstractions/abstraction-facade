//go:build darwin

package supervision

import (
	"errors"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

// zombieState is p_stat for an exited process its parent has not reaped.
const zombieState = 5

// observeExit blocks until the child has exited, without reaping it, on a
// kqueue NOTE_EXIT watch.
func observeExit(child *os.Process) error {
	kq, err := unix.Kqueue()
	if err != nil {
		return os.NewSyscallError("kqueue", err)
	}
	defer unix.Close(kq)
	var change unix.Kevent_t
	unix.SetKevent(&change, child.Pid, unix.EVFILT_PROC, unix.EV_ADD|unix.EV_ONESHOT)
	change.Fflags = unix.NOTE_EXIT
	events := make([]unix.Kevent_t, 1)
	if _, err := unix.Kevent(kq, []unix.Kevent_t{change}, nil, nil); err != nil {
		// A process that already exited takes no watch.
		if ended, readErr := exitedNow(child); readErr == nil && ended {
			return nil
		}
		return os.NewSyscallError("kevent", err)
	}
	// An exit before the watch was added sends no event.
	if ended, err := exitedNow(child); err == nil && ended {
		return nil
	}
	for {
		_, err := unix.Kevent(kq, nil, events, nil)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return os.NewSyscallError("kevent", err)
		}
		return nil
	}
}

// exitedNow reports, without blocking or reaping, whether the child has
// exited: it is a zombie or gone.
func exitedNow(child *os.Process) (bool, error) {
	info, err := unix.SysctlKinfoProc("kern.proc.pid", child.Pid)
	if err != nil {
		return false, err
	}
	return info.Proc.P_pid != int32(child.Pid) || info.Proc.P_stat == zombieState, nil
}

// processGroup is the process's group from one kinfo_proc.
func processGroup(pid int) (int, error) {
	info, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		return 0, err
	}
	if info.Proc.P_pid != int32(pid) {
		return 0, unix.ESRCH
	}
	return int(info.Eproc.Pgid), nil
}

// groupMembers lists the running processes whose group is group, leaving
// out skip.
func groupMembers(group int, skip map[int]bool) ([]int, error) {
	procs, err := unix.SysctlKinfoProcSlice("kern.proc.pgrp", group)
	if err != nil {
		return nil, err
	}
	return runningMembers(procs, skip), nil
}

// runningMembers leaves out skip and every member that has ended and waits
// only to be reaped: a signal cannot end it, and its parent reaps it.
func runningMembers(procs []unix.KinfoProc, skip map[int]bool) []int {
	var members []int
	for _, p := range procs {
		if pid := int(p.Proc.P_pid); !skip[pid] && p.Proc.P_stat != zombieState {
			members = append(members, pid)
		}
	}
	return members
}

// readProc reads the parent, group and start time from one kinfo_proc.
func readProc(pid int) (procStat, error) {
	info, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		return procStat{}, err
	}
	if info.Proc.P_pid != int32(pid) {
		return procStat{}, unix.ESRCH
	}
	tv := info.Proc.P_starttime
	return procStat{ppid: int(info.Eproc.Ppid), group: int(info.Eproc.Pgid), start: int64(tv.Sec)*1e6 + int64(tv.Usec)}, nil
}

// keyTime is the start time of a start key: microseconds since the epoch.
func (*Process) keyTime(key int64) time.Time { return time.UnixMicro(key) }
