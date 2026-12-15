package runtime

import (
	"context"
	"testing"
	"time"

	"github.com/openabstractions/abstraction-facade/go/client"
	identity "github.com/openabstractions/abstraction-identity"
	api "github.com/openabstractions/abstraction-job/go/abstraction/job/acceptance"
	rightsclient "github.com/openabstractions/abstraction-rights/go/client"
	rightsenforce "github.com/openabstractions/abstraction-rights/go/service/enforce"
)

// ObserveAccountInventory is decided by abstraction.job/inventory.read through
// the runtime's real rights decision, and its wait outlasts the job
// endpoint's ordinary five-second call budget: one submission past that
// budget answers the one waiting long-poll (abstraction-job JOB-N4).
func TestAccountInventoryObserveIsDecidedAndOutlastsTheCallBudget(t *testing.T) {
	if programProofUnavailable() {
		t.Skip("current Program proof limitation")
	}
	eachDecider(t, []string{JobInventoryAction}, func(t *testing.T, f deciderFixture, o Options) {
		enforce := JobPolicyFromRights(f.decider, JobRightsActions)
		subjects := make(chan rightsclient.Subject, 16)
		o.JobMethodPolicy = func(ctx context.Context, peer *identity.Peer, service, method string) error {
			if service != client.JobOperatorContract {
				return nil
			}
			if subject, e := rightsenforce.SubjectFromPeer(peer); e == nil {
				select {
				case subjects <- subject:
				default:
				}
			}
			return enforce(ctx, peer, service, method)
		}
		_, stop := runJobRuntime(t, o)
		defer stop()
		ctx, cancel := testContext(t)
		defer cancel()
		m := fixtureMachine(t, o.Endpoint)
		operator, err := m.ResolveJobOperator(ctx, client.Requirements{})
		if err != nil {
			t.Fatal(err)
		}
		if refused, err := operator.WithContext(ctx).ObserveAccountInventory("", 0); err != nil || refused.Outcome != api.InventoryObservationOutcomeForbidden || refused.Next != "" {
			t.Fatalf("observe with no rule %+v %v", refused, err)
		}
		var subject rightsclient.Subject
		select {
		case subject = <-subjects:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		if err := f.policy.Set(subject, JobInventoryAction, JobResource, true); err != nil {
			t.Fatal(err)
		}
		first, err := operator.WithContext(ctx).ObserveAccountInventory("", 0)
		if err != nil || first.Outcome != api.InventoryObservationOutcomeChanged || first.Next == "" {
			t.Fatalf("first observe %+v %v", first, err)
		}
		jobs, err := m.ResolveJobAcceptance(ctx, client.Requirements{})
		if err != nil {
			t.Fatal(err)
		}
		window, err := jobs.WithContext(ctx).GetHistoryWindow()
		if err != nil {
			t.Fatal(err)
		}
		answered := make(chan api.InventoryObservation, 1)
		errs := make(chan error, 1)
		start := time.Now()
		go func() {
			o, err := operator.WithContext(ctx).ObserveAccountInventory(first.Next, 20000)
			if err != nil {
				errs <- err
				return
			}
			answered <- o
		}()
		time.Sleep(6 * time.Second)
		if accepted, err := jobs.WithContext(ctx).Submit(api.Submission{Identity: api.RequestIdentity{Key: "observed", HistoryEpoch: window.HistoryEpoch}, Kind: "download", Spec: []byte(`{}`)}); err != nil || accepted.Receipt == nil {
			t.Fatalf("submit %+v %v", accepted, err)
		}
		select {
		case o := <-answered:
			if o.Outcome != api.InventoryObservationOutcomeChanged || o.Next == first.Next {
				t.Fatalf("observe answered %+v", o)
			}
			if time.Since(start) < 6*time.Second {
				t.Fatal("the observe answered before the change")
			}
		case err := <-errs:
			t.Fatalf("the observe failed past the ordinary budget: %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	})
}
