package grants

import (
	"fmt"
	"testing"

	rights "github.com/openabstractions/abstraction-rights/go"
)

// TestPermissionErrorClassNamesAHeldName names a save refused because
// another app holds the exclusive permit.
func TestPermissionErrorClassNamesAHeldName(t *testing.T) {
	if got := PermissionErrorClass(fmt.Errorf("save: %w", rights.ErrExclusiveHeld)); got != rights.ErrExclusiveHeld.Error() {
		t.Fatalf("class %q", got)
	}
}
