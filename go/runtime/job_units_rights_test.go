package runtime

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/openabstractions/abstraction-facade/go/client"
	identity "github.com/openabstractions/abstraction-identity"
	api "github.com/openabstractions/abstraction-job/go/abstraction/job/acceptance"
	rightsclient "github.com/openabstractions/abstraction-rights/go/client"
	rightsenforce "github.com/openabstractions/abstraction-rights/go/service/enforce"
)

// The two unit reads are decided by abstraction.job/inventory.read on every
// call, through the runtime's real rights decision (abstraction-job JOB-Y10).
// A refused ReadAccountUnit answers alike for a held and an absent id.
func TestAccountUnitReadsAreDecidedPerCall(t *testing.T) {
	skipOnMacOS(t, whyListenerLifecycle)
	eachDecider(t, []string{JobInventoryAction}, func(t *testing.T, f deciderFixture, o Options) {
		enforce := JobPolicyFromRights(f.decider, JobRightsActions)
		subjects := make(chan rightsclient.Subject, 16)
		o.JobMethodPolicy = func(ctx context.Context, peer *identity.Peer, service, method string) error {
			if service != client.JobOperatorContract {
				// The fixture's own submissions are outside this test.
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
		h, stop := runJobRuntime(t, o)
		defer stop()
		ctx, cancel := testContext(t)
		defer cancel()
		m := fixtureMachine(t, o.Endpoint)
		jobs, err := m.ResolveJobAcceptance(ctx, client.Requirements{})
		if err != nil {
			t.Fatal(err)
		}
		window, err := jobs.WithContext(ctx).GetHistoryWindow()
		if err != nil {
			t.Fatal(err)
		}
		accepted, err := jobs.WithContext(ctx).Submit(api.Submission{Identity: api.RequestIdentity{Key: "unit-1", HistoryEpoch: window.HistoryEpoch}, Kind: "download", Spec: []byte(`{}`), Label: "Model D"})
		if err != nil || accepted.Receipt == nil {
			t.Fatalf("submit %+v %v", accepted, err)
		}
		held := accepted.Receipt.OperationID
		operator, err := m.ResolveJobOperator(ctx, client.Requirements{})
		if err != nil {
			t.Fatal(err)
		}
		refusedAlike := func(want api.ObservationOutcome) {
			t.Helper()
			a, err1 := operator.WithContext(ctx).ReadAccountUnit(held)
			b, err2 := operator.WithContext(ctx).ReadAccountUnit("1-absent")
			ra, _ := json.Marshal(a)
			rb, _ := json.Marshal(b)
			if err1 != nil || err2 != nil || a.Outcome != want || string(ra) != string(rb) {
				t.Fatalf("refused reads %s and %s (%v %v)", ra, rb, err1, err2)
			}
		}
		if page, err := operator.WithContext(ctx).ListAccountUnits("", 8); err != nil || page.Outcome != api.InventoryOutcomeForbidden || len(page.Units) != 0 {
			t.Fatalf("units with no rule %+v %v", page, err)
		}
		refusedAlike(api.ObservationOutcomeForbidden)
		var subject rightsclient.Subject
		select {
		case subject = <-subjects:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		if err := f.policy.Set(subject, JobInventoryAction, JobResource, true); err != nil {
			t.Fatal(err)
		}
		page, err := operator.WithContext(ctx).ListAccountUnits("", 8)
		if err != nil || page.Outcome != api.InventoryOutcomePage || len(page.Units) != 1 || page.Units[0].Head != held || page.Units[0].Label != "Model D" || page.Units[0].Operations != 1 {
			t.Fatalf("units under the rule %+v %v", page, err)
		}
		if tree, err := operator.WithContext(ctx).ReadAccountUnit(held); err != nil || tree.Outcome != api.ObservationOutcomeObserved || len(tree.Nodes) != 1 {
			t.Fatalf("unit under the rule %+v %v", tree, err)
		}
		// A rule revoked between calls refuses the very next call.
		if err := f.policy.Revoke(subject, JobInventoryAction, JobResource); err != nil {
			t.Fatal(err)
		}
		if page, err := operator.WithContext(ctx).ListAccountUnits("", 8); err != nil || page.Outcome != api.InventoryOutcomeForbidden {
			t.Fatalf("units after the rule was revoked %+v %v", page, err)
		}
		refusedAlike(api.ObservationOutcomeForbidden)
		if err := f.policy.Set(subject, JobInventoryAction, JobResource, false); err != nil {
			t.Fatal(err)
		}
		if page, err := operator.WithContext(ctx).ListAccountUnits("", 8); err != nil || page.Outcome != api.InventoryOutcomeForbidden {
			t.Fatalf("units under a deny %+v %v", page, err)
		}
		refusedAlike(api.ObservationOutcomeForbidden)
		f.outage(t, h)
		if page, err := operator.WithContext(ctx).ListAccountUnits("", 8); err != nil || page.Outcome != api.InventoryOutcomeUnavailable || len(page.Units) != 0 {
			t.Fatalf("units during a decision outage %+v %v", page, err)
		}
		refusedAlike(api.ObservationOutcomeUnavailable)
	})
}

// Every account-wide operator method crosses programs, so each one has a
// rights action: an unmapped method would keep only the host's same-owner
// authorization (JOB-A13).
func TestEveryOperatorMethodHasARightsAction(t *testing.T) {
	methods := reflect.TypeOf((*api.JobOperator)(nil)).Elem()
	for i := range methods.NumMethod() {
		name := methods.Method(i).Name
		if JobRightsActions[client.JobOperatorContract+"#"+name] == "" {
			t.Errorf("operator method %s has no rights action", name)
		}
	}
}
