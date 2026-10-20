package runtime

import (
	"context"
	identity "github.com/openabstractions/abstraction-identity"
	"github.com/openabstractions/abstraction-identity/listen"
	rights "github.com/openabstractions/abstraction-rights/go"
	wire "github.com/openabstractions/abstraction-rights/go/abstraction/rights/api"
	rightsclient "github.com/openabstractions/abstraction-rights/go/client"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"testing"
)

func TestRevisionConfiguredFacadeReceiving(t *testing.T) {
	if programProofUnavailable() {
		t.Skip("Program proof unavailable")
	}
	const action = "abstraction.storage/content.read"
	p, e := rights.LoadDecisionPolicy(filepath.Join(t.TempDir(), "state"), []string{action})
	if e != nil {
		t.Fatal(e)
	}
	if e = p.EnableRevisionDecisions("facade-fixture/v1"); e != nil {
		t.Fatal(e)
	}
	u, e := user.Current()
	if e != nil {
		t.Fatal(e)
	}
	subject := wire.Subject{Account: u.Uid, Program: "remote:" + strings.Repeat("a", 64)}
	if e = p.Set(subject, action, "item", true); e != nil {
		t.Fatal(e)
	}
	o := jobOptions(t)
	o.RightsPolicy = p
	o.RightsEndpoint = fixtureSibling(t, o.JobEndpoint, "-rights")
	o.RightsEnforcer = func(ctx context.Context, peer *identity.Peer, a, r string) bool {
		process, e := peer.Process.AtLeast(listen.Program.Process)
		return e == nil && process.PID == os.Getpid() && a == action && r == "item"
	}
	_, stop := runJobRuntime(t, o)
	defer stop()
	c := rightsclient.NewWithTransport(listen.FrameClient{Endpoint: o.RightsEndpoint, Server: fixtureServer(o.RightsEndpoint)})
	first, e := c.DecideForAtLeastRevisionContext(context.Background(), subject, action, "item", "")
	if e != nil || first.Decision.Outcome != wire.DecisionOutcomePermitted || first.ObservedRevision == "" {
		t.Fatal(first, e)
	}
	if e = p.Set(subject, action, "item", false); e != nil {
		t.Fatal(e)
	}
	next, e := c.DecideForAtLeastRevisionContext(context.Background(), subject, action, "item", first.ObservedRevision)
	if e != nil || next.Decision.Outcome != wire.DecisionOutcomeDenied || next.ObservedRevision == first.ObservedRevision {
		t.Fatal(next, e)
	}
	parts := strings.Split(next.ObservedRevision, ".")
	parts[3] = "9223372036854775807"
	refused, e := c.DecideForAtLeastRevisionContext(context.Background(), subject, action, "item", strings.Join(parts, "."))
	if e != nil || refused.Decision.Outcome != wire.DecisionOutcomeUnavailable || refused.ObservedRevision != "" {
		t.Fatal(refused, e)
	}
	refused, e = c.DecideForAtLeastRevisionContext(context.Background(), subject, action, "other", "")
	if e != nil || refused.Decision.Outcome != wire.DecisionOutcomeForbidden {
		t.Fatal(refused, e)
	}
}
