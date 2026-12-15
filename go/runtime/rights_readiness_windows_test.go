package runtime

import (
	"context"
	"os"
	"os/user"
	"path/filepath"
	"sync"
	"testing"
	"time"

	rights "github.com/openabstractions/abstraction-rights/go"
	rwire "github.com/openabstractions/abstraction-rights/go/abstraction/rights/api"
	"golang.org/x/sys/windows"
)

// slowRightsHold is how long the test holds the rights file: twice the
// decision read budget, within which an unrepaired check gives up, and a
// fifth of the default call budget the repaired check waits.
const slowRightsHold = 2 * rights.DecisionReadBudget

// A decision state another program holds for twice the decision read budget
// keeps the rights candidates ready: their readiness read waits the call
// budget the resolvers wait, and reads the state once it is let go.
func TestASlowRightsStateStaysReady(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rights.json")
	policy, err := rights.LoadDecisionPolicy(path, []string{"fixture.app/use"})
	if err != nil {
		t.Fatal(err)
	}
	account, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := policy.Set(rwire.Subject{Account: account.Uid, Program: exe}, "fixture.app/use", "app:fixture", true); err != nil {
		t.Fatal(err)
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	held, err := windows.CreateFile(name, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	release := sync.OnceFunc(func() { windows.CloseHandle(held) })
	t.Cleanup(release)
	time.AfterFunc(slowRightsHold, release)
	if !rightsStateReads(context.Background(), policy) {
		t.Fatal("a rights state held for twice the read budget read not ready")
	}
}
