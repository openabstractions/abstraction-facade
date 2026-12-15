package programfiles

import (
	"fmt"

	"golang.org/x/sys/unix"
)

// ExchangeFolder swaps the folders at a and b in one step: afterwards a
// names what b named and b what a named. Both must exist on one file
// system. A reader of either path sees the old folder or the new one,
// never neither.
func ExchangeFolder(a, b string) error {
	if err := unix.Renameat2(unix.AT_FDCWD, a, unix.AT_FDCWD, b, unix.RENAME_EXCHANGE); err != nil {
		return fmt.Errorf("programfiles: exchange %s with %s: %w", a, b, err)
	}
	return nil
}
