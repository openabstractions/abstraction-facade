package supervision

import (
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

// jobObjectTerminate is JOB_OBJECT_TERMINATE (winnt.h), which x/sys does not name.
const jobObjectTerminate = 0x0008

// errJobAllowsBreakaway refuses a job whose members may leave it.
var errJobAllowsBreakaway = errors.New("supervision: the job lets members break away")

// StopJob ends every process of the job that holder recorded from
// Options.BeforeRun. job is the handle value in holder's process.
//
// It duplicates job from holder with query and terminate access only. It
// refuses, with no change, a job that lets members break away, since ending
// it would leave members running. Validating holder stays with the caller.
func StopJob(holder windows.Handle, job uintptr) error {
	var local windows.Handle
	if err := windows.DuplicateHandle(holder, windows.Handle(job), windows.CurrentProcess(), &local, jobObjectQuery|jobObjectTerminate, false, 0); err != nil {
		return err
	}
	defer windows.CloseHandle(local)
	if !forbidsBreakaway(local) {
		return errJobAllowsBreakaway
	}
	return windows.TerminateJobObject(local, 1)
}

// forbidsBreakaway reports whether job lets no member leave it: neither
// JOB_OBJECT_LIMIT_BREAKAWAY_OK nor JOB_OBJECT_LIMIT_SILENT_BREAKAWAY_OK is
// set. A job this package makes is so; a job it cannot read counts as one
// that allows breakaway.
func forbidsBreakaway(job windows.Handle) bool {
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	r, _, _ := queryJobProc.Call(uintptr(job), uintptr(windows.JobObjectExtendedLimitInformation),
		uintptr(unsafe.Pointer(&limits)), unsafe.Sizeof(limits), 0)
	if r == 0 {
		return false
	}
	return limits.BasicLimitInformation.LimitFlags&(windows.JOB_OBJECT_LIMIT_BREAKAWAY_OK|windows.JOB_OBJECT_LIMIT_SILENT_BREAKAWAY_OK) == 0
}
