//go:build oa_identitytest

package runtime

import (
	identity "github.com/openabstractions/abstraction-identity"
	"github.com/openabstractions/abstraction-identity/identitytest"
	"testing"
)

func TestSubjectIdentityUnknownUIDRefused(t *testing.T) {
	peer := identitytest.New(t, identitytest.Facts{User: identity.User{Kind: "posix", UID: -1}})[0]
	if scope, err := (&jobHost{owner: "-1"}).authorize(peer); err == nil || scope != "" {
		t.Fatal(scope, err)
	}
}
