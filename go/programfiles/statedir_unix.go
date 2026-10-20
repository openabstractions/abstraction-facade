//go:build unix

package programfiles

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/openabstractions/abstraction-identity/fileid"
	"golang.org/x/sys/unix"
)

// stateHandle is the state folder's open descriptor.
type stateHandle = int

func openState(root string) (stateHandle, string, error) {
	fd, err := openUnixState(root)
	if err != nil {
		return fd, "", err
	}
	slot := stateDirectorySlot(root)
	if slot == "" {
		return fd, "", nil
	}
	duplicate, err := unix.FcntlInt(uintptr(fd), unix.F_DUPFD_CLOEXEC, 0)
	if err != nil {
		return fd, "", nil
	}
	file := os.NewFile(uintptr(duplicate), root)
	defer file.Close()
	held, err := fileid.FileKeyOf(file)
	if err != nil {
		return fd, "", nil
	}
	named, err := fileid.Resolve(context.Background(), fileid.Self, root, fileid.Options{Links: fileid.RefuseLinks})
	if err != nil || named.Key() != held || stateDirectorySlot(root) != slot {
		return fd, "", nil
	}
	return fd, slot, nil
}

// openUnixState opens root once (O_NOFOLLOW) after refusing a symbolic link on
// any folder above it, and proves the open folder: owned by this account or
// root, writable by neither group nor others. A missing root is made first.
func openUnixState(root string) (stateHandle, error) {
	if err := os.MkdirAll(root, 0o700); err != nil {
		return -1, err
	}
	for dir := filepath.Dir(root); ; dir = filepath.Dir(dir) {
		info, err := os.Lstat(dir)
		if err != nil {
			return -1, err
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			// A system link such as macOS's /var is root's; any other link
			// could send the state folder elsewhere.
			if st, ok := info.Sys().(*unix.Stat_t); !ok || st.Uid != 0 {
				return -1, fmt.Errorf("%s is a symbolic link", dir)
			}
		}
		if filepath.Dir(dir) == dir {
			break
		}
	}
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		return -1, err
	}
	fd, err := unix.Open(resolved, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, err
	}
	if err := provedFD(fd, true); err != nil {
		//unchecked: a read descriptor on the state folder; the refusal is the one returned
		unix.Close(fd)
		return -1, err
	}
	return fd, nil
}

// provedFD refuses an object another account owns or could change: ctime,
// which keys a record on POSIX, is set by no unprivileged process.
func provedFD(fd int, folder bool) error {
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return err
	}
	if (st.Mode&unix.S_IFMT == unix.S_IFDIR) != folder {
		return errors.New("it is not the kind of object expected")
	}
	if st.Uid != uint32(os.Geteuid()) && st.Uid != 0 {
		return fmt.Errorf("it is owned by uid %d", st.Uid)
	}
	if st.Mode&0o022 != 0 {
		return fmt.Errorf("group or others may write it (mode %o)", st.Mode&0o777)
	}
	return nil
}

func component(name string) error {
	if name == "" || name == "." || name == ".." || strings.Contains(name, "/") {
		return fmt.Errorf("enginefiles: %q is not one record path component", name)
	}
	return nil
}

func parentOf(root int, rel string, create bool) (int, string, error) {
	parts := strings.Split(filepath.ToSlash(rel), "/")
	dir := root
	for _, part := range parts[:len(parts)-1] {
		if err := component(part); err != nil {
			return -1, "", err
		}
		if create {
			if err := unix.Mkdirat(dir, part, 0o700); err != nil && !errors.Is(err, unix.EEXIST) {
				if dir != root {
					//unchecked: a read descriptor on a folder; the mkdir error is the one returned
					unix.Close(dir)
				}
				return -1, "", err
			}
		}
		next, err := unix.Openat(dir, part, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if dir != root {
			//unchecked: a read descriptor on a folder; the refusal is the one returned
			unix.Close(dir)
		}
		if err != nil {
			return -1, "", err
		}
		dir = next
		if err := provedFD(dir, true); err != nil {
			//unchecked: a read descriptor on a folder; the open error is the one returned
			unix.Close(dir)
			return -1, "", err
		}
	}
	name := parts[len(parts)-1]
	if err := component(name); err != nil {
		if dir != root {
			//unchecked: a read descriptor on a folder; the refusal is the one returned
			unix.Close(dir)
		}
		return -1, "", err
	}
	return dir, name, nil
}

func readRelative(root stateHandle, rel string, limit int64) ([]byte, error) {
	dir, name, err := parentOf(root, rel, false)
	if err != nil {
		return nil, err
	}
	if dir != root {
		defer unix.Close(dir)
	}
	fd, err := unix.Openat(dir, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), name)
	defer f.Close()
	if err := provedFD(fd, false); err != nil {
		return nil, err
	}
	data := make([]byte, 0, 64<<10)
	buf := make([]byte, 64<<10)
	for {
		n, err := f.Read(buf)
		data = append(data, buf[:n]...)
		if int64(len(data)) > limit {
			return nil, errors.New("enginefiles: record too large")
		}
		if errors.Is(err, io.EOF) {
			return data, nil
		}
		if err != nil {
			return nil, err
		}
	}
}

// writeRelative replaces rel at once: a rename over an open file succeeds
// here, and ctx bounds nothing.
func writeRelative(_ context.Context, root stateHandle, rel string, data []byte) error {
	dir, name, err := parentOf(root, rel, true)
	if err != nil {
		return err
	}
	if dir != root {
		defer unix.Close(dir)
	}
	var suffix [8]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return err
	}
	tmp := name + "." + hex.EncodeToString(suffix[:]) + ".tmp"
	fd, err := unix.Openat(dir, tmp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(fd), tmp)
	if _, err := f.Write(data); err != nil {
		//unchecked: the write's error is the one returned
		f.Close()
		//unchecked: removes the half-written temporary file; the write's error is the one returned
		unix.Unlinkat(dir, tmp, 0)
		return err
	}
	if err := f.Sync(); err != nil {
		//unchecked: the sync's error is the one returned
		f.Close()
		//unchecked: removes the half-written temporary file; the sync's error is the one returned
		unix.Unlinkat(dir, tmp, 0)
		return err
	}
	if err := f.Close(); err != nil {
		//unchecked: removes the temporary file; the close's error is the one returned
		unix.Unlinkat(dir, tmp, 0)
		return err
	}
	if err := unix.Renameat(dir, tmp, dir, name); err != nil {
		//unchecked: removes the temporary file; the rename's error is the one returned
		unix.Unlinkat(dir, tmp, 0)
		return err
	}
	return nil
}

func removeRelative(root stateHandle, rel string) error {
	dir, name, err := parentOf(root, rel, false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if dir != root {
		defer unix.Close(dir)
	}
	if err := unix.Unlinkat(dir, name, 0); err != nil && !errors.Is(err, unix.ENOENT) {
		return err
	}
	return nil
}
