package readyhint

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	cas "github.com/openabstractions/abstraction-cas/go"
	"golang.org/x/sys/windows"
)

const (
	readyMarkerSuffix  = ".marker"
	readyRuntimeSuffix = ".runtime"
	readyRuntimeLimit  = 64
)

// readyChannelName is the exact name form of a channel: session, then the
// first 16 bytes of the account and endpoint hash.
var readyChannelName = regexp.MustCompile(`^[0-9]{1,10}-[0-9a-f]{32}$`)

// recordRuntime records beside the marker which runtime publishes on the
// channel: its process id and creation time.
func (c runtimeReadyChannel) recordRuntime(ctx context.Context) error {
	value, err := thisRuntime()
	if err != nil {
		return err
	}
	return cas.ChangeLimitContext(ctx, c.runtimeRecord(), readyRuntimeLimit, func([]byte) ([]byte, error) {
		return []byte(value), nil
	})
}

// thisRuntime is the record of this process.
func thisRuntime() (string, error) {
	created, err := processCreated(windows.CurrentProcess())
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%d %d\n", windows.GetCurrentProcessId(), created), nil
}

func (c runtimeReadyChannel) recordsThisRuntime(ctx context.Context) bool {
	own, err := thisRuntime()
	if err != nil {
		return false
	}
	body, err := cas.ReadLimitContext(ctx, c.runtimeRecord(), readyRuntimeLimit)
	return err == nil && string(body) == own
}

func (c runtimeReadyChannel) runtimeRecord() string {
	return strings.TrimSuffix(c.marker, readyMarkerSuffix) + readyRuntimeSuffix
}

func retireRuntimeReady(ctx context.Context, endpoint string) error {
	c, err := runtimeReadyChannelOf(endpoint)
	if err != nil {
		return err
	}
	return c.remove(ctx)
}

// remove wakes the channel's watchers, so they arm again on the next
// runtime's first publication, and removes the marker and the runtime record
// with their lock files. Windows refuses to remove a lock file somebody holds
// open; that one stays. The files of another runtime, one the record does not
// prove ended, stay: it took the channel over.
func (c runtimeReadyChannel) remove(ctx context.Context) error {
	if !c.recordsThisRuntime(ctx) && !c.runtimeEnded(ctx) {
		return nil
	}
	var woke error
	if current, _, err := c.read(ctx); err == nil {
		woke = c.signal(current)
	}
	err := errors.Join(woke, removeRegular(c.marker), removeRegular(c.runtimeRecord()))
	for _, file := range []string{c.marker, c.runtimeRecord()} {
		if lockErr := removeRegular(file + ".lock"); !errors.Is(lockErr, windows.ERROR_SHARING_VIOLATION) {
			err = errors.Join(err, lockErr)
		}
	}
	return err
}

func removeEndedRuntimeReady(ctx context.Context, keep []string) (int, error) {
	folder, err := runtimeReadyFolder()
	if err != nil {
		return 0, err
	}
	if info, err := os.Lstat(folder); errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	} else if err != nil {
		return 0, err
	} else if !info.IsDir() || info.Mode()&fs.ModeSymlink != 0 || info.Mode()&fs.ModeIrregular != 0 {
		return 0, fmt.Errorf("bootstrap: runtime ready folder %s is not a plain folder", folder)
	}
	kept := map[string]bool{}
	for _, endpoint := range keep {
		if endpoint == "" {
			continue
		}
		c, err := runtimeReadyChannelOf(endpoint)
		if err != nil {
			return 0, err
		}
		kept[c.name] = true
	}
	entries, err := os.ReadDir(folder)
	if err != nil {
		return 0, err
	}
	removed := 0
	var problems []error
	for _, entry := range entries {
		name, isRecord := strings.CutSuffix(entry.Name(), readyRuntimeSuffix)
		if !isRecord || !readyChannelName.MatchString(name) || kept[name] || !entry.Type().IsRegular() {
			continue
		}
		if err := ctx.Err(); err != nil {
			return removed, err
		}
		c := runtimeReadyChannel{marker: filepath.Join(folder, name+readyMarkerSuffix), name: name}
		if !c.runtimeEnded(ctx) {
			continue
		}
		if err := c.remove(ctx); err != nil {
			problems = append(problems, err)
			continue
		}
		removed++
	}
	return removed, errors.Join(problems...)
}

// runtimeEnded reports whether the runtime the record names is proven ended:
// no process has its id, or the process with its id was created at another
// time, or it has exited. A record that cannot be read proves nothing.
func (c runtimeReadyChannel) runtimeEnded(ctx context.Context) bool {
	body, err := cas.ReadLimitContext(ctx, c.runtimeRecord(), readyRuntimeLimit)
	if err != nil || body == nil {
		return false
	}
	fields := strings.Fields(string(body))
	if len(fields) != 2 {
		return false
	}
	pid, err := strconv.ParseUint(fields[0], 10, 32)
	if err != nil || pid == 0 {
		return false
	}
	created, err := strconv.ParseInt(fields[1], 10, 64)
	if err != nil || created <= 0 {
		return false
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
		return true
	}
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	now, err := processCreated(h)
	if err != nil {
		return false
	}
	if now != created {
		return true
	}
	var code uint32
	return windows.GetExitCodeProcess(h, &code) == nil && code != uint32(windows.STATUS_PENDING)
}

func processCreated(h windows.Handle) (int64, error) {
	var created, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(h, &created, &exited, &kernel, &user); err != nil {
		return 0, err
	}
	return time.Unix(0, created.Nanoseconds()).UnixNano(), nil
}

// removeRegular removes path when it is a regular file; a link or any other
// kind of entry stays, and a missing one is already gone.
func removeRegular(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("bootstrap: %s is not a regular file and stays", path)
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
