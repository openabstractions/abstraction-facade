package packaged

import (
	"context"
	"errors"
	"strings"
	"syscall"
	"unsafe"

	identity "github.com/openabstractions/abstraction-identity"
	"golang.org/x/sys/windows"
)

var kernel = windows.NewLazySystemDLL("kernel32.dll")
var packageFamily = kernel.NewProc("GetPackageFamilyName")
var packagesByFamily = kernel.NewProc("GetPackagesByPackageFamily")
var packagePath = kernel.NewProc("GetPackagePathByFullName")

// ProcessFamily is native descriptive metadata, not process/account authority.
// Native refusal statuses, including no package identity, remain errors so the
// consuming product owner can distinguish known absence from unknown evidence.
func ProcessFamily(process windows.Handle) (string, error) {
	var size uint32
	status, _, _ := packageFamily.Call(uintptr(process), uintptr(unsafe.Pointer(&size)), 0)
	if status != 0 && status != uintptr(windows.ERROR_INSUFFICIENT_BUFFER) {
		return "", syscall.Errno(status)
	}
	if status != uintptr(windows.ERROR_INSUFFICIENT_BUFFER) || size == 0 || size > 256 {
		return "", errors.New("packaged: native process package unavailable")
	}
	buffer := make([]uint16, size)
	status, _, _ = packageFamily.Call(uintptr(process), uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&buffer[0])))
	if status != 0 {
		return "", syscall.Errno(status)
	}
	return windows.UTF16ToString(buffer), nil
}

// Registrations queries only the current account's OS registration for family.
func Registrations(ctx context.Context, familyName string) ([]Registration, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(familyName) == 0 || len(familyName) > 256 {
		return nil, errors.New("packaged: invalid family")
	}
	family, err := windows.UTF16PtrFromString(familyName)
	if err != nil {
		return nil, err
	}
	var count, size uint32
	status, _, _ := packagesByFamily.Call(uintptr(unsafe.Pointer(family)), uintptr(unsafe.Pointer(&count)), 0, uintptr(unsafe.Pointer(&size)), 0)
	if status == 0 && count == 0 {
		return nil, nil
	}
	if status != uintptr(windows.ERROR_INSUFFICIENT_BUFFER) || count == 0 || count > 16 || size == 0 || size > 8192 {
		return nil, errors.New("packaged: registered product inventory unavailable")
	}
	pointers := make([]*uint16, count)
	buffer := make([]uint16, size)
	status, _, _ = packagesByFamily.Call(uintptr(unsafe.Pointer(family)), uintptr(unsafe.Pointer(&count)), uintptr(unsafe.Pointer(&pointers[0])), uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&buffer[0])))
	if status != 0 {
		return nil, syscall.Errno(status)
	}
	if int(count) > len(pointers) || int(size) > len(buffer) {
		return nil, errors.New("packaged: registered product inventory changed")
	}
	var result []Registration
	for _, pointer := range pointers[:count] {
		name, err := bufferString(buffer, pointer)
		if err != nil {
			return nil, err
		}
		if !mainPackage(name) {
			continue
		}
		actual, ok := identity.PackageFamily(name)
		if !ok || !strings.EqualFold(actual, familyName) {
			return nil, errors.New("packaged: registered product family changed")
		}
		path, err := registeredPath(name)
		if err != nil {
			return nil, err
		}
		result = append(result, Registration{Name: name, Family: actual, Path: path})
	}
	return result, ctx.Err()
}

func bufferString(buffer []uint16, pointer *uint16) (string, error) {
	if len(buffer) == 0 || pointer == nil {
		return "", errors.New("packaged: empty native metadata")
	}
	base, address := uintptr(unsafe.Pointer(&buffer[0])), uintptr(unsafe.Pointer(pointer))
	if address < base || (address-base)%2 != 0 || (address-base)/2 >= uintptr(len(buffer)) {
		return "", errors.New("packaged: invalid native metadata span")
	}
	start := int((address - base) / 2)
	for end := start; end < len(buffer); end++ {
		if buffer[end] == 0 {
			return windows.UTF16ToString(buffer[start:end]), nil
		}
	}
	return "", errors.New("packaged: unterminated native metadata")
}

func registeredPath(name string) (string, error) {
	input, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return "", err
	}
	var size uint32
	status, _, _ := packagePath.Call(uintptr(unsafe.Pointer(input)), uintptr(unsafe.Pointer(&size)), 0)
	if status != uintptr(windows.ERROR_INSUFFICIENT_BUFFER) || size == 0 || size > 32768 {
		return "", errors.New("packaged: registered location unavailable")
	}
	buffer := make([]uint16, size)
	status, _, _ = packagePath.Call(uintptr(unsafe.Pointer(input)), uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&buffer[0])))
	if status != 0 {
		return "", syscall.Errno(status)
	}
	return windows.UTF16ToString(buffer), nil
}

// mainPackage reports a full name, Name_Version_Architecture_ResourceId_
// PublisherId, with no resource ID: resource packages and bundles share their
// main package's family and hold no programs.
func mainPackage(fullName string) bool {
	parts := strings.Split(fullName, "_")
	return len(parts) == 5 && parts[3] == ""
}
