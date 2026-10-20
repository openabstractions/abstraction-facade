//go:build windows

package programfiles

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"unsafe"

	"github.com/openabstractions/abstraction-identity/fileid"
	"golang.org/x/sys/windows"
)

func absentArchiveSupported() error {
	if runtime.GOARCH != "amd64" {
		return errors.New("enginefiles: absent archive commit is unsupported on this architecture")
	}
	return nil
}

type absentArchive struct {
	root, temporary   string
	parent            *Hold
	parentID, stageID fileid.FileID
	h                 windows.Handle
	committed         bool
}

func beginAbsentArchive(ctx context.Context, root string) (*absentArchive, error) {
	parent, err := HoldDirectory(filepath.Dir(root))
	if err != nil {
		return nil, err
	}
	id, err := fileid.Resolve(ctx, fileid.Self, filepath.Dir(root), fileid.Options{Links: fileid.RefuseLinks})
	if err != nil {
		parent.Release()
		return nil, err
	}
	if _, err = os.Lstat(root); !errors.Is(err, fs.ErrNotExist) {
		parent.Release()
		if err == nil {
			err = fs.ErrExist
		}
		return nil, fmt.Errorf("enginefiles: absent target: %w", err)
	}
	if err := fileid.SafeName(filepath.Base(root)); err != nil {
		parent.Release()
		return nil, err
	}
	return &absentArchive{root: root, parent: parent, parentID: id, h: windows.InvalidHandle}, nil
}

func (a *absentArchive) stage(ctx context.Context) (string, error) {
	name, err := os.MkdirTemp(filepath.Dir(a.root), "."+filepath.Base(a.root)+".restore-")
	if err != nil {
		return "", err
	}
	a.temporary = name
	wide, err := windows.UTF16PtrFromString(extended(name))
	if err != nil {
		return "", err
	}
	a.h, err = windows.CreateFile(wide, windows.GENERIC_READ|windows.DELETE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return "", err
	}
	a.stageID, err = fileid.Resolve(ctx, fileid.Self, name, fileid.Options{Links: fileid.RefuseLinks})
	return name, err
}

// Test-only scheduling seam, after extraction and before native commit.
var beforeAbsentCommit func(string)

func (a *absentArchive) commit(ctx context.Context) (*Hold, error) {
	if beforeAbsentCommit != nil {
		beforeAbsentCommit(a.root)
	}
	id, err := fileid.Resolve(ctx, fileid.Self, filepath.Dir(a.root), fileid.Options{Links: fileid.RefuseLinks})
	if err != nil {
		return nil, err
	}
	if !id.Equal(a.parentID) {
		return nil, errors.New("enginefiles: absent target parent changed")
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	name, err := windows.UTF16FromString(filepath.Base(a.root))
	if err != nil {
		return nil, err
	}
	name = name[:len(name)-1]
	// FILE_RENAME_INFORMATION: ReplaceIfExists is FALSE; the relative target is
	// resolved by the held parent handle. A collision, empty or not, fails.
	type renameInfo struct {
		flags  uint32
		root   windows.Handle
		length uint32
		name   [1]uint16
	}
	var header renameInfo
	offset := unsafe.Offsetof(header.name)
	buffer := make([]byte, int(unsafe.Sizeof(header))+len(name)*2)
	info := (*renameInfo)(unsafe.Pointer(&buffer[0]))
	info.root = a.parent.nodes[len(a.parent.nodes)-1].h
	info.length = uint32(len(name) * 2)
	copy(unsafe.Slice((*uint16)(unsafe.Pointer(&buffer[offset])), len(name)), name)
	var status windows.IO_STATUS_BLOCK
	if err = windows.NtSetInformationFile(a.h, &status, &buffer[0], uint32(len(buffer)), windows.FileRenameInformation); err != nil {
		return nil, err
	}
	a.committed = true
	windows.CloseHandle(a.h)
	a.h = windows.InvalidHandle
	// Reacquire the ordinary held namespace and prove the committed object
	// is the owned stage. A swapped target is refused and never cleaned up.
	hold, err := HoldDirectory(a.root)
	if err != nil {
		return nil, err
	}
	id, err = fileid.Resolve(ctx, fileid.Self, a.root, fileid.Options{Links: fileid.RefuseLinks})
	if err != nil || !id.Equal(a.stageID) {
		hold.Release()
		return nil, errors.New("enginefiles: committed absent target changed")
	}
	return hold, nil
}

func (a *absentArchive) close() error {
	defer a.parent.Release()
	if a.h == windows.InvalidHandle {
		return nil
	}
	defer windows.CloseHandle(a.h)
	if a.committed || a.temporary == "" {
		return nil
	}
	// The owned stage remains held against rename/replacement. Remove its
	// contents, then mark this exact directory for deletion through its handle.
	// Enumerate through a duplicate of our existing handle: reopening by name
	// would conflict with its DELETE access and weaker sharing flags.
	var duplicate windows.Handle
	if err := windows.DuplicateHandle(windows.CurrentProcess(), a.h, windows.CurrentProcess(), &duplicate, 0, false, windows.DUPLICATE_SAME_ACCESS); err != nil {
		return err
	}
	directory := os.NewFile(uintptr(duplicate), a.temporary)
	entries, err := directory.ReadDir(-1)
	closeErr := directory.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	// Root's relative Windows opens share DELETE with the stage handle, and
	// its removal stays confined to this owned directory even for nested entries.
	parent, err := os.OpenRoot(filepath.Dir(a.temporary))
	if err != nil {
		return err
	}
	defer parent.Close()
	owned, err := parent.OpenRoot(filepath.Base(a.temporary))
	if err != nil {
		return err
	}
	defer owned.Close()
	for _, entry := range entries {
		if err = owned.RemoveAll(entry.Name()); err != nil {
			return err
		}
	}
	remove := byte(1)
	var status windows.IO_STATUS_BLOCK
	return windows.NtSetInformationFile(a.h, &status, &remove, 1, windows.FileDispositionInformation)
}
