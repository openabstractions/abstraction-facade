package packaged

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	identity "github.com/openabstractions/abstraction-identity"
	"golang.org/x/sys/windows"
)

var packagedApplicationID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

type packagedActivationCalls struct {
	initialize   func() error
	uninitialize func()
	create       func(*windows.GUID, *windows.GUID, *unsafe.Pointer) uintptr
	release      func(uintptr, unsafe.Pointer)
	activate     func(uintptr, unsafe.Pointer, *uint16, *uint16, uint32, *uint32) uintptr
}

// ActivateApplication is Windows provider support for a person-operated
// action. Its owner must select a current-user registered AUMID from trusted
// package facts. Activation always uses empty arguments and returns the OS PID.
func ActivateApplication(ctx context.Context, app string) (uint32, error) {
	create := windows.NewLazySystemDLL("ole32.dll").NewProc("CoCreateInstance")
	return activatePackagedApplication(ctx, app, packagedActivationCalls{
		initialize:   func() error { return windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED) },
		uninitialize: windows.CoUninitialize,
		create: func(clsid, iid *windows.GUID, object *unsafe.Pointer) uintptr {
			status, _, _ := create.Call(uintptr(unsafe.Pointer(clsid)), 0, 4, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(object)))
			return status
		},
		release: func(method uintptr, object unsafe.Pointer) {
			syscall.SyscallN(method, uintptr(object))
		},
		activate: func(method uintptr, object unsafe.Pointer, target, arguments *uint16, options uint32, pid *uint32) uintptr {
			status, _, _ := syscall.SyscallN(method, uintptr(object), uintptr(unsafe.Pointer(target)), uintptr(unsafe.Pointer(arguments)), uintptr(options), uintptr(unsafe.Pointer(pid)))
			return status
		},
	})
}

func activatePackagedApplication(ctx context.Context, app string, api packagedActivationCalls) (uint32, error) {
	family, id, ok := strings.Cut(app, "!")
	if !ok || !identity.ValidSubjectProgram(identity.PackagedProgramPrefix+family) || !packagedApplicationID.MatchString(id) {
		return 0, errors.New("registered product activation identity refused")
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := api.initialize(); err != nil && err != syscall.Errno(1) {
		return 0, err
	}
	defer api.uninitialize()
	clsid := windows.GUID{Data1: 0x45ba127d, Data2: 0x10a8, Data3: 0x46ea, Data4: [8]byte{0x8a, 0xb7, 0x56, 0xea, 0x90, 0x78, 0x94, 0x3c}}
	iid := windows.GUID{Data1: 0x2e941141, Data2: 0x7f97, Data3: 0x4756, Data4: [8]byte{0xba, 0x1d, 0x9d, 0xec, 0xde, 0x89, 0x4a, 0x3d}}
	var object unsafe.Pointer
	var pin runtime.Pinner
	defer pin.Unpin()
	pin.Pin(&clsid)
	pin.Pin(&iid)
	pin.Pin(&object)
	status := api.create(&clsid, &iid, &object)
	if int32(status) < 0 {
		return 0, fmt.Errorf("registered product activation unavailable: %#x", uint32(status))
	}
	if object == nil {
		return 0, errors.New("registered product activation returned no object")
	}
	table := *(*unsafe.Pointer)(object)
	if table == nil {
		return 0, errors.New("registered product activation returned no interface")
	}
	release := *(*uintptr)(unsafe.Add(table, 2*int(unsafe.Sizeof(uintptr(0)))))
	defer api.release(release, object)
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	target, err := windows.UTF16PtrFromString(app)
	if err != nil {
		return 0, err
	}
	pin.Pin(target)
	var pid uint32
	pin.Pin(&pid)
	method := *(*uintptr)(unsafe.Add(table, 3*int(unsafe.Sizeof(uintptr(0)))))
	// IApplicationActivationManager::ActivateApplication: optional arguments NULL,
	// AO_NOERRORUI only. No task, prompt, URI or caller string enters arguments.
	status = api.activate(method, object, target, nil, 2, &pid)
	if int32(status) < 0 {
		return 0, fmt.Errorf("registered product activation failed: %#x", uint32(status))
	}
	if pid == 0 {
		return 0, errors.New("registered product activation returned no PID")
	}
	return pid, nil
}
