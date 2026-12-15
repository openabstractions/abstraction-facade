package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	download "github.com/openabstractions/abstraction-download/go"
	operators "github.com/openabstractions/abstraction-download/go/abstraction/download/operators"
	request "github.com/openabstractions/abstraction-download/go/abstraction/download/request"
	downloadserve "github.com/openabstractions/abstraction-download/go/serve"
	"github.com/openabstractions/abstraction-facade/go/client"
	identity "github.com/openabstractions/abstraction-identity"
	job "github.com/openabstractions/abstraction-job/go"
	api "github.com/openabstractions/abstraction-job/go/abstraction/job/acceptance"
	rightsclient "github.com/openabstractions/abstraction-rights/go/client"
	rightsenforce "github.com/openabstractions/abstraction-rights/go/service/enforce"
)

// downloadOperatorRun is one runtime serving the person's download operator
// beside the job services, through the real start, resolution and generated
// schema, with one download held live at its origin.
type downloadOperatorRun struct {
	host     *Host
	origin   *httptest.Server
	operator *operators.DownloadOperatorClient
	held     string
	subject  func() rightsclient.Subject
}

// startDownloadOperator starts the runtime with execution as its executor and
// the rights decision f as its method policy, submits one download held at
// its origin, and resolves the download operator with ResolveService and its generated client.
func startDownloadOperator(t *testing.T, ctx context.Context, f deciderFixture, o Options, execution downloadserve.HTTPExecution) downloadOperatorRun {
	t.Helper()
	enforce := JobPolicyFromRights(f.decider, JobRightsActions)
	subjects := make(chan rightsclient.Subject, 16)
	o.JobExecutor = execution
	o.JobMethodPolicy = func(ctx context.Context, peer *identity.Peer, service, method string) error {
		if service != client.DownloadOperatorContract {
			// Submitting this test's own download is outside the rule.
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
	t.Cleanup(stop)
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(server.Close)
	t.Cleanup(func() { close(release) })
	m := fixtureMachine(t, o.Endpoint)
	jobs, err := m.ResolveJobAcceptance(ctx, client.Requirements{})
	if err != nil {
		t.Fatal(err)
	}
	window, err := jobs.WithContext(ctx).GetHistoryWindow()
	if err != nil {
		t.Fatal(err)
	}
	spec := request.Encode(&request.Request{Artifact: request.Artifact{Digest: fmt.Sprintf("sha256:%x", sha256.Sum256([]byte("held"))), Size: 4},
		Sources: []request.Source{{Scheme: "http", Locator: server.URL + "/weights/held-model.bin"}}})
	accepted, err := jobs.WithContext(ctx).Submit(api.Submission{Identity: api.RequestIdentity{Key: "held", HistoryEpoch: window.HistoryEpoch}, Kind: "download", Spec: spec})
	if err != nil || accepted.Receipt == nil {
		t.Fatalf("submit %+v %v", accepted, err)
	}
	binding, err := m.ResolveService(ctx, client.DownloadOperatorContract, client.Requirements{})
	if err != nil {
		t.Fatal(err)
	}
	operator := operators.NewDownloadOperatorClient(binding.Transport().WithContext(ctx))
	var subject rightsclient.Subject
	return downloadOperatorRun{host: h, origin: server, operator: operator, held: accepted.Receipt.OperationID, subject: func() rightsclient.Subject {
		t.Helper()
		if subject.Program != "" {
			return subject
		}
		select {
		case subject = <-subjects:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		return subject
	}}
}

// ListDownloads is decided by abstraction.download/operator.read on
// abstraction.download/operator@1 on every call, through the runtime's real
// rights decision, before any record is read: no rule, a deny, a rule
// revoked between calls and inventory.read alone are forbidden with no row,
// and a decision that cannot be obtained is unavailable (DL-O1, DL-O2).
func TestListDownloadsDecidedPerCall(t *testing.T) {
	skipOnMacOS(t, whyListenerLifecycle)
	eachDecider(t, []string{DownloadOperatorReadAction, JobInventoryAction}, func(t *testing.T, f deciderFixture, o Options) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		run := startDownloadOperator(t, ctx, f, o, downloadserve.HTTPExecution{})
		refused := func(want api.InventoryOutcome) {
			t.Helper()
			page, err := run.operator.ListDownloads("", 64)
			if err != nil || page.Outcome != want || len(page.Rows) != 0 || page.Next != "" {
				t.Fatalf("a refused ListDownloads: %+v %v", page, err)
			}
		}
		refused(api.InventoryOutcomeForbidden)
		subject := run.subject()
		// The job inventory's rule names no app and reads no download row.
		if err := f.policy.Set(subject, JobInventoryAction, JobResource, true); err != nil {
			t.Fatal(err)
		}
		refused(api.InventoryOutcomeForbidden)
		// The operator's rule on the job resource is no rule on the
		// operator's own resource.
		if err := f.policy.Set(subject, DownloadOperatorReadAction, JobResource, true); err != nil {
			t.Fatal(err)
		}
		refused(api.InventoryOutcomeForbidden)
		if err := f.policy.Set(subject, DownloadOperatorReadAction, DownloadOperatorResource, true); err != nil {
			t.Fatal(err)
		}
		page, err := run.operator.ListDownloads("", 64)
		if err != nil || page.Outcome != api.InventoryOutcomePage || len(page.Rows) != 1 || !page.Complete {
			t.Fatalf("ListDownloads under the rule: %+v %v", page, err)
		}
		row := page.Rows[0]
		if row.Head != run.held || row.Group || row.ApplicationTitle == "" || row.Operations != 1 || row.Paused || row.Raised ||
			row.ScheduleClass == "" || row.State == api.WorkStateComplete || row.State == api.WorkStateFailed || row.State == api.WorkStateCancelled {
			t.Fatalf("the held download's row: %+v", row)
		}
		raw, err := operators.ToJSON(page)
		if err != nil {
			t.Fatal(err)
		}
		origin, _ := url.Parse(run.origin.URL)
		for _, secret := range []string{run.origin.URL, origin.Host, origin.Hostname(), "/weights/", subject.Account, subject.Program, strings.ReplaceAll(subject.Program, `\`, `\\`)} {
			if secret != "" && strings.Contains(string(raw), secret) {
				t.Fatalf("a row carries %q: %s", secret, raw)
			}
		}
		// A rule revoked between calls refuses the very next call.
		if err := f.policy.Revoke(subject, DownloadOperatorReadAction, DownloadOperatorResource); err != nil {
			t.Fatal(err)
		}
		refused(api.InventoryOutcomeForbidden)
		if err := f.policy.Set(subject, DownloadOperatorReadAction, DownloadOperatorResource, false); err != nil {
			t.Fatal(err)
		}
		refused(api.InventoryOutcomeForbidden)
		if err := f.policy.Set(subject, DownloadOperatorReadAction, DownloadOperatorResource, true); err != nil {
			t.Fatal(err)
		}
		if page, err := run.operator.ListDownloads("", 64); err != nil || page.Outcome != api.InventoryOutcomePage || len(page.Rows) != 1 {
			t.Fatalf("ListDownloads under the restored rule: %+v %v", page, err)
		}
		f.outage(t, run.host)
		refused(api.InventoryOutcomeUnavailable)
	})
}

// RaiseOperation is decided by abstraction.download/schedule.raise on
// abstraction.download/operator@1 on every call. A program holding the job
// rules alone, acceptance.cancel among them, is forbidden and nothing is
// raised; a refused call answers alike for a held and an absent id; under
// the rule the held download is raised and an absent id reads unknown
// (DL-O1, DL-O3).
func TestRaiseNeedsItsOwnRule(t *testing.T) {
	skipOnMacOS(t, whyListenerLifecycle)
	eachDecider(t, []string{DownloadScheduleRaiseAction, JobCancelAction, JobInventoryAction}, func(t *testing.T, f deciderFixture, o Options) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		raises := &download.Raises{}
		run := startDownloadOperator(t, ctx, f, o, downloadserve.HTTPExecution{Raises: raises})
		raised := func() bool {
			t.Helper()
			store, err := job.NewFileStore(o.JobRoot)
			if err != nil {
				t.Fatal(err)
			}
			rec, err := store.Load(run.held)
			if err != nil {
				t.Fatal(err)
			}
			_, recorded := rec.Extensions[download.RaiseExtension]
			return recorded || raises.Has(run.held)
		}
		refusedAlike := func(want api.OperatorIntentOutcome) {
			t.Helper()
			a, err1 := run.operator.RaiseOperation(run.held)
			b, err2 := run.operator.RaiseOperation("1-absent")
			ra, _ := json.Marshal(a)
			rb, _ := json.Marshal(b)
			if err1 != nil || err2 != nil || a.Outcome != want || string(ra) != string(rb) {
				t.Fatalf("refused raises %s and %s (%v %v)", ra, rb, err1, err2)
			}
			if raised() {
				t.Fatal("a refused raise was recorded")
			}
		}
		refusedAlike(api.OperatorIntentOutcomeForbidden)
		subject := run.subject()
		for _, action := range []string{JobInventoryAction, JobCancelAction} {
			if err := f.policy.Set(subject, action, JobResource, true); err != nil {
				t.Fatal(err)
			}
		}
		refusedAlike(api.OperatorIntentOutcomeForbidden)
		if err := f.policy.Set(subject, DownloadScheduleRaiseAction, DownloadOperatorResource, false); err != nil {
			t.Fatal(err)
		}
		refusedAlike(api.OperatorIntentOutcomeForbidden)
		if err := f.policy.Set(subject, DownloadScheduleRaiseAction, DownloadOperatorResource, true); err != nil {
			t.Fatal(err)
		}
		if v, err := run.operator.RaiseOperation("1-absent"); err != nil || v.Outcome != api.OperatorIntentOutcomeUnknown {
			t.Fatalf("raise an absent id under the rule: %+v %v", v, err)
		}
		if raised() {
			t.Fatal("an absent id's raise touched the held download")
		}
		if v, err := run.operator.RaiseOperation(run.held); err != nil || v.Outcome != api.OperatorIntentOutcomeRequested {
			t.Fatalf("raise under the rule: %+v %v", v, err)
		}
		if !raised() {
			t.Fatal("the raise under the rule was not recorded")
		}
		f.outage(t, run.host)
		if v, err := run.operator.RaiseOperation(run.held); err != nil || v.Outcome != api.OperatorIntentOutcomeUnavailable {
			t.Fatalf("raise during an outage: %+v %v", v, err)
		}
	})
}
