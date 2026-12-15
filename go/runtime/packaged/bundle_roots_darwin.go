//go:build darwin && cgo

package packaged

/*
#cgo LDFLAGS: -framework CoreFoundation -framework CoreServices
#include <stdlib.h>
#include <CoreFoundation/CoreFoundation.h>
#include <CoreServices/CoreServices.h>
*/
import "C"

import (
	"errors"
	"unsafe"

	identity "github.com/openabstractions/abstraction-identity"
)

// bundleProgramCarries checks a held program against the Developer ID
// Application requirement of team and signing identifier.
var bundleProgramCarries = identity.HeldFileHasTeamIdentifier

// bundleRoots lists the folders of the bundles Launch Services registers
// for bundleID, in its order.
func bundleRoots(bundleID string) ([]string, error) {
	cid := C.CString(bundleID)
	defer C.free(unsafe.Pointer(cid))
	id := C.CFStringCreateWithCString(C.kCFAllocatorDefault, cid, C.kCFStringEncodingUTF8)
	if id == 0 {
		return nil, errors.New("packaged: the bundle id could not be read")
	}
	defer C.CFRelease(C.CFTypeRef(id))
	urls := C.LSCopyApplicationURLsForBundleIdentifier(id, nil)
	if urls == 0 {
		return nil, nil
	}
	defer C.CFRelease(C.CFTypeRef(urls))
	n := int(C.CFArrayGetCount(urls))
	roots := make([]string, 0, n)
	var buf [4096]C.UInt8
	for i := 0; i < n; i++ {
		u := C.CFURLRef(C.CFArrayGetValueAtIndex(urls, C.CFIndex(i)))
		if C.CFURLGetFileSystemRepresentation(u, C.Boolean(1), &buf[0], C.CFIndex(len(buf))) == 0 {
			continue
		}
		roots = append(roots, C.GoString((*C.char)(unsafe.Pointer(&buf[0]))))
	}
	return roots, nil
}
