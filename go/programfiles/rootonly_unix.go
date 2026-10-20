//go:build unix

package programfiles

import (
	"os"
	"path/filepath"
	"syscall"
)

// RootOnly reports a folder only root can change: dir and every folder
// above it are directories, none of them a link, each owned by root and
// writable by neither its group nor others. A link is refused, since whoever
// made it may point it elsewhere.
func RootOnly(dir string) bool {
	if !filepath.IsAbs(dir) {
		return false
	}
	for dir = filepath.Clean(dir); ; dir = filepath.Dir(dir) {
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() || info.Mode().Perm()&0o022 != 0 {
			return false
		}
		if stat, ok := info.Sys().(*syscall.Stat_t); !ok || stat.Uid != 0 {
			return false
		}
		if filepath.Dir(dir) == dir {
			return true
		}
	}
}
