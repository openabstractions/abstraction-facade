package runtime

import (
	"context"
	"fmt"
	"path/filepath"
	"time"

	"github.com/openabstractions/abstraction-facade/go-core/resolverhost"
	"github.com/openabstractions/abstraction-identity/go/budget"
	"github.com/openabstractions/abstraction-identity/listen"
	rights "github.com/openabstractions/abstraction-rights/go"
	watch "github.com/openabstractions/abstraction-watch/go"
)

// watchRightsState publishes the rights candidates' readiness until ctx ends:
// ready only while the decision state reads (research/rights-defaults/
// DECISION.md §3: during an outage the rights candidate reports not ready).
// It reads the state again on each change the folder of RightsStatePath
// reports and on each change the policy commits. A watch that cannot be
// opened, or that ends, is reported, and it is opened again at the next read.
// While the state cannot be read, an outage that changes nothing in the
// folder (a scanner holding the file past the read budget, a folder not yet
// made) is read again after rightsOutageFirst, doubling to rightsOutageLast,
// until it reads.
func (h *Host) watchRightsState(ctx context.Context) {
	outage := time.NewTimer(time.Hour)
	outage.Stop()
	defer outage.Stop()
	wait := rightsOutageFirst
	committed := make(chan struct{}, 1)
	remove := h.rightsPolicy.OnChange(func() {
		select {
		case committed <- struct{}{}:
		default:
		}
	})
	defer remove()
	var source *watch.DirSource
	defer func() {
		if source != nil {
			//unchecked: DirSource.Close always returns nil
			source.Close()
		}
	}()
	for {
		if source == nil && h.rightsStatePath != "" {
			opened, err := watch.NewDirSource([]string{filepath.Dir(h.rightsStatePath)}, []string{h.rightsStatePath}, 0)
			if err != nil {
				h.reportRights(fmt.Errorf("rights readiness: watching %s: %w", h.rightsStatePath, err))
			} else {
				source = opened
			}
		}
		// The watch is armed before this read, so a change after it is seen.
		readable := rightsStateReads(ctx, h.rightsPolicy)
		h.refreshRights(readable)
		outage.Stop()
		var reread <-chan time.Time
		if readable {
			wait = rightsOutageFirst
		} else {
			outage.Reset(wait)
			reread = outage.C
			wait = min(2*wait, rightsOutageLast)
		}
		var changes <-chan struct{}
		if source != nil {
			changes = source.Changes()
		}
		select {
		case <-ctx.Done():
			return
		case <-committed:
		case <-reread:
		case _, open := <-changes:
			if !open {
				err := source.Err()
				//unchecked: DirSource.Close always returns nil
				source.Close()
				source = nil
				h.reportRights(fmt.Errorf("rights readiness: the watch of %s ended: %v", h.rightsStatePath, err))
			}
		}
	}
}

// rightsStateReads reads the decision state for the rights candidates'
// readiness. The resolvers it answers wait their call budget, and the read
// takes that budget (ipc_default_call_budget_ms): a state that reads slowly
// on a busy PC stays ready.
func rightsStateReads(ctx context.Context, policy *rights.DecisionPolicy) bool {
	read, cancel := budget.Within(ctx, rights.DecisionReadBudget, listen.DefaultFrameTimeout)
	defer cancel()
	return policy.CheckState(read) == nil
}

// rightsOutageFirst and rightsOutageLast bound how soon an unreadable
// decision state is read again when nothing reports a change.
const (
	rightsOutageFirst = time.Second
	rightsOutageLast  = 30 * time.Second
)

func (h *Host) reportRights(err error) {
	if h.onError != nil {
		h.onError(err)
	}
}

// refreshRights publishes the rights candidates' readiness. A stopped or closed
// decision host stays not ready whatever the state reads.
func (h *Host) refreshRights(readable bool) {
	h.mu.Lock()
	changed := false
	for index, candidate := range h.candidates {
		if candidate.Reference.Capability != "abstraction.rights" || candidate.Reference.Endpoint != h.candidates[h.rightsIndex].Reference.Endpoint {
			continue
		}
		ready := readable && h.rights.Available()
		if candidate.Reference.Contract == "abstraction.rights/operator@1" {
			ready = ready && h.rights.OperatorAvailable()
		}
		if candidate.Reference.Contract == "abstraction.rights/authorization@2" {
			ready = ready && h.rights.SelectorAvailable()
		}
		if candidate.Reference.Contract == "abstraction.rights/operator@2" {
			ready = ready && h.rights.SelectorOperatorAvailable()
		}
		if h.candidates[index].Ready != ready {
			h.candidates[index].Ready, changed = ready, true
		}
	}
	var err error
	if changed {
		var catalog *resolverhost.Catalog
		if catalog, err = resolverhost.New(h.candidates); err == nil {
			err = h.resolver.Update(catalog)
		}
	}
	h.mu.Unlock()
	if err != nil && h.onError != nil {
		h.onError(err)
	}
}
