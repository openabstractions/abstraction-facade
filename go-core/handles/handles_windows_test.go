package handles

import (
	"testing"

	"golang.org/x/sys/windows"
)

// The kernel ignores a HANDLE value's two low bits: h|1, h|2 and h|3 name h.
// The primitives take only the canonical value, so a document naming one
// handle by two values cannot have it closed twice or closed through a value
// it never named.
func TestAliasValuesNameNoHandle(t *testing.T) {
	ev, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(ev)
	open := func() bool {
		// A zero mask changes nothing and succeeds on an open handle only.
		return windows.SetHandleInformation(ev, 0, 0) == nil
	}
	var ops Ops
	for low := int64(1); low <= 3; low++ {
		alias := int64(ev) | low
		if err := ops.NoInherit(alias); err == nil || err.(*Error).Word != "handle" {
			t.Fatalf("NoInherit(%#x) = %v, want the word handle", alias, err)
		}
		if _, err := ops.MapReadonly(alias, "section", 0, 1); err == nil || err.(*Error).Word != "handle" {
			t.Fatalf("MapReadonly(%#x) = %v, want the word handle", alias, err)
		}
		ops.Close(alias)
		if !open() {
			t.Fatalf("Close(%#x) closed handle %#x", alias, ev)
		}
		if _, err := ops.ReadDocument(alias, 16); err == nil {
			t.Fatalf("ReadDocument(%#x) read a document", alias)
		}
		if !open() {
			t.Fatalf("ReadDocument(%#x) closed handle %#x", alias, ev)
		}
	}
	if err := ops.NoInherit(int64(ev)); err != nil {
		t.Fatalf("NoInherit of the canonical value: %v", err)
	}
	ops.Close(int64(ev))
	if open() {
		t.Fatal("Close of the canonical value left the handle open")
	}
}
