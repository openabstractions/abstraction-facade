package client

import (
	"context"
	"errors"
	"testing"

	download "github.com/openabstractions/abstraction-download/go"
	request "github.com/openabstractions/abstraction-download/go/abstraction/download/request"
	"github.com/openabstractions/abstraction-download/go/netcost"
	downloadserve "github.com/openabstractions/abstraction-download/go/serve"
	job "github.com/openabstractions/abstraction-job/go"
	api "github.com/openabstractions/abstraction-job/go/abstraction/job/acceptance"
	"github.com/openabstractions/abstraction-job/go/acceptanceprovider"
)

// olderAcceptance is the real acceptance provider behind a dispatcher that
// predates SubmitWithExtensions: it answers unknown_method before any handler
// runs, so nothing is journaled [JOB-A20]. It counts what the client sent.
type olderAcceptance struct {
	api.RecoverableAcceptance
	older                 bool
	withExtensions, plain int
}

func (o *olderAcceptance) SubmitWithExtensions(r api.SubmissionWithExtensions) (api.AcceptanceResult, error) {
	o.withExtensions++
	if o.older {
		return api.AcceptanceResult{}, &api.ServiceError{Code: api.ServiceErrorCodeUnknownMethod}
	}
	return o.RecoverableAcceptance.SubmitWithExtensions(r)
}

func (o *olderAcceptance) Submit(s api.Submission) (api.AcceptanceResult, error) {
	o.plain++
	return o.RecoverableAcceptance.Submit(s)
}

type acceptanceTransport struct {
	dispatcher api.RecoverableAcceptanceDispatcher
}

func (t acceptanceTransport) ExchangeFrameContext(ctx context.Context, frame []byte) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return t.dispatcher.ExchangeFrame(frame)
}

// An app's download class travels in SubmitWithExtensions and lands in the
// job record as schedule@1. A provider older than the method answers
// unknown_method; the client submits once with Submit under the same
// identity, and the download reads as normal. A submission without
// extensions sends Submit alone [DL-R52, JOB-A20].
func TestJobsDownloadClassFallsBackOnAnOlderProvider(t *testing.T) {
	root := t.TempDir()
	execution := downloadserve.HTTPExecution{NetworkCost: func() (netcost.Source, error) { return nil, errors.New("no cost source") }}
	p, err := acceptanceprovider.OpenWithExecutor(root, "class-owner", execution)
	if err != nil {
		t.Fatal(err)
	}
	store, err := job.NewFileStore(root)
	if err != nil {
		t.Fatal(err)
	}
	spec := request.Encode(&request.Request{Sources: []request.Source{{Scheme: "https", Locator: "https://example.com/model.gguf"}}})
	for _, c := range []struct {
		name       string
		older      bool
		extensions bool
		want       download.Class
		with       int
		plain      int
	}{
		{"current provider", false, true, download.ClassInteractive, 1, 0},
		{"older provider", true, true, download.ClassNormal, 1, 1},
		{"no extensions", false, false, download.ClassNormal, 0, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			handler := &olderAcceptance{RecoverableAcceptance: p.Bind("alice"), older: c.older}
			client, err := NewJobs("test-endpoint", JobsOptions{})
			if err != nil {
				t.Fatal(err)
			}
			client.transport = acceptanceTransport{api.RecoverableAcceptanceDispatcher{Handler: handler}}
			ctx := context.Background()
			window, err := client.GetHistoryWindow(ctx)
			if err != nil {
				t.Fatal(err)
			}
			id := api.RequestIdentity{Key: c.name, HistoryEpoch: window.HistoryEpoch}
			submission := api.Submission{Identity: id, Kind: download.Kind, Spec: spec}
			var extensions map[string]api.Raw
			if c.extensions {
				extensions = scheduleClass(request.ScheduleClasses[0])
			}
			result, err := client.SubmitWithExtensions(ctx, api.SubmissionWithExtensions{Submission: submission, Extensions: extensions})
			if err != nil || result.Outcome != api.AcceptanceOutcomeAccepted {
				t.Fatalf("submit: %+v %v", result, err)
			}
			if handler.withExtensions != c.with || handler.plain != c.plain {
				t.Fatalf("the client sent %d SubmitWithExtensions and %d Submit, want %d and %d", handler.withExtensions, handler.plain, c.with, c.plain)
			}
			rec, err := store.Load(result.Receipt.OperationID)
			if err != nil {
				t.Fatal(err)
			}
			if got := download.ClassOf(rec); got != c.want {
				t.Fatalf("the download reads as %s, want %s (extensions %v)", got, c.want, rec.Extensions)
			}
			// The same identity again, by either method, is the same operation.
			again, err := client.SubmitWithExtensions(ctx, api.SubmissionWithExtensions{Submission: submission, Extensions: scheduleClass(request.ScheduleClasses[2])})
			if err != nil || again.Receipt == nil || again.Receipt.OperationID != result.Receipt.OperationID {
				t.Fatalf("a duplicate submit with other extensions: %+v %v", again, err)
			}
			plain, err := client.Submit(ctx, submission)
			if err != nil || plain.Receipt == nil || plain.Receipt.OperationID != result.Receipt.OperationID {
				t.Fatalf("a duplicate Submit: %+v %v", plain, err)
			}
		})
	}
}

// scheduleClass writes the download schedule extension for class.
func scheduleClass(class string) map[string]api.Raw {
	return map[string]api.Raw{request.SubmitExtensions[0]: api.Raw(`{"class":"` + class + `"}`)}
}
