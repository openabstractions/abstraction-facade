//go:build unix

package programfiles

import "github.com/openabstractions/abstraction-identity/go/trustedpath"

// RootOnly reports a folder only root can change: dir and every folder
// above it are directories, none of them a link, each owned by root and
// writable by neither its group nor others (trustedpath.CheckFolderWithin).
// A link is refused, since whoever made it may point it elsewhere.
func RootOnly(dir string) bool {
	return trustedpath.CheckFolderWithin(dir, trustedpath.MachineOwners()) == nil
}
