// Package installerchange is the one place OpenAbstractions programs ask
// Windows Installer to install, change, repair or remove a package, or start
// an installer. A test program, and every program a test program started,
// changes nothing installed on the PC it runs on: each change goes to the
// stand-in the test handed over, and without one it is recorded and refused.
package installerchange

import (
	"errors"
	"os"
	"slices"
	"sync"
	"testing"
)

// Change is one request to change this PC's installed packages.
type Change struct {
	// Kind is what the change does: "remove", "install" or
	// "elevated-install".
	Kind string
	// Package names the product code or the package file.
	Package string
	// Arguments are the installer's arguments or properties.
	Arguments []string
}

// ErrUnderTest is the answer to a change a test program asked for without
// a stand-in.
var ErrUnderTest = errors.New("installerchange: a test program changes no installed package on the PC it runs on")

// underTestMark is set in a test program's environment, so every program
// it starts reads itself as under test too.
const underTestMark = "OA_INSTALLER_CHANGES_UNDER_TEST"

func init() {
	if testing.Testing() {
		_ = os.Setenv(underTestMark, "1") // a failed set leaves this process under test by testing.Testing
	}
}

var (
	mu       sync.Mutex
	standIn  func(Change) error
	recorded []Change
)

// UnderTest reports whether this process is a test program or a program a
// test program started.
func UnderTest() bool {
	return testing.Testing() || os.Getenv(underTestMark) != ""
}

// Admit reports whether the change may go to Windows Installer. Under test
// it reports false with the stand-in's answer, or with ErrUnderTest once the
// change is recorded, and the caller makes no change.
func Admit(change Change) (real bool, err error) {
	if !UnderTest() {
		return true, nil
	}
	mu.Lock()
	fn := standIn
	if fn == nil {
		recorded = append(recorded, change)
	}
	mu.Unlock()
	if fn == nil {
		return false, ErrUnderTest
	}
	return false, fn(change)
}

// StandIn hands every change this test process asks for to fn until the
// returned restore runs.
func StandIn(fn func(Change) error) (restore func()) {
	mu.Lock()
	previous := standIn
	standIn = fn
	mu.Unlock()
	return func() {
		mu.Lock()
		standIn = previous
		mu.Unlock()
	}
}

// Recorded is the changes refused under test without a stand-in, oldest
// first.
func Recorded() []Change {
	mu.Lock()
	defer mu.Unlock()
	return slices.Clone(recorded)
}
