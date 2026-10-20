//go:build windows && (amd64 || arm64)

package appmodelhost

import (
	"fmt"
	"golang.org/x/sys/windows"
	"path/filepath"
	"reflect"
	"runtime"
	"syscall"
	"unsafe"
)

type span struct {
	data unsafe.Pointer
	size uintptr
}
type buffer struct {
	data     unsafe.Pointer
	capacity uintptr
	size     uintptr
}
type nativeError struct {
	word   uintptr
	offset uintptr
}
type event struct {
	kind                             uint32
	padding                          uint32
	context, call, request, callback uint64
}
type host struct {
	dll            windows.Handle
	model, session uintptr
	procs          map[string]uintptr
}

func bytesOf(raw []byte) span {
	if len(raw) == 0 {
		return span{}
	}
	return span{unsafe.Pointer(&raw[0]), uintptr(len(raw))}
}
func (h *host) invoke(name string, args ...any) uintptr {
	var pins runtime.Pinner
	defer pins.Unpin()
	words := make([]uintptr, len(args))
	for i, arg := range args {
		if value, ok := arg.(uintptr); ok {
			words[i] = value
			continue
		}
		pins.Pin(arg)
		switch value := arg.(type) {
		case *span:
			if value.data != nil {
				pins.Pin(value.data)
			}
		case *buffer:
			if value.data != nil {
				pins.Pin(value.data)
			}
		}
		words[i] = reflect.ValueOf(arg).Pointer()
	}
	r, _, _ := syscall.SyscallN(h.procs[name], words...)
	runtime.KeepAlive(args)
	return r
}
func checked(status uintptr) error {
	if status != 0 {
		return fmt.Errorf("native AppModel status %d", status)
	}
	return nil
}

func nativePlatformError() error { return nil }

func openNative(library, instanceID, name, version string) (result nativeHost, err error) {
	if !filepath.IsAbs(library) {
		return nil, fmt.Errorf("AppModel library must be absolute")
	}
	dll, err := windows.LoadLibraryEx(library, 0, windows.LOAD_LIBRARY_SEARCH_DLL_LOAD_DIR|windows.LOAD_LIBRARY_SEARCH_SYSTEM32)
	if err != nil {
		return nil, err
	}
	h := &host{dll: dll, procs: map[string]uintptr{}}
	defer func() {
		if err != nil {
			h.close()
		}
	}()
	for _, name := range []string{"abi_version", "default_bounds", "create_p", "close", "destroy", "next", "session_create_p", "session_receive_p", "session_accept_p", "session_next", "session_retire", "session_destroy"} {
		address, e := windows.GetProcAddress(dll, "oa_appmodel_"+name)
		if e != nil {
			return nil, e
		}
		h.procs[name] = address
	}
	if h.invoke("abi_version") != 2 {
		return nil, fmt.Errorf("AppModel ABI2 required")
	}
	bounds, e := h.output("default_bounds")
	if e != nil {
		return nil, e
	}
	instance := []byte(instanceID)
	extensions := []byte("[]")
	a, b, c := bytesOf(instance), bytesOf(bounds), bytesOf(extensions)
	var detail nativeError
	if e = checked(h.invoke("create_p", &a, &b, &c, &h.model, &detail)); e != nil {
		return nil, e
	}
	runtime.KeepAlive(instance)
	runtime.KeepAlive(bounds)
	runtime.KeepAlive(extensions)
	n, v := []byte(name), []byte(version)
	ns, vs := bytesOf(n), bytesOf(v)
	if e = checked(h.invoke("session_create_p", h.model, &ns, &vs, &h.session)); e != nil {
		return nil, e
	}
	runtime.KeepAlive(n)
	runtime.KeepAlive(v)
	return h, nil
}

// Output buffers are caller-owned, bounded and copied before the next native call.
func (h *host) output(name string, args ...any) ([]byte, error) {
	raw := make([]byte, 4096)
	for attempts := 0; attempts < 2; attempts++ {
		b := buffer{data: unsafe.Pointer(&raw[0]), capacity: uintptr(len(raw))}
		status := h.invoke(name, append(args, &b)...)
		runtime.KeepAlive(raw)
		if status == 1 {
			return nil, nil
		}
		if status == 2 {
			if b.size == 0 || b.size > FrameLimit {
				return nil, fmt.Errorf("native AppModel output exceeds limit")
			}
			raw = make([]byte, b.size)
			continue
		}
		if err := checked(status); err != nil {
			return nil, err
		}
		if b.size > uintptr(len(raw)) {
			return nil, fmt.Errorf("native AppModel buffer length")
		}
		return append([]byte(nil), raw[:b.size]...), nil
	}
	return nil, fmt.Errorf("native AppModel unstable output size")
}
func (h *host) receive(ticket uint64, raw []byte) error {
	s := bytesOf(raw)
	var responding int32
	err := checked(h.invoke("session_receive_p", h.session, uintptr(ticket), &s, &responding))
	runtime.KeepAlive(raw)
	return err
}
func (h *host) drain() ([][]byte, error) {
	var frames [][]byte
	for count := 0; count < 4096; count++ {
		var ev event
		var detail nativeError
		raw := make([]byte, FrameLimit)
		b := buffer{data: unsafe.Pointer(&raw[0]), capacity: uintptr(len(raw))}
		status := h.invoke("next", h.model, &ev, &b, &detail)
		runtime.KeepAlive(raw)
		if status == 1 {
			break
		}
		if err := checked(status); err != nil {
			return nil, err
		}
		if b.size > uintptr(len(raw)) {
			return nil, fmt.Errorf("native AppModel event exceeds limit")
		}
		s := bytesOf(raw[:b.size])
		var consumed int32
		var ticket uint64
		if err := checked(h.invoke("session_accept_p", h.session, &ev, &s, &consumed, &ticket)); err != nil {
			return nil, err
		}
		runtime.KeepAlive(raw)
		if consumed == 0 {
			return nil, fmt.Errorf("empty host received unexpected callback %d", ev.kind)
		}
		if count == 4095 {
			return nil, fmt.Errorf("native AppModel event bound exceeded")
		}
	}
	for count := 0; count < 4096; count++ {
		var ticket uint64
		raw, err := h.output("session_next", h.session, &ticket)
		if err != nil {
			return nil, err
		}
		if raw == nil && ticket == 0 {
			return frames, nil
		}
		if len(raw) > 0 {
			frames = append(frames, raw)
		}
	}
	return nil, fmt.Errorf("native AppModel frame bound exceeded")
}
func (h *host) close() error {
	if h.session != 0 {
		if err := checked(h.invoke("session_retire", h.session)); err != nil {
			return err
		}
		if err := checked(h.invoke("session_destroy", h.session)); err != nil {
			return err
		}
		h.session = 0
	}
	if h.model != 0 {
		var detail nativeError
		if err := checked(h.invoke("close", h.model, &detail)); err != nil {
			return err
		}
		if err := checked(h.invoke("destroy", h.model)); err != nil {
			return err
		}
		h.model = 0
	}
	if h.dll != 0 {
		if err := windows.FreeLibrary(h.dll); err != nil {
			return err
		}
		h.dll = 0
	}
	return nil
}
