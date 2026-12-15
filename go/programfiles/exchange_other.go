//go:build !linux

package programfiles

import (
	"errors"
	"fmt"
)

// ExchangeFolder swaps the folders at a and b in one step; this system has
// no such step, and the error wraps errors.ErrUnsupported.
func ExchangeFolder(a, b string) error {
	return fmt.Errorf("programfiles: exchange %s with %s: %w", a, b, errors.ErrUnsupported)
}
