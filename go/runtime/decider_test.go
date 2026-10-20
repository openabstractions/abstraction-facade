package runtime

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	identity "github.com/openabstractions/abstraction-identity"
	"github.com/openabstractions/abstraction-identity/listen"
	rights "github.com/openabstractions/abstraction-rights/go"
	wire "github.com/openabstractions/abstraction-rights/go/abstraction/rights/api"
	rightsclient "github.com/openabstractions/abstraction-rights/go/client"
	"github.com/openabstractions/abstraction-rights/go/service/enforce"
)

type fixedOutcomeDecider struct{ err error }

func (d fixedOutcomeDecider) Require(context.Context, *identity.Peer, string, string) error {
	return d.err
}

func TestDecisionOutcomeEvaluatedClassification(t *testing.T) {
	unavailable := errors.New("policy unavailable")
	for _, outcome := range wire.DecisionOutcomeValues() {
		t.Run(outcome.String(), func(t *testing.T) {
			if outcome == wire.DecisionOutcomePermitted {
				if err := requireDecision(context.Background(), fixedOutcomeDecider{}, nil, "fixture.action", "fixture", unavailable); err != nil {
					t.Fatal("permit refused", err)
				}
				return
			}
			refusal := &enforce.DecisionError{Outcome: outcome.String()}
			evaluated := outcome == wire.DecisionOutcomePermitted || outcome == wire.DecisionOutcomeDenied || outcome == wire.DecisionOutcomeNotGranted || outcome == wire.DecisionOutcomeUnknownAction
			if evaluated {
				refusal.PolicyRevision = "revision"
			}
			got := requireDecision(context.Background(), fixedOutcomeDecider{refusal}, nil, "fixture.action", "fixture", unavailable)
			if errors.Is(got, unavailable) == evaluated {
				t.Fatalf("outcome %s: evaluated=%v, error=%v", outcome, evaluated, got)
			}
			if !errors.Is(got, refusal) {
				t.Fatal("lost decision cause", got)
			}
		})
	}
}

// Both decision paths satisfy Decider.
var (
	_ Decider = ipcDecider{}
	_ Decider = (*rights.DecisionPolicy)(nil)
)

// ipcDecider decides through the IPC decision services: Require with
// enforce.Require over authorization@1, and the selector checks over the
// generated authorization@2 client.
type ipcDecider struct {
	c *rightsclient.Client
	s *wire.SelectorAuthorizationClient
}

func newIPCDecider(endpoint string) ipcDecider {
	return ipcDecider{rightsclient.NewWithTransport(listen.FrameClient{Endpoint: endpoint, Server: fixtureServer(endpoint)}), wire.NewSelectorAuthorizationClient(listen.FrameClient{Endpoint: endpoint, Server: fixtureServer(endpoint)})}
}

func (d ipcDecider) Require(ctx context.Context, peer *identity.Peer, action, resource string) error {
	return enforce.Require(ctx, d.c, peer, action, resource)
}

func (d ipcDecider) CheckBatchForContext(ctx context.Context, subject wire.Subject, request wire.CheckBatchRequest) (wire.BatchDecision, error) {
	return d.s.WithContext(ctx).CheckBatchFor(subject, request)
}

func (d ipcDecider) CheckLegacyOperationForContext(ctx context.Context, subject wire.Subject, request wire.LegacyOperationRequest) (wire.Decision, error) {
	return d.s.WithContext(ctx).CheckLegacyOperationFor(subject, request)
}

// deciderFixture is one decision path the resource rights tests run against.
type deciderFixture struct {
	policy  *rights.DecisionPolicy
	decider Decider
	// outage makes every further decision unobtainable.
	outage func(t *testing.T, h *Host)
}

// eachDecider runs a rights test twice: through the IPC decision service, with
// this process designated its enforcer, and through the in-process decision
// policy, with no enforcer designation. The in-process outage closes the
// policy and the IPC outage closes the service: each makes the very next
// decision unavailable when the call returns. The rights package covers a
// removed state file.
func eachDecider(t *testing.T, actions []string, run func(t *testing.T, f deciderFixture, o Options)) {
	for _, mode := range []string{"ipc", "in-process"} {
		t.Run(mode, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "policy.json")
			policy, err := rights.LoadDecisionPolicy(path, actions)
			if err != nil {
				t.Fatal(err)
			}
			o := jobOptions(t)
			o.RightsPolicy, o.RightsEndpoint = policy, fixtureSibling(t, o.JobEndpoint, "-rights")
			f := deciderFixture{policy: policy}
			if mode == "ipc" {
				o.RightsEnforcer = func(ctx context.Context, peer *identity.Peer, a, r string) bool {
					process, e := peer.Process.AtLeast(listen.Program.Process)
					return e == nil && process.PID == os.Getpid() && slices.Contains(actions, a)
				}
				f.decider = newIPCDecider(o.RightsEndpoint)
				f.outage = func(t *testing.T, h *Host) { h.rights.Close() }
			} else {
				// An installation creates the policy file before it serves, and
				// requires it from then on.
				other := wire.Subject{Account: "installation-fixture", Program: filepath.Join(t.TempDir(), "other")}
				if err := policy.Set(other, actions[0], "fixture", false); err != nil {
					t.Fatal(err)
				}
				policy.StateRequired = true
				f.decider = policy
				f.outage = func(t *testing.T, h *Host) { policy.Close() }
			}
			run(t, f, o)
		})
	}
}
