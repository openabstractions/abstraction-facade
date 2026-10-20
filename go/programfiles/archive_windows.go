//go:build windows

package programfiles

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

const archiveCanReplace = true

// archiveWindowsName gives ordinary paths their Win32 spelling before
// extending them. A caller's already-extended name keeps its literal spelling.
func archiveWindowsName(path string) (*uint16, error) {
	if strings.HasPrefix(path, `\\?\`) {
		return windows.UTF16PtrFromString(path)
	}
	if path == "" {
		return nil, windows.ERROR_INVALID_NAME
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if !filepath.IsAbs(abs) || strings.HasPrefix(abs, `\\.\`) || strings.ContainsAny(abs, `?*"<>|`) {
		return nil, windows.ERROR_INVALID_NAME
	}
	return windows.UTF16PtrFromString(extended(abs))
}

func renameArchive(from, to string) error {
	source, err := archiveWindowsName(from)
	if err != nil {
		return err
	}
	target, err := archiveWindowsName(to)
	if err != nil {
		return err
	}
	return windows.MoveFileEx(source, target, 0)
}

func archiveFreeBytes(dir string) (uint64, error) {
	name, err := archiveWindowsName(dir)
	if err != nil {
		return 0, err
	}
	var available uint64
	err = windows.GetDiskFreeSpaceEx(name, &available, nil, nil)
	return available, err
}

// openArchive opens the archive for reading with FILE_SHARE_READ alone, so
// no process can write, rename or delete it between the hash and the last
// entry read, and the open fails while any process holds it for writing.
func openArchive(p string) (*os.File, error) {
	name, err := windows.UTF16PtrFromString(extended(p))
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: p, Err: err}
	}
	return os.NewFile(uintptr(h), p), nil
}

// heldElsewhere opens the tree's folder for DELETE with full sharing, the
// access a rename needs, and closes it at once. A launch holds the folder
// with read sharing only (INF-F4), and the open then fails with a sharing
// violation; that is reported. Any other failure is left to the rename,
// which the unlock may have made possible.
func heldElsewhere(root string) error {
	name, err := windows.UTF16PtrFromString(extended(root))
	if err != nil {
		return nil
	}
	h, err := windows.CreateFile(name, windows.DELETE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		return err
	}
	if err == nil {
		//unchecked: a handle opened only to probe; nothing was written through it
		windows.CloseHandle(h)
	}
	return nil
}
