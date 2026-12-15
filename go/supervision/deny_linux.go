//go:build linux

package supervision

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

// denyNetwork starts the program in its own user and network namespace.
// The network namespace holds a loopback interface that is down and no
// other: every TCP, UDP and raw socket the program or a child opens reaches
// nothing, and nothing outside reaches a listener it opens. AF_UNIX path
// sockets live in the file system and still connect. The user namespace
// maps this account's user and group ids onto themselves alone, so files
// keep their owner and the program gains no privilege outside; it lets an
// unprivileged supervisor make the network namespace. The program keeps its
// supplementary groups, the ones /dev/dri and /dev/kfd admit.
func denyNetwork(attr *syscall.SysProcAttr, executable string, argv []string) (string, []string, error) {
	uid, gid := os.Getuid(), os.Getgid()
	attr.Cloneflags |= syscall.CLONE_NEWUSER | syscall.CLONE_NEWNET
	attr.UidMappings = []syscall.SysProcIDMap{{ContainerID: uid, HostID: uid, Size: 1}}
	attr.GidMappings = []syscall.SysProcIDMap{{ContainerID: gid, HostID: gid, Size: 1}}
	attr.GidMappingsEnableSetgroups = false
	return executable, argv, nil
}

// deniedStart names a start the kernel refused for its namespaces: user
// namespaces disabled or restricted (an AppArmor rule, a zero
// user.max_user_namespaces) or the namespace limit reached.
func deniedStart(err error) error {
	for _, errno := range []syscall.Errno{syscall.EPERM, syscall.EACCES, syscall.EINVAL, syscall.ENOSPC, syscall.EUSERS} {
		if errors.Is(err, errno) {
			return fmt.Errorf("%w: the program's user and network namespace: %w", ErrNetworkDeny, err)
		}
	}
	return err
}
