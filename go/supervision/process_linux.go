//go:build linux

package supervision

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strconv"
	"time"

	"golang.org/x/sys/unix"
)

// observeExit blocks until the child has exited, without reaping it: the
// pidfd from its start where the kernel has one (5.3 and later), otherwise
// waitid(WEXITED|WNOWAIT) by its id.
func observeExit(child *os.Process) error {
	var observed error
	err := child.WithHandle(func(handle uintptr) {
		observed = waitChildExit(unix.P_PIDFD, int(handle), unix.WEXITED|unix.WNOWAIT)
	})
	if err == nil {
		return observed
	}
	if !errors.Is(err, os.ErrNoHandle) {
		return err
	}
	return waitChildExit(unix.P_PID, child.Pid, unix.WEXITED|unix.WNOWAIT)
}

// exitedNow reports, without blocking or reaping, whether the child has
// exited.
func exitedNow(child *os.Process) (bool, error) {
	var info unix.Siginfo
	for {
		err := unix.Waitid(unix.P_PID, child.Pid, &info, unix.WEXITED|unix.WNOWAIT|unix.WNOHANG, nil)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if errors.Is(err, unix.ECHILD) {
			return true, nil
		}
		if err != nil {
			return false, os.NewSyscallError("waitid", err)
		}
		return info.Signo == int32(unix.SIGCHLD), nil
	}
}

func waitChildExit(idType, id, options int) error {
	for {
		var info unix.Siginfo
		err := unix.Waitid(idType, id, &info, options, nil)
		if !errors.Is(err, unix.EINTR) {
			if err != nil {
				return os.NewSyscallError("waitid", err)
			}
			return nil
		}
	}
}

// statFields are the fields of /proc/<pid>/stat after the command name,
// numbered from field 3 (the state) at index 0.
func statFields(pid int) ([][]byte, error) {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return nil, err
	}
	end := bytes.LastIndexByte(data, ')')
	if end < 0 {
		return nil, fmt.Errorf("supervision: /proc/%d/stat has no command name", pid)
	}
	fields := bytes.Fields(data[end+1:])
	if len(fields) < 20 {
		return nil, fmt.Errorf("supervision: /proc/%d/stat is short", pid)
	}
	return fields, nil
}

// processGroup is field 5 of /proc/<pid>/stat.
func processGroup(pid int) (int, error) {
	fields, err := statFields(pid)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(string(fields[2]))
}

// groupMembers lists the processes whose group is group, leaving out skip.
func groupMembers(group int, skip map[int]bool) ([]int, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	var members []int
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || skip[pid] {
			continue
		}
		if g, err := processGroup(pid); err == nil && g == group {
			members = append(members, pid)
		}
	}
	return members, nil
}

// userHZ is the unit of /proc/<pid>/stat's start field: the kernel's
// USER_HZ, 100 on every architecture Go builds for Linux.
const userHZ = 100

// readProc reads fields 4, 5 and 22 of /proc/<pid>/stat in one read.
func readProc(pid int) (procStat, error) {
	fields, err := statFields(pid)
	if err != nil {
		return procStat{}, err
	}
	ppid, err := strconv.Atoi(string(fields[1]))
	if err != nil {
		return procStat{}, err
	}
	group, err := strconv.Atoi(string(fields[2]))
	if err != nil {
		return procStat{}, err
	}
	start, err := strconv.ParseInt(string(fields[19]), 10, 64)
	if err != nil {
		return procStat{}, err
	}
	return procStat{ppid: ppid, group: group, start: start}, nil
}

// keyTime is the start time of a start key, as identity reads it: the
// program's start time moved by the ticks between the two keys.
func (p *Process) keyTime(key int64) time.Time {
	return p.started.Add(time.Duration(key-p.startKey) * (time.Second / userHZ))
}
