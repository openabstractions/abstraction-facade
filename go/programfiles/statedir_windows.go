package programfiles

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unsafe"

	"github.com/openabstractions/abstraction-identity/fileid"
	"github.com/openabstractions/abstraction-identity/go/trustedpath"
	"golang.org/x/sys/windows"
)

// stateHandle is the state folder held open. It shares delete as well: a
// rename of the folder after its check leaves the handle on the folder
// that was checked, and every record is opened relative to the handle.
type stateHandle = fileid.Handle

// openState holds the path against replacement while it checks the named
// ancestors and the exact open object's security descriptor. It retains
// only the delete-sharing state handle after admission.
func openState(root string) (stateHandle, string, error) {
	path, err := holdStateDirectory(root)
	if err != nil {
		return stateHandle{}, "", err
	}
	defer path.Release()
	h, err := fileid.Open(context.Background(), fileid.Self, root, fileid.Options{Links: fileid.RefuseLinks, Read: true})
	if err != nil {
		return stateHandle{}, "", err
	}
	fail := func(err error) (stateHandle, string, error) {
		//unchecked: the refusal is the error returned
		h.Close()
		return stateHandle{}, "", err
	}
	raw := windows.Handle(h.File().Fd())
	if err := notReparse(raw, true); err != nil {
		return fail(err)
	}
	if err := trustedpath.CheckFolderWithin(root, recordOwners()); err != nil {
		return fail(err)
	}
	if err := trustedpath.CheckHandle(raw, true, recordOwners()); err != nil {
		return fail(err)
	}
	return h, stateDirectorySlot(root), nil
}

// Make a missing directory one component at a time while its parent is
// held. A junction on the path is refused before any creation.
func holdStateDirectory(root string) (*Hold, error) {
	held, err := HoldDirectory(root)
	if !errors.Is(err, fs.ErrNotExist) {
		return held, err
	}
	parent := filepath.Dir(root)
	if parent == root {
		return nil, err
	}
	if err := fileid.SafeName(filepath.Base(root)); err != nil {
		return nil, err
	}
	ancestor, err := holdStateDirectory(parent)
	if err != nil {
		return nil, err
	}
	defer ancestor.Release()
	if err := os.Mkdir(root, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return nil, err
	}
	return HoldDirectory(root)
}

// notReparse refuses a reparse point and, for want folder, a file (or the
// reverse).
func notReparse(h windows.Handle, folder bool) error {
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return err
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return errors.New("it is a reparse point")
	}
	if folder != (info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0) {
		return errors.New("it is not the kind of object expected")
	}
	return nil
}

// ntOpen opens name, one path component, relative to dir.
func ntOpen(dir windows.Handle, name string, access, share, disposition, options uint32) (windows.Handle, error) {
	if err := fileid.SafeName(name); err != nil {
		return 0, fmt.Errorf("enginefiles: %q is not one record path component: %w", name, err)
	}
	object, err := windows.NewNTUnicodeString(name)
	if err != nil {
		return 0, err
	}
	attributes := windows.OBJECT_ATTRIBUTES{RootDirectory: dir, ObjectName: object, Attributes: windows.OBJ_CASE_INSENSITIVE}
	attributes.Length = uint32(unsafe.Sizeof(attributes))
	var h windows.Handle
	var iosb windows.IO_STATUS_BLOCK
	err = windows.NtCreateFile(&h, access|windows.SYNCHRONIZE, &attributes, &iosb, nil, windows.FILE_ATTRIBUTE_NORMAL,
		share, disposition, options|windows.FILE_SYNCHRONOUS_IO_NONALERT|windows.FILE_OPEN_REPARSE_POINT, 0, 0)
	if err != nil {
		var status windows.NTStatus
		if errors.As(err, &status) {
			return 0, status.Errno()
		}
		return 0, err
	}
	return h, nil
}

// parentOf opens every folder of rel below root, proving each, and returns
// the last one and the file's name; create makes a missing folder. The
// caller closes the returned handle when it is not root.
func parentOf(root windows.Handle, rel string, create bool) (windows.Handle, string, error) {
	parts := strings.Split(strings.ReplaceAll(rel, `\`, "/"), "/")
	name := parts[len(parts)-1]
	if err := fileid.SafeName(name); err != nil {
		return 0, "", err
	}
	dir := root
	for _, part := range parts[:len(parts)-1] {
		disposition := uint32(windows.FILE_OPEN)
		if create {
			disposition = windows.FILE_OPEN_IF
		}
		next, err := ntOpen(dir, part, windows.READ_CONTROL|windows.FILE_LIST_DIRECTORY|windows.FILE_TRAVERSE|windows.FILE_READ_ATTRIBUTES,
			windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, disposition, windows.FILE_DIRECTORY_FILE)
		if dir != root {
			//unchecked: a read handle on a folder; the open error is the one returned
			windows.CloseHandle(dir)
		}
		if err != nil {
			return 0, "", err
		}
		dir = next
		if err := notReparse(dir, true); err != nil {
			//unchecked: a read handle on a folder; the refusal is the one returned
			windows.CloseHandle(dir)
			return 0, "", err
		}
		if err := trustedpath.CheckHandle(dir, true, recordOwners()); err != nil {
			//unchecked: a read handle on a folder; the refusal is the one returned
			windows.CloseHandle(dir)
			return 0, "", err
		}
	}
	return dir, name, nil
}

func readRelative(root stateHandle, rel string, limit int64) ([]byte, error) {
	raw := windows.Handle(root.File().Fd())
	defer runtime.KeepAlive(root)
	dir, name, err := parentOf(raw, rel, false)
	if err != nil {
		return nil, err
	}
	if dir != raw {
		defer windows.CloseHandle(dir)
	}
	h, err := ntOpen(dir, name, windows.FILE_GENERIC_READ, windows.FILE_SHARE_READ, windows.FILE_OPEN, windows.FILE_NON_DIRECTORY_FILE)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(h)
	if err := notReparse(h, false); err != nil {
		return nil, err
	}
	if err := trustedpath.CheckHandle(h, false, recordOwners()); err != nil {
		return nil, err
	}
	var out []byte
	buf := make([]byte, 64<<10)
	for {
		var n uint32
		err := windows.ReadFile(h, buf, &n, nil)
		out = append(out, buf[:n]...)
		if int64(len(out)) > limit {
			return nil, errors.New("enginefiles: record too large")
		}
		if err != nil && !errors.Is(err, windows.ERROR_HANDLE_EOF) {
			return nil, err
		}
		if n == 0 || err != nil {
			return out, nil
		}
	}
}

func writeRelative(ctx context.Context, root stateHandle, rel string, data []byte) error {
	raw := windows.Handle(root.File().Fd())
	defer runtime.KeepAlive(root)
	dir, name, err := parentOf(raw, rel, true)
	if err != nil {
		return err
	}
	if dir != raw {
		defer windows.CloseHandle(dir)
	}
	var suffix [8]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return err
	}
	tmp := name + "." + hex.EncodeToString(suffix[:]) + ".tmp"
	h, err := ntOpen(dir, tmp, windows.GENERIC_WRITE|windows.DELETE, 0, windows.FILE_CREATE, windows.FILE_NON_DIRECTORY_FILE)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	discard := func(err error) error {
		one := byte(1)
		//unchecked: the write's error is the one returned
		windows.SetFileInformationByHandle(h, windows.FileDispositionInfo, &one, 1)
		return err
	}
	for written := 0; written < len(data); {
		var n uint32
		if err := windows.WriteFile(h, data[written:], &n, nil); err != nil {
			return discard(err)
		}
		written += int(n)
	}
	if err := windows.FlushFileBuffers(h); err != nil {
		return discard(err)
	}
	// FILE_RENAME_INFORMATION through NtSetInformationFile, whose
	// RootDirectory names the held folder (the Win32 call refuses one and
	// reads a bare name against the process's current folder).
	target, err := windows.UTF16FromString(name)
	if err != nil {
		return discard(err)
	}
	target = target[:len(target)-1]
	head := int(unsafe.Offsetof(fileRenameInfo{}.FileName))
	info := make([]byte, head+2*len(target)+2)
	ri := (*fileRenameInfo)(unsafe.Pointer(&info[0]))
	ri.ReplaceIfExists = 1
	ri.RootDirectory = dir
	ri.FileNameLength = uint32(2 * len(target))
	for i, c := range target {
		binary.LittleEndian.PutUint16(info[head+2*i:], c)
	}
	// A reader may briefly deny replacement of the destination, as a
	// real-time scanner does with a file just written. Retry relative to the
	// same directory with the same exclusive staged handle until the caller's
	// context ends; a caller without a deadline gets renameHoldWait.
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, renameHoldWait)
		defer cancel()
	}
	for wait := 25 * time.Millisecond; ; wait = min(2*wait, 250*time.Millisecond) {
		var iosb windows.IO_STATUS_BLOCK
		err := windows.NtSetInformationFile(h, &iosb, &info[0], uint32(len(info)), windows.FileRenameInformation)
		if err == nil {
			return nil
		}
		var status windows.NTStatus
		if errors.As(err, &status) {
			err = status.Errno()
		}
		if !errors.Is(err, windows.ERROR_ACCESS_DENIED) && !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
			return discard(err)
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return discard(err)
		case <-timer.C:
		}
	}
}

// renameHoldWait is how long a record replacement waits out a reader that
// denies it when the caller's context carries no deadline.
const renameHoldWait = 500 * time.Millisecond

// fileRenameInfo is FILE_RENAME_INFORMATION with its name inline after it.
type fileRenameInfo struct {
	ReplaceIfExists uint32
	RootDirectory   windows.Handle
	FileNameLength  uint32
	FileName        [1]uint16
}

func removeRelative(root stateHandle, rel string) error {
	raw := windows.Handle(root.File().Fd())
	defer runtime.KeepAlive(root)
	dir, name, err := parentOf(raw, rel, false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if dir != raw {
		defer windows.CloseHandle(dir)
	}
	h, err := ntOpen(dir, name, windows.DELETE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		windows.FILE_OPEN, windows.FILE_NON_DIRECTORY_FILE)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	one := byte(1)
	return windows.SetFileInformationByHandle(h, windows.FileDispositionInfo, &one, 1)
}
