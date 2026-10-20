package applications

import (
	"context"
	"fmt"
	wire "github.com/openabstractions/abstraction-facade/go/abstraction/facade"
	identity "github.com/openabstractions/abstraction-identity"
)

// ApplicationDirectory is the existing authorized, complete local snapshot.
type ApplicationDirectory interface {
	Observe(ctx context.Context, cursor string, waitMS int64) (wire.ApplicationPage, error)
}

// RegisteredApplicationProgram resolves an exact registered name through the
// caller-visible directory. The returned locator grants no invocation or read
// authority; the consuming native service still checks its actual caller.
func RegisteredApplicationProgram(ctx context.Context, directory ApplicationDirectory, name string) (string, error) {
	page, err := directory.Observe(ctx, "", 0)
	if err != nil {
		return "", err
	}
	if page.Outcome != wire.ApplicationOutcomePage || len(page.Applications) > 64 {
		return "", fmt.Errorf("applications: directory %s", page.Outcome)
	}
	program := ""
	found := false
	for _, entry := range page.Applications {
		if entry.Descriptor.Name != name {
			continue
		}
		if found {
			return "", fmt.Errorf("applications: ambiguous registered name %q", name)
		}
		found = true
		if entry.Scope != wire.ScopeLocal || !identity.ValidSubjectProgram(entry.Descriptor.Program) {
			return "", fmt.Errorf("applications: unavailable registered application %q", name)
		}
		program = entry.Descriptor.Program
	}
	if !found {
		return "", fmt.Errorf("applications: registered application %q is missing or not visible", name)
	}
	return program, nil
}
