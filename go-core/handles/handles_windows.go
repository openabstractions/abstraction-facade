package handles

import (
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	ntdll          = windows.NewLazySystemDLL("ntdll.dll")
	ntQueryObject  = ntdll.NewProc("NtQueryObject")
	ntQuerySection = ntdll.NewProc("NtQuerySection")
)

const (
	sectionQuery      = 0x0001
	sectionMapWrite   = 0x0002
	sectionMapRead    = 0x0004
	sectionMapExecute = 0x0008
	sectionExtendSize = 0x0010
	secFile           = 0x00800000
	fileWriteData     = 0x0002
	fileAppendData    = 0x0004
)

type objectBasic struct {
	Attributes    uint32
	GrantedAccess uint32
	HandleCount   uint32
	PointerCount  uint32
	Reserved      [10]uint32
}

type sectionBasic struct {
	BaseAddress          uintptr
	AllocationAttributes uint32
	MaximumSize          int64
}

// objectType answers "Section", "File" or "" for h, with its granted access.
func objectType(h windows.Handle) (string, uint32) {
	var basic objectBasic
	var got uint32
	if r, _, _ := ntQueryObject.Call(uintptr(h), 0, uintptr(unsafe.Pointer(&basic)), unsafe.Sizeof(basic), uintptr(unsafe.Pointer(&got))); int32(r) < 0 {
		return "", 0
	}
	raw := make([]uint64, 128) // 1 KiB, aligned for the UNICODE_STRING it starts with
	if r, _, _ := ntQueryObject.Call(uintptr(h), 2, uintptr(unsafe.Pointer(&raw[0])), uintptr(len(raw)*8), uintptr(unsafe.Pointer(&got))); int32(r) < 0 {
		return "", 0
	}
	name := (*windows.NTUnicodeString)(unsafe.Pointer(&raw[0]))
	return name.String(), basic.GrantedAccess
}

// raisable reports whether this process can open h's object with access.
func raisable(h windows.Handle, access uint32) bool {
	self := windows.CurrentProcess()
	var dup windows.Handle
	if windows.DuplicateHandle(self, h, self, &dup, access, false, 0) != nil {
		return false
	}
	//unchecked: the probe's duplicate is closed at once
	windows.CloseHandle(dup)
	return true
}

func mapReadonly(handle int64, kind string, offset, length int64) (*View, error) {
	h := windows.Handle(uintptr(handle))
	typ, granted := objectType(h)
	var size int64
	mapping := h
	switch {
	case typ == "Section" && (kind == "section" || kind == "file"):
		if granted&(sectionMapWrite|sectionMapExecute|sectionExtendSize|windows.WRITE_DAC|windows.WRITE_OWNER) != 0 {
			return nil, refuse("writable", "the section handle maps for writing")
		}
		if granted&sectionMapRead == 0 || granted&sectionQuery == 0 {
			return nil, refuse("handle", "the section handle cannot map for reading")
		}
		var sb sectionBasic
		var got uintptr
		if r, _, _ := ntQuerySection.Call(uintptr(h), 0, uintptr(unsafe.Pointer(&sb)), unsafe.Sizeof(sb), uintptr(unsafe.Pointer(&got))); int32(r) < 0 {
			return nil, refuse("handle", "section query")
		}
		// A section is pagefile-backed; a file is a file-backed section.
		if (kind == "section") == (sb.AllocationAttributes&secFile != 0) {
			return nil, refuse("handle", "the section's backing is not %s", kind)
		}
		if raisable(h, sectionMapWrite) || raisable(h, windows.WRITE_DAC) {
			return nil, refuse("writable", "the section is not sealed")
		}
		size = sb.MaximumSize
	case typ == "File" && kind == "file":
		if granted&(fileWriteData|fileAppendData|windows.WRITE_DAC|windows.WRITE_OWNER|windows.DELETE) != 0 {
			return nil, refuse("writable", "the file handle allows writing")
		}
		var fi windows.ByHandleFileInformation
		if err := windows.GetFileInformationByHandle(h, &fi); err != nil {
			return nil, refuse("handle", "file size: %v", err)
		}
		size = int64(fi.FileSizeHigh)<<32 | int64(fi.FileSizeLow)
		mapping = 0
	default:
		return nil, refuse("handle", "a %q handle is no %s", typ, kind)
	}
	if offset+length > size {
		return nil, refuse("size", "%d bytes at %d of %d", length, offset, size)
	}
	if mapping == 0 {
		m, err := windows.CreateFileMapping(h, nil, windows.PAGE_READONLY, 0, 0, nil)
		if err != nil {
			return nil, refuse("map", "file mapping: %v", err)
		}
		//unchecked: the view keeps the mapping's object alive
		defer windows.CloseHandle(m)
		mapping = m
	}
	// Windows' allocation granularity is 64 KiB on every architecture it runs on.
	start := offset - offset%(64<<10)
	n := offset + length - start
	addr, err := windows.MapViewOfFile(mapping, windows.FILE_MAP_READ, uint32(start>>32), uint32(start), uintptr(n))
	if err != nil {
		return nil, refuse("map", "MapViewOfFile: %v", err)
	}
	// addr is memory the kernel mapped, outside Go's heap.
	all := unsafe.Slice((*byte)(*(*unsafe.Pointer)(unsafe.Pointer(&addr))), n)
	//unchecked: an unmap of a view this package made fails only on a bad address
	return &View{data: all[offset-start:], unmap: func() { windows.UnmapViewOfFile(addr) }}, nil
}

func readHandle(handle int64, p []byte) (int, error) {
	var got uint32
	err := windows.ReadFile(windows.Handle(uintptr(handle)), p, &got, nil)
	if errors.Is(err, windows.ERROR_BROKEN_PIPE) || errors.Is(err, windows.ERROR_HANDLE_EOF) {
		return int(got), nil
	}
	return int(got), err
}

func noInherit(handle int64) error {
	if err := windows.SetHandleInformation(windows.Handle(uintptr(handle)), windows.HANDLE_FLAG_INHERIT, 0); err != nil {
		return refuse("handle", "%v", err)
	}
	return nil
}

// canonical: the kernel ignores a HANDLE value's two low bits.
func canonical(handle int64) bool { return handle >= 0 && handle&3 == 0 }

func closeHandle(handle int64) {
	//unchecked: a handle the document named may already be gone; closing is best effort
	windows.CloseHandle(windows.Handle(uintptr(handle)))
}
