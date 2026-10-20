package readyhint

import (
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestRuntimeReadyPendingBroadcastSurvivesWriterLoss(t *testing.T) {
	c := testRuntimeReadyChannel(t)
	// Retain the prior generation's latch across both publications. Its
	// signaled state stays set, including when a new watcher arms.
	oldEvent, err := c.openEvent(runtimeReadyInitial)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = windows.CloseHandle(oldEvent) })
	before := watchRuntimeReadyForTest(t, c)
	interrupted, err := nextReadyGeneration()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.write(t.Context(), interrupted, runtimeReadyInitial); err != nil {
		t.Fatal(err)
	}
	if state, err := windows.WaitForSingleObject(oldEvent, 0); err != nil || state != uint32(windows.WAIT_TIMEOUT) {
		t.Fatalf("interrupted publication has no broadcast: state %d, %v", state, err)
	}
	during := watchRuntimeReadyForTest(t, c)
	if err := c.publish(t.Context()); err != nil {
		t.Fatal(err)
	}
	awaitRuntimeReadyForTest(t, before)
	awaitRuntimeReadyForTest(t, during)
	if state, err := windows.WaitForSingleObject(oldEvent, 0); err != nil || state != windows.WAIT_OBJECT_0 {
		t.Fatalf("prior latch stayed set: state %d, %v", state, err)
	}
	current, pending, err := c.read(t.Context())
	if err != nil || current == interrupted || pending != "" {
		t.Fatalf("publication did not commit a new generation: %q, %q, %v", current, pending, err)
	}
	currentEvent, err := c.openEvent(current)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = windows.CloseHandle(currentEvent) })
	if state, err := windows.WaitForSingleObject(currentEvent, 0); err != nil || state != uint32(windows.WAIT_TIMEOUT) {
		t.Fatalf("new latch started signaled: state %d, %v", state, err)
	}
}

// A lower-integrity process of the same account can create the exact latch
// name first with the expected owner and DACL. Its Low label lets it keep a
// signalling handle, so both participants refuse that latch.
func TestRuntimeReadyRefusesLowerIntegrityLatch(t *testing.T) {
	c := testRuntimeReadyChannel(t)
	sid, err := currentUserSID()
	if err != nil {
		t.Fatal(err)
	}
	squatted, err := windows.SecurityDescriptorFromString("O:" + sid +
		"D:P(A;;0x1f0003;;;" + sid + ")(A;;0x1f0003;;;SY)S:(ML;;NW;;;LW)")
	if err != nil {
		t.Fatal(err)
	}
	attr := windows.SecurityAttributes{
		Length:             uint32(unsafe.Sizeof(windows.SecurityAttributes{})),
		SecurityDescriptor: squatted,
	}
	name, err := windows.UTF16PtrFromString(`Local\OpenAbstractionsReady-` + c.name + "-" + runtimeReadyInitial)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateEvent(&attr, 1, 0, name)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = windows.CloseHandle(h) })
	if ev, err := c.openEvent(runtimeReadyInitial); err == nil {
		_ = windows.CloseHandle(ev)
		t.Fatal("a Low-labeled latch with the expected owner and DACL was trusted")
	}
	if _, _, err := c.watch(t.Context()); err == nil {
		t.Fatal("a watcher armed on a Low-labeled latch")
	}
	// The control: an unlabeled latch from this process stays accepted.
	next, err := nextReadyGeneration()
	if err != nil {
		t.Fatal(err)
	}
	own, err := c.openEvent(next)
	if err != nil {
		t.Fatal(err)
	}
	_ = windows.CloseHandle(own)
}
