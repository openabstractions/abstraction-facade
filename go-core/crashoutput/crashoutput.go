// Package crashoutput sends an OA Go program's fatal output to the file its
// supervisor passed it as an inherited handle (logging LOG-S18;
// idl/EXCEPTIONS.md, E1). The supervisor reads and classifies the file after
// the exit.
package crashoutput

import (
	"errors"
	"os"
	"runtime/debug"
	"strconv"
)

// CrashOutputVariable names the environment variable a supervisor sets, to
// the inherited handle's value in decimal, for a child it launches with an
// environment of its own.
const CrashOutputVariable = "OA_CRASH_OUTPUT"

// CaptureCrashOutput sends this process's fatal runtime output, an unrecovered
// panic on any goroutine or a fatal error, to the inherited handle whose
// decimal value is handle, as well as standard error. An empty value does
// nothing; a path is refused. The runtime keeps a private duplicate, this
// handle is closed and the variable is removed, so a child of this process
// never shares the file.
func CaptureCrashOutput(handle string) error {
	//unchecked: an absent variable is the common case; nothing to undo
	_ = os.Unsetenv(CrashOutputVariable)
	if handle == "" {
		return nil
	}
	value, err := strconv.ParseUint(handle, 10, 31)
	if err != nil {
		return errors.New("crashoutput: the crash output is an inherited handle's value")
	}
	f := os.NewFile(uintptr(value), "crash output")
	defer f.Close() // SetCrashOutput keeps its own duplicate.
	return debug.SetCrashOutput(f, debug.CrashOptions{})
}

// CrashOutputFromEnvironment is CaptureCrashOutput of the variable's value.
func CrashOutputFromEnvironment() error {
	return CaptureCrashOutput(os.Getenv(CrashOutputVariable))
}
