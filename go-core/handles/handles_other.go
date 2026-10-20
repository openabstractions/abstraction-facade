//go:build !windows

package handles

import (
	"os"
	"strconv"
	"strings"
	"syscall"
)

const (
	fGetSeals   = 1034
	fSealShrink = 0x0002
	fSealGrow   = 0x0004
	fSealWrite  = 0x0008
)

func mapReadonly(handle int64, kind string, offset, length int64) (*View, error) {
	if handle > 0x7fffffff {
		return nil, refuse("handle", "descriptor %d", handle)
	}
	fd := int(handle)
	var st syscall.Stat_t
	if err := syscall.Fstat(fd, &st); err != nil {
		return nil, refuse("handle", "fstat: %v", err)
	}
	if st.Mode&syscall.S_IFMT != syscall.S_IFREG {
		return nil, refuse("handle", "not a regular file or memory object")
	}
	flags, err := fcntl(fd, syscall.F_GETFL, 0)
	if err != nil {
		return nil, refuse("handle", "F_GETFL: %v", err)
	}
	if flags&syscall.O_ACCMODE != syscall.O_RDONLY {
		return nil, refuse("writable", "the descriptor is open for writing")
	}
	switch kind {
	case "memfd":
		link, err := os.Readlink("/proc/self/fd/" + strconv.Itoa(fd))
		if err != nil || !strings.HasPrefix(link, "/memfd:") {
			return nil, refuse("handle", "no memfd")
		}
		seals, err := fcntl(fd, fGetSeals, 0)
		if err != nil {
			return nil, refuse("handle", "F_GET_SEALS: %v", err)
		}
		if need := fSealWrite | fSealGrow | fSealShrink; seals&need != need {
			return nil, refuse("writable", "the memory object is not sealed")
		}
	case "file":
	default:
		return nil, refuse("handle", "no %s object on this platform", kind)
	}
	if offset+length > st.Size {
		return nil, refuse("size", "%d bytes at %d of %d", length, offset, st.Size)
	}
	page := int64(os.Getpagesize())
	start := offset - offset%page
	b, err := syscall.Mmap(fd, start, int(offset+length-start), syscall.PROT_READ, syscall.MAP_SHARED)
	if err != nil {
		return nil, refuse("map", "mmap: %v", err)
	}
	//unchecked: an unmap of a mapping this package made fails only on a bad address
	return &View{data: b[offset-start:], unmap: func() { syscall.Munmap(b) }}, nil
}

func fcntl(fd, cmd, arg int) (int, error) {
	r, _, e := syscall.Syscall(syscall.SYS_FCNTL, uintptr(fd), uintptr(cmd), uintptr(arg))
	if e != 0 {
		return 0, e
	}
	return int(r), nil
}

func readHandle(handle int64, p []byte) (int, error) {
	if handle > 0x7fffffff {
		return 0, syscall.EBADF
	}
	for {
		n, err := syscall.Read(int(handle), p)
		if err == syscall.EINTR {
			continue
		}
		if n < 0 {
			n = 0
		}
		return n, err
	}
}

func noInherit(handle int64) error {
	if handle > 0x7fffffff {
		return refuse("handle", "descriptor %d", handle)
	}
	if _, err := fcntl(int(handle), syscall.F_SETFD, syscall.FD_CLOEXEC); err != nil {
		return refuse("handle", "%v", err)
	}
	return nil
}

// canonical: the kernel reads a descriptor as an int.
func canonical(handle int64) bool { return handle >= 0 && handle <= 0x7fffffff }

func closeHandle(handle int64) {
	if handle <= 0x7fffffff {
		//unchecked: a descriptor the document named may already be gone
		syscall.Close(int(handle))
	}
}
