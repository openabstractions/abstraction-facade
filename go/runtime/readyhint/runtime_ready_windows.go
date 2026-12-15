package readyhint

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"path/filepath"
	"unsafe"

	"github.com/openabstractions/abstraction-storage/go/layout"
	"golang.org/x/sys/windows"
)

func currentUserSID() (string, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", fmt.Errorf("bootstrap: process user identity unavailable: %w", err)
	}
	return user.User.Sid.String(), nil
}

// runtimeReadyChannelOf keys the event and marker by session, account and
// the whole endpoint.
func runtimeReadyChannelOf(endpoint string) (runtimeReadyChannel, error) {
	var session uint32
	if err := windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &session); err != nil {
		return runtimeReadyChannel{}, err
	}
	sid, err := currentUserSID()
	if err != nil {
		return runtimeReadyChannel{}, err
	}
	folder, err := runtimeReadyFolder()
	if err != nil {
		return runtimeReadyChannel{}, err
	}
	key := sha256.Sum256([]byte(sid + "\x00" + endpoint))
	name := fmt.Sprintf("%d-%x", session, key[:16])
	return runtimeReadyChannel{
		marker: filepath.Join(folder, name+readyMarkerSuffix),
		name:   name,
	}, nil
}

// runtimeReadyFolder is the ready folder in the LocalAppData known folder of
// this process: the account's own, and a test's stand-in folder in a test.
func runtimeReadyFolder() (string, error) {
	local, err := layout.LocalAppData()
	if err != nil {
		return "", err
	}
	return filepath.Join(local, layout.Name, "runtime-v1", "ready"), nil
}

// publish records this runtime on the channel first, so a runtime that ends
// leaves the marker of its successor (remove). A record that could not be
// written stops no broadcast.
func (c runtimeReadyChannel) publish(ctx context.Context) error {
	recorded := c.recordRuntime(ctx)
	return errors.Join(c.broadcast(ctx), recorded)
}

func (c runtimeReadyChannel) broadcast(ctx context.Context) error {
	current, pending, err := c.read(ctx)
	if err != nil {
		return err
	}
	// Complete a broadcast whose writer stopped after the durable pending
	// marker. The latch is one-shot, so signalling it again is harmless.
	if pending != "" {
		if err := c.signal(pending); err != nil {
			return err
		}
	}
	next, err := nextReadyGeneration()
	if err != nil {
		return err
	}
	if err := c.write(ctx, next, current); err != nil {
		return err
	}
	if err := c.signal(current); err != nil {
		return err
	}
	return c.write(ctx, next, "")
}

func (c runtimeReadyChannel) signal(generation string) error {
	ev, err := c.openEvent(generation)
	if err != nil {
		return err
	}
	return errors.Join(windows.SetEvent(ev), windows.CloseHandle(ev))
}

func (c runtimeReadyChannel) openEvent(generation string) (windows.Handle, error) {
	sid, err := currentUserSID()
	if err != nil {
		return 0, err
	}
	// EVENT_ALL_ACCESS permits both participants to open an already-created
	// latch. The current user and SYSTEM are the only accounts on its DACL.
	dacl := "D:P(A;;0x1f0003;;;" + sid + ")(A;;0x1f0003;;;SY)"
	expected, err := windows.SecurityDescriptorFromString("O:" + sid + dacl)
	if err != nil {
		return 0, err
	}
	attr := windows.SecurityAttributes{
		Length:             uint32(unsafe.Sizeof(windows.SecurityAttributes{})),
		SecurityDescriptor: expected,
	}
	name, err := windows.UTF16PtrFromString(`Local\OpenAbstractionsReady-` + c.name + "-" + generation)
	if err != nil {
		return 0, err
	}
	// Manual reset broadcasts to every handle. No participant resets this
	// generation's latch. The next publication has its own unsignaled one.
	h, err := windows.CreateEvent(&attr, 1, 0, name)
	if err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		return 0, err
	}
	actual, err := windows.GetSecurityInfo(h, windows.SE_KERNEL_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err == nil && actual.String() != expected.String() {
		err = errors.New("bootstrap: runtime ready event has foreign ownership or access")
	}
	if err == nil {
		err = refuseLowerIntegrityEvent(h)
	}
	if err != nil {
		return 0, errors.Join(err, windows.CloseHandle(h))
	}
	return h, nil
}

func (c runtimeReadyChannel) watchPlatform(ctx context.Context, generation string) (<-chan struct{}, func() error, error) {
	ev, err := c.openEvent(generation)
	if err != nil {
		return nil, nil, err
	}
	stop, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return nil, nil, errors.Join(err, windows.CloseHandle(ev))
	}
	ctx, cancel := context.WithCancel(ctx)
	events := make(chan struct{}, 1)
	done, stopping := make(chan struct{}), make(chan struct{})
	var setErr, waitErr error
	stopCancel := context.AfterFunc(ctx, func() {
		setErr = windows.SetEvent(stop)
		close(stopping)
	})
	go func() {
		defer close(done)
		defer close(events)
		result, err := windows.WaitForMultipleObjects([]windows.Handle{stop, ev}, false, windows.INFINITE)
		if err == nil && result == windows.WAIT_OBJECT_0+1 {
			events <- struct{}{}
		} else if err == nil && result != windows.WAIT_OBJECT_0 {
			err = fmt.Errorf("bootstrap: unexpected runtime readiness wait result %d", result)
		}
		if !stopCancel() {
			<-stopping // The cancellation callback no longer uses the event.
		}
		waitErr = errors.Join(err, setErr, windows.CloseHandle(stop), windows.CloseHandle(ev))
	}()
	return events, func() error {
		cancel()
		<-done
		return waitErr
	}, nil
}

const (
	mandatoryLabelACEType = 0x11   // SYSTEM_MANDATORY_LABEL_ACE_TYPE
	mediumIntegrityRID    = 0x2000 // SECURITY_MANDATORY_MEDIUM_RID
)

// refuseLowerIntegrityEvent refuses a latch whose mandatory label is below
// this process's own level, capped at medium. A lower-integrity process of
// the same account can create the name first with the expected owner and
// DACL. Its label then lets it keep a handle that signals the latch.
func refuseLowerIntegrityEvent(h windows.Handle) error {
	floor := uint32(mediumIntegrityRID)
	if own, ok := processIntegrityRID(); ok && own < floor {
		floor = own
	}
	sd, err := windows.GetSecurityInfo(h, windows.SE_KERNEL_OBJECT, windows.LABEL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	sacl, _, err := sd.SACL()
	if errors.Is(err, windows.ERROR_OBJECT_NOT_FOUND) || err == nil && sacl == nil {
		return nil // An unlabeled object has the implicit medium level.
	}
	if err != nil {
		return err
	}
	for i := uint32(0); i < uint32(sacl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(sacl, i, &ace); err != nil {
			return err
		}
		if ace.Header.AceType != mandatoryLabelACEType {
			continue
		}
		if rid, ok := lastSubAuthority(unsafe.Pointer(&ace.SidStart)); !ok || rid < floor {
			return errors.New("bootstrap: runtime ready event was created at a lower integrity level")
		}
	}
	return nil
}

func processIntegrityRID() (uint32, bool) {
	var n uint32
	token := windows.GetCurrentProcessToken()
	_ = windows.GetTokenInformation(token, windows.TokenIntegrityLevel, nil, 0, &n)
	if n == 0 {
		return 0, false
	}
	buf := make([]byte, n)
	if err := windows.GetTokenInformation(token, windows.TokenIntegrityLevel, &buf[0], n, &n); err != nil {
		return 0, false
	}
	label := (*windows.Tokenmandatorylabel)(unsafe.Pointer(&buf[0]))
	if label.Label.Sid == nil {
		return 0, false
	}
	return lastSubAuthority(unsafe.Pointer(label.Label.Sid))
}

// lastSubAuthority reads a SID's final sub-authority from memory holding the
// whole SID: revision, sub-authority count, six authority bytes, then the
// little-endian sub-authorities.
func lastSubAuthority(sid unsafe.Pointer) (uint32, bool) {
	if *(*uint8)(sid) != 1 {
		return 0, false
	}
	count := *(*uint8)(unsafe.Add(sid, 1))
	if count == 0 {
		return 0, false
	}
	return *(*uint32)(unsafe.Add(sid, 8+4*(uintptr(count)-1))), true
}
