package runtime

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/openabstractions/abstraction-facade/go/client"
	logstore "github.com/openabstractions/abstraction-logging/go/service/store"
)

func TestResolvedLogObservation(t *testing.T) {
	if programProofUnavailable() {
		t.Skip("current Program proof limitation")
	}
	sink, err := logstore.OpenFileSink(filepath.Join(t.TempDir(), "history"))
	if err != nil {
		t.Fatal(err)
	}
	defer sink.Close()
	o := jobOptions(t)
	o.Sink = sink
	h, stop := runJobRuntime(t, o)
	defer stop()
	ctx, cancel := testContext(t)
	defer cancel()
	m := fixtureMachine(t, o.Endpoint)
	observer, err := m.ResolveLoggingObserver(ctx, client.Requirements{})
	if err != nil {
		t.Fatal(err)
	}
	writer, err := m.ResolveLoggingSink(ctx, client.Requirements{})
	if err != nil {
		t.Fatal(err)
	}
	end, err := observer.WithContext(ctx).Observe("", 1, 65536, 0)
	if err != nil || end.Outcome.String() != "page" || !end.AtEnd || len(end.Records) != 0 {
		t.Fatalf("initial end %+v %v", end, err)
	}
	short, stopWait := context.WithTimeout(ctx, 20*time.Millisecond)
	_, err = observer.WithContext(short).Observe(end.Next, 1, 65536, 1000)
	stopWait()
	if err == nil {
		t.Fatal("wait ignored cancellation")
	}
	for _, msg := range []string{"first retained", "second retained"} {
		if err := writer.WithContext(ctx).Write(logRecord(1, msg, nil)); err != nil {
			t.Fatal(err)
		}
	}
	for _, want := range []string{"first retained", "second retained"} {
		page, err := observer.WithContext(ctx).Observe(end.Next, 1, 65536, 1000)
		if err != nil || page.Outcome.String() != "page" || len(page.Records) != 1 || page.Records[0].Msg != want || page.Next == end.Next {
			t.Fatalf("observation %+v %v expected %s", page, err, want)
		}
		end = page
	}
	expired, err := observer.WithContext(ctx).Observe(end.Next, 1, 65536, 5)
	if err != nil || expired.Outcome.String() != "page" || len(expired.Records) != 0 || expired.Next != end.Next || !expired.AtEnd {
		t.Fatalf("wait expiry %+v %v", expired, err)
	}
	h.logging.Close()
	for {
		_, err = m.ResolveLoggingObserver(ctx, client.Requirements{})
		if err != nil {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("logging readiness remained green")
		case <-time.After(time.Millisecond):
		}
	}
	if _, err := m.ResolveConfigReader(ctx, client.Requirements{}); err != nil {
		t.Fatal("logging failure disabled config", err)
	}
}
