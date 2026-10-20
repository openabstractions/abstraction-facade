// Package childproc owns how OpenAbstractions programs start helper
// processes that the person never sees.
//
// On Windows a console program started by a process with no console of its
// own (the Panel, the runtime, a provider daemon) gets a fresh console window
// unless CREATE_NO_WINDOW is set. Hidden sets that flag. It leaves the
// window-show state alone, so a GUI child still shows its own windows.
package childproc

import "os/exec"

// Hidden marks cmd to start without a console window and returns cmd. Call
// it before Start or Run. Other creation flags already set are kept.
func Hidden(cmd *exec.Cmd) *exec.Cmd {
	hide(cmd)
	return cmd
}
