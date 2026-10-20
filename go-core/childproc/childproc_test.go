package childproc

import (
	"os/exec"
	"testing"
)

func TestHiddenSetsNoWindow(t *testing.T) {
	cmd := Hidden(exec.Command("x"))
	if !IsHidden(cmd) {
		t.Fatal("Hidden did not set CREATE_NO_WINDOW")
	}
}
