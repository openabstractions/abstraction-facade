//go:build !windows && !linux && !darwin

package supervision

import (
	"errors"
	"testing"
)

func TestProcessAliveIsUnsupportedOutsideWindows(t *testing.T) {
	var p Process
	if alive, err := p.Alive(); alive || !errors.Is(err, ErrUnsupported) {
		t.Fatalf("Alive = %t, %v, want ErrUnsupported", alive, err)
	}
}
