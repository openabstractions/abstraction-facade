package runtime

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"reflect"
	"runtime"
	"testing"
	"time"

	"github.com/openabstractions/abstraction-facade/go/client"
	identity "github.com/openabstractions/abstraction-identity"
	"github.com/openabstractions/abstraction-identity/remote"
	api "github.com/openabstractions/abstraction-job/go/abstraction/job/acceptance"
	"github.com/openabstractions/abstraction-job/go/acceptanceprovider"
	rightsclient "github.com/openabstractions/abstraction-rights/go/client"
	rightsenforce "github.com/openabstractions/abstraction-rights/go/service/enforce"
)

type resourceDecisionFunc func(string) error
type jobRightsFrames func([]byte) ([]byte, error)

func (f jobRightsFrames) ExchangeFrame(frame []byte) ([]byte, error) { return f(frame) }

func (f resourceDecisionFunc) Require(_ context.Context, _ *identity.Peer, _, resource string) error {
	return f(resource)
}

func TestJobKindBoundaryRefusalCannotUseContractPermit(t *testing.T) {
	for _, outcome := range []rightsclient.DecisionOutcome{rightsclient.DecisionOutcomeForbidden, rightsclient.DecisionOutcomeUnknownAction} {
		t.Run(outcome.String(), func(t *testing.T) {
			decision := &rightsenforce.DecisionError{Outcome: outcome.String()}
			if rightsenforce.Evaluated(outcome) {
				decision.PolicyRevision = "revision"
			}
			policy := JobPolicyFromRights(resourceDecisionFunc(func(resource string) error {
				if resource == JobKindResource("download") {
					return decision
				}
				return nil
			}), JobRightsActions)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			var getWindow func() (api.HistoryWindow, error)
			var submit func(api.Submission) (api.AcceptanceResult, error)
			root := t.TempDir()
			t.Run("pinned-provider", func(t *testing.T) {
				// Use the existing provider's pinned remote dispatch in process
				// for validated Submit arguments and their typed refusals.
				// The native subtest below independently exercises the socket.
				p, err := acceptanceprovider.Open(root, "job-rights-fixture")
				if err != nil {
					t.Fatal(err)
				}
				cert := &x509.Certificate{RawSubjectPublicKeyInfo: []byte("fixture job rights pinned key")}
				peer := remote.Peer{Certificate: cert, Key: sha256.Sum256(cert.RawSubjectPublicKeyInfo)}
				cfg := acceptanceprovider.RemoteConfig{AccountKind: "posix", Account: "1000", Admit: func(p remote.Peer) error {
					if p.Key != peer.Key {
						t.Fatal("unexpected fixture peer")
					}
					return nil
				}}
				handle := p.RemoteHandler(cfg, func(call context.Context, _ remote.Peer, service, method string) error {
					return policy(call, nil, service, method)
				})
				jobs := api.NewRecoverableAcceptanceClient(jobRightsFrames(func(frame []byte) ([]byte, error) { return handle(ctx, peer, frame) }))
				checkJobKindRefusal(t, root, outcome, jobs.GetHistoryWindow, jobs.Submit)
			})
			if runtime.GOOS != "darwin" {
				o := jobOptions(t)
				o.JobMethodPolicy = policy
				_, stop := runJobRuntime(t, o)
				defer stop()
				root = o.JobRoot
				jobs, err := fixtureMachine(t, o.Endpoint).ResolveJobAcceptance(ctx, client.Requirements{})
				if err != nil {
					t.Fatal(err)
				}
				getWindow = func() (api.HistoryWindow, error) { return jobs.WithContext(ctx).GetHistoryWindow() }
				submit = func(s api.Submission) (api.AcceptanceResult, error) { return jobs.WithContext(ctx).Submit(s) }
				checkJobKindRefusal(t, root, outcome, getWindow, submit)
			}
		})
	}
}

func checkJobKindRefusal(t *testing.T, root string, outcome rightsclient.DecisionOutcome, getWindow func() (api.HistoryWindow, error), submit func(api.Submission) (api.AcceptanceResult, error)) {
	t.Helper()
	window, err := getWindow()
	if err != nil {
		t.Fatal(err)
	}
	before := policyFiles(t, root)
	got, err := submit(api.Submission{Identity: api.RequestIdentity{Key: "boundary-probe", HistoryEpoch: window.HistoryEpoch}, Kind: "download", Spec: []byte(`{}`)})
	want := api.AcceptanceOutcomeUnavailable
	if rightsenforce.Evaluated(outcome) {
		want = api.AcceptanceOutcomeForbidden
	}
	if err != nil || got.Outcome != want {
		t.Fatalf("kind outcome %s: submission %+v, %v; want %s", outcome, got, err, want)
	}
	if !reflect.DeepEqual(before, policyFiles(t, root)) {
		t.Fatal("a kind refusal changed durable work")
	}
}

// JOB-A13: submission is decided per kind. A program holding the inference
// bundle's submit rule (job:inference) cannot queue a download; a rule on the
// download kind, or one on the acceptance contract, lets it.
func TestSubmitRightsAreScopedByJobKind(t *testing.T) {
	if programProofUnavailable() {
		t.Skip("current Program proof limitation")
	}
	eachDecider(t, []string{JobSubmitAction}, func(t *testing.T, f deciderFixture, o Options) {
		enforce := JobPolicyFromRights(f.decider, JobRightsActions)
		subjects := make(chan rightsclient.Subject, 16)
		o.JobMethodPolicy = func(ctx context.Context, peer *identity.Peer, service, method string) error {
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
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		jobs, err := fixtureMachine(t, o.Endpoint).ResolveJobAcceptance(ctx, client.Requirements{})
		if err != nil {
			t.Fatal(err)
		}
		window, err := jobs.WithContext(ctx).GetHistoryWindow()
		if err != nil {
			t.Fatal(err)
		}
		download := func(key string) api.Submission {
			return api.Submission{Identity: api.RequestIdentity{Key: key, HistoryEpoch: window.HistoryEpoch}, Kind: "download", Spec: []byte(`{}`)}
		}
		if first, err := jobs.WithContext(ctx).Submit(download("kind-probe")); err != nil || first.Outcome.String() != "forbidden" {
			t.Fatalf("submit with no rule %+v %v", first, err)
		}
		var subject rightsclient.Subject
		select {
		case subject = <-subjects:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		if err := f.policy.Set(subject, JobSubmitAction, JobKindResource("inference"), true); err != nil {
			t.Fatal(err)
		}
		if refused, err := jobs.WithContext(ctx).Submit(download("inference-bundle-download")); err != nil || refused.Outcome.String() != "forbidden" {
			t.Fatalf("a download under the inference kind's rule %+v %v", refused, err)
		}
		if err := f.policy.Set(subject, JobSubmitAction, JobKindResource("download"), true); err != nil {
			t.Fatal(err)
		}
		if accepted, err := jobs.WithContext(ctx).Submit(download("download-kind-download")); err != nil || accepted.Outcome.String() != "accepted" {
			t.Fatalf("a download under the download kind's rule %+v %v", accepted, err)
		}
		// An explicit deny on one kind wins over a permit on the contract:
		// that kind is refused and the other still admitted.
		inference := func(key string) api.Submission {
			return api.Submission{Identity: api.RequestIdentity{Key: key, HistoryEpoch: window.HistoryEpoch}, Kind: "inference", Spec: []byte(`{}`)}
		}
		if err := f.policy.Set(subject, JobSubmitAction, JobResource, true); err != nil {
			t.Fatal(err)
		}
		if err := f.policy.Set(subject, JobSubmitAction, JobKindResource("inference"), false); err != nil {
			t.Fatal(err)
		}
		if refused, err := jobs.WithContext(ctx).Submit(inference("kind-denied-inference")); err != nil || refused.Outcome.String() != "forbidden" {
			t.Fatalf("an inference job under a contract permit and a kind deny %+v %v", refused, err)
		}
		if accepted, err := jobs.WithContext(ctx).Submit(download("contract-permitted-download")); err != nil || accepted.Outcome.String() != "accepted" {
			t.Fatalf("a download under a contract permit beside an inference deny %+v %v", accepted, err)
		}
		// A denial on the contract itself refuses every kind.
		if err := f.policy.Set(subject, JobSubmitAction, JobResource, false); err != nil {
			t.Fatal(err)
		}
		if denied, err := jobs.WithContext(ctx).Submit(download("contract-denied-download")); err != nil || denied.Outcome.String() != "forbidden" {
			t.Fatalf("a download under a contract denial %+v %v", denied, err)
		}
	})
}

func TestResolvedRightsEnforceJobSubmissionAndOwnCancellation(t *testing.T) {
	skipOnMacOS(t, whyListenerLifecycle)
	const submitAction, cancelAction, resource = "abstraction.job/acceptance.submit", "abstraction.job/acceptance.cancel", "abstraction.job/acceptance@1"
	eachDecider(t, []string{submitAction, cancelAction, JobInventoryAction}, func(t *testing.T, f deciderFixture, o Options) {
		policy := f.policy
		enforce := JobPolicyFromRights(f.decider, JobRightsActions)
		subjects := make(chan rightsclient.Subject, 16)
		o.JobMethodPolicy = func(ctx context.Context, peer *identity.Peer, service, method string) error {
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
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		m := fixtureMachine(t, o.Endpoint)
		jobs, err := m.ResolveJobAcceptance(ctx, client.Requirements{})
		if err != nil {
			t.Fatal(err)
		}
		window, err := jobs.WithContext(ctx).GetHistoryWindow()
		if err != nil {
			t.Fatal("unmapped method refused", err)
		}
		submission := func(key string) api.Submission {
			return api.Submission{Identity: api.RequestIdentity{Key: key, HistoryEpoch: window.HistoryEpoch}, Kind: "download", Spec: []byte(`{}`)}
		}
		before := policyFiles(t, o.JobRoot)
		denied, err := jobs.WithContext(ctx).Submit(submission("rights-denied-submit"))
		if err != nil || denied.Outcome.String() != "forbidden" {
			t.Fatalf("ungranted submit %+v %v", denied, err)
		}
		if !reflect.DeepEqual(before, policyFiles(t, o.JobRoot)) {
			t.Fatal("denied submit changed durable work")
		}
		var subject rightsclient.Subject
		select {
		case subject = <-subjects:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		if err := policy.Set(subject, submitAction, resource, true); err != nil {
			t.Fatal(err)
		}
		accepted, err := jobs.WithContext(ctx).Submit(submission("rights-granted-submit"))
		if err != nil || accepted.Outcome.String() != "accepted" {
			t.Fatalf("granted submit %+v %v", accepted, err)
		}
		id := accepted.Receipt.Identity
		// A caller's own work is scoped by ownership: cancelling it needs no rule.
		if result, err := jobs.WithContext(ctx).CancelWork(id); err != nil || result.Outcome.String() != "requested" && result.Outcome.String() != "already_terminal" {
			t.Fatalf("own cancellation without a cancel rule %+v %v", result, err)
		}
		// Account-wide inventory and cancelling by operation id are decided by
		// their own rules, whoever submitted the work.
		operator, err := m.ResolveJobOperator(ctx, client.Requirements{})
		if err != nil {
			t.Fatal(err)
		}
		if page, err := operator.WithContext(ctx).ListAccountWork("", 8); err != nil || page.Outcome.String() != "forbidden" {
			t.Fatalf("account inventory with no rule %+v %v", page, err)
		}
		if result, err := operator.WithContext(ctx).CancelOperation(accepted.Receipt.OperationID); err != nil || result.Outcome.String() != "forbidden" {
			t.Fatalf("operator cancellation with no rule %+v %v", result, err)
		}
		for _, action := range []string{JobInventoryAction, cancelAction} {
			if err := policy.Set(subject, action, resource, true); err != nil {
				t.Fatal(err)
			}
		}
		if page, err := operator.WithContext(ctx).ListAccountWork("", 8); err != nil || page.Outcome.String() != "page" || len(page.Snapshots) != 1 {
			t.Fatalf("account inventory under its rule %+v %v", page, err)
		}
		if result, err := operator.WithContext(ctx).CancelOperation(accepted.Receipt.OperationID); err != nil || result.Outcome.String() != "requested" && result.Outcome.String() != "already_terminal" {
			t.Fatalf("operator cancellation under its rule %+v %v", result, err)
		}
		if err := policy.Revoke(subject, submitAction, resource); err != nil {
			t.Fatal(err)
		}
		before = policyFiles(t, o.JobRoot)
		if revoked, err := jobs.WithContext(ctx).Submit(submission("rights-revoked-submit")); err != nil || revoked.Outcome.String() != "forbidden" {
			t.Fatalf("revoked submit %+v %v", revoked, err)
		}
		if replay, err := jobs.WithContext(ctx).Submit(submission("rights-granted-submit")); err != nil || replay.Outcome.String() != "forbidden" {
			t.Fatalf("revoked duplicate submit %+v %v", replay, err)
		}
		f.outage(t, h)
		if outage, err := jobs.WithContext(ctx).Submit(submission("rights-outage-submit")); err != nil || outage.Outcome.String() != "unavailable" || outage.Receipt != nil {
			t.Fatalf("decision outage submit %+v %v", outage, err)
		}
		if !reflect.DeepEqual(before, policyFiles(t, o.JobRoot)) {
			t.Fatal("revoked or unavailable decisions changed durable work")
		}
		if reconciled, err := jobs.WithContext(ctx).Reconcile(id); err != nil || reconciled.Outcome.String() != "accepted" {
			t.Fatalf("unmapped reconcile after rights outage %+v %v", reconciled, err)
		}
		// The outage recorded no seal: the identity is still absent, and only this
		// explicit reconciliation seals it now.
		if absent, err := jobs.WithContext(ctx).Reconcile(submission("rights-outage-submit").Identity); err != nil || absent.Outcome.String() != "definitely_not_accepted" {
			t.Fatalf("identity after outage %+v %v", absent, err)
		}
	})
}
