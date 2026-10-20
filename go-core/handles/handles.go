// Package handles is the Go shared language runtime's handle primitives
// (idl/LANGUAGE.md DEF-A14; idl/EXCEPTIONS.md, class E2): read one document
// from an inherited handle, keep a handle from children, and map a sealed
// object read-only. A generated receiver takes Ops as its HandleOps:
//
//	got, err := loan.ReceiveLoan(n, handles.Ops{})
//
// It names no capability; the receiver decides what a document means.
package handles

import "fmt"

// Error is a refused primitive. Word is handle, writable, size, map or
// document, the words a generated receiver reports.
type Error struct {
	Word   string
	Detail string
}

func (e *Error) Error() string {
	if e.Detail == "" {
		return "handles: " + e.Word
	}
	return "handles: " + e.Word + ": " + e.Detail
}

// HandleWord answers the receiver's word for this refusal.
func (e *Error) HandleWord() string { return e.Word }

func refuse(word, format string, args ...any) *Error {
	return &Error{Word: word, Detail: fmt.Sprintf(format, args...)}
}

// Ops is this process's handle primitives: HANDLE values on Windows, file
// descriptors elsewhere.
type Ops struct{}

// View is one read-only mapping.
type View struct {
	data  []byte
	unmap func()
}

// Bytes answers the mapped bytes. Writing them faults.
func (v *View) Bytes() []byte { return v.data }

// Unmap releases the mapping; a second call does nothing.
func (v *View) Unmap() {
	if v.unmap != nil {
		v.unmap()
		v.unmap = nil
	}
	v.data = nil
}

// A handle value is canonical when this process can hold a handle by it: on
// Windows its two low bits are clear (the kernel ignores them, so h|1 to h|3
// alias h), elsewhere it fits an int. Every primitive treats another value
// as naming no handle: NoInherit and MapReadonly refuse it, and Close and
// ReadDocument close nothing for it. A document that names one handle by two
// values then cannot have it closed twice.

// ReadDocument reads until the stream ends, at most limit bytes, and closes
// handle in every case.
func (Ops) ReadDocument(handle int64, limit int) ([]byte, error) {
	if !canonical(handle) {
		return nil, refuse("document", "handle %d", handle)
	}
	defer closeHandle(handle)
	if limit < 1 {
		return nil, refuse("document", "handle %d, limit %d", handle, limit)
	}
	buf := make([]byte, 0, min(limit, 1<<16))
	chunk := make([]byte, 1<<16)
	for {
		want := min(len(chunk), limit+1-len(buf))
		n, err := readHandle(handle, chunk[:want])
		buf = append(buf, chunk[:n]...)
		if len(buf) > limit {
			return nil, refuse("document", "longer than %d bytes", limit)
		}
		if err != nil {
			return nil, refuse("document", "%v", err)
		}
		if n == 0 {
			return buf, nil
		}
	}
}

// NoInherit keeps handle from this process's children.
func (Ops) NoInherit(handle int64) error {
	if !canonical(handle) {
		return refuse("handle", "handle %d", handle)
	}
	return noInherit(handle)
}

// MapReadonly checks the object handle names against kind (section on
// Windows, memfd on Linux, file anywhere), refuses one this process could
// write or raise to writing and a range past its size, and maps
// offset..offset+length read-only. The mapping outlives the handle.
func (Ops) MapReadonly(handle int64, kind string, offset, length int64) (interface {
	Bytes() []byte
	Unmap()
}, error) {
	if !canonical(handle) {
		return nil, refuse("handle", "handle %d", handle)
	}
	if offset < 0 || length < 1 || offset > 1<<63-1-length {
		return nil, refuse("size", "%d bytes at %d", length, offset)
	}
	v, err := mapReadonly(handle, kind, offset, length)
	if err != nil {
		return nil, err
	}
	return v, nil
}

// Close closes handle.
func (Ops) Close(handle int64) {
	if canonical(handle) {
		closeHandle(handle)
	}
}
