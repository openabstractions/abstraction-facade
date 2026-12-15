package supervision

import (
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	endWithThisProcessOnce sync.Once
	endWithThisProcessErr  error
)

// EndWithThisProcess puts this process, once, in a job whose last handle this
// process holds and which ends its members when that handle closes. Every
// program this process starts afterwards, and every program those start, ends
// when this process ends, also when it is killed.
func EndWithThisProcess() error {
	endWithThisProcessOnce.Do(func() {
		job, err := windows.CreateJobObject(nil, nil)
		if err != nil {
			endWithThisProcessErr = err
			return
		}
		var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
		limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
		if err := setJob(job, windows.JobObjectExtendedLimitInformation, unsafe.Pointer(&limits), uint32(unsafe.Sizeof(limits))); err != nil {
			_ = windows.CloseHandle(job)
			endWithThisProcessErr = err
			return
		}
		if err := windows.AssignProcessToJobObject(job, windows.CurrentProcess()); err != nil {
			_ = windows.CloseHandle(job)
			endWithThisProcessErr = err
		}
	})
	return endWithThisProcessErr
}
