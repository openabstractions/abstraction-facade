//go:build windows

package programfiles

import (
	"encoding/binary"
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

// fsctlQueryUSNJournal is CTL_CODE(FILE_DEVICE_FILE_SYSTEM, 61,
// METHOD_BUFFERED, FILE_ANY_ACCESS).
const fsctlQueryUSNJournal = 0x000900f4

// journal reads the ID of the change journal of the held file's volume. A
// journal deleted and made anew has another ID. ok is false when the
// volume keeps no journal or the read fails.
func (h *Handle) journal() (uint64, bool) {
	var n uint32
	var data [80]byte
	if err := windows.DeviceIoControl(h.h, fsctlQueryUSNJournal, nil, 0, &data[0], uint32(len(data)), &n, nil); err != nil || n < 8 {
		return 0, false
	}
	return binary.LittleEndian.Uint64(data[:8]), true
}

// local reports whether the held file lies on a local volume, read from its
// handle: Windows answers FILE_REMOTE_PROTOCOL_INFO only for a file on a
// network file system, and refuses the class with ERROR_INVALID_PARAMETER
// for a local one. Any other answer counts as a network volume.
func (h *Handle) local() bool {
	var info [116]byte
	err := h.info(windows.FileRemoteProtocolInfo, unsafe.Pointer(&info[0]), uintptr(len(info)))
	return errors.Is(err, windows.ERROR_INVALID_PARAMETER)
}

// fileIoPriorityHintInfo is FILE_IO_PRIORITY_HINT_INFO.
type fileIoPriorityHintInfo struct{ PriorityHint uint32 }

// lowPriority asks Windows to serve the held file's reads at low I/O
// priority. A refusal leaves the normal priority.
func (h *Handle) lowPriority() {
	hint := fileIoPriorityHintInfo{PriorityHint: 1} // IoPriorityHintLow
	//unchecked: the priority is a hint; the reads work at any priority
	windows.SetFileInformationByHandle(h.h, windows.FileIoPriorityHintInfo, (*byte)(unsafe.Pointer(&hint)), uint32(unsafe.Sizeof(hint)))
}
