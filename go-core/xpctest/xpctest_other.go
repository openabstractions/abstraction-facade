//go:build oa_xpctest && !(darwin && cgo)

package xpctest

func runJob() (int, bool)      { return 0, false }
func inJob(run func() int) int { return run() }
