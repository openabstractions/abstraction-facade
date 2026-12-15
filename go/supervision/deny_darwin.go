//go:build darwin

package supervision

import (
	"fmt"
	"os"
	"syscall"
)

// sandboxExec is macOS's Seatbelt launcher. It applies the profile to
// itself and then executes the program in its place, which keeps the
// process id the supervisor started.
const sandboxExec = "/usr/bin/sandbox-exec"

// networkProfile denies every network operation but AF_UNIX path sockets
// and leaves the rest of the program's rights as the account's: files, the
// GPU through Metal, and its children, which inherit the profile.
const networkProfile = `(version 1)
(allow default)
(deny network*)
(allow network* (local unix-socket))
(allow network* (remote unix-socket))
`

// denyNetwork starts the program under sandbox-exec with networkProfile.
func denyNetwork(_ *syscall.SysProcAttr, executable string, argv []string) (string, []string, error) {
	if info, err := os.Stat(sandboxExec); err != nil || info.IsDir() {
		return "", nil, fmt.Errorf("%w: %s is missing", ErrNetworkDeny, sandboxExec)
	}
	return sandboxExec, append([]string{sandboxExec, "-p", networkProfile, executable}, argv[1:]...), nil
}

// deniedStart is err: sandbox-exec reports a profile it could not apply
// on the program's output and exits, which the supervisor sees as the
// program's exit.
func deniedStart(err error) error { return err }
