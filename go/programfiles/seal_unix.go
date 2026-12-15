//go:build unix

package programfiles

import "github.com/openabstractions/abstraction-identity/fileid"

// journal is a POSIX file's change journal: none; the change time, which
// no unprivileged process can set, marks every write.
func (h *Handle) journal() (uint64, bool) { return 0, true }

// local reports whether the held file lies on a local file system whose
// change time no program can set (fileid.ChangeTimeSealed). Any other file
// is unsealed and proved alongside its load.
func (h *Handle) local() bool { return fileid.ChangeTimeSealed(h.fd) }

// lowPriority leaves a POSIX read at its normal priority.
func (h *Handle) lowPriority() {}
