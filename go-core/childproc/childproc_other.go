//go:build !windows

package childproc

import "os/exec"

func hide(*exec.Cmd) {}

// IsHidden reports true: only Windows opens console windows for children.
func IsHidden(*exec.Cmd) bool { return true }
