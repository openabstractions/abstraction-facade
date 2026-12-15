package programfiles

import (
	"os"
	"testing"

	"github.com/openabstractions/abstraction-facade/go/programfiles/statetest"
	"github.com/openabstractions/abstraction-identity/testisolation/personfolders"
)

// TestMain runs this package's tests with the person's per-user folders
// inside a temporary folder (personfolders.Main), below a temporary root
// whose DACL names only the account, SYSTEM and Administrators, as a
// provider's state folder does: a record proves files only in such a
// folder (Decision 2), and the account's own temporary folder may carry
// other principals' entries.
func TestMain(m *testing.M) {
	done := statetest.ProtectTemp()
	code := personfolders.Main(m)
	done()
	os.Exit(code)
}
