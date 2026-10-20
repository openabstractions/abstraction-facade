package runtime

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	asks "github.com/openabstractions/abstraction-asks/go"
	wire "github.com/openabstractions/abstraction-asks/go/abstraction/asks/api"
	"github.com/openabstractions/abstraction-identity/listen"
	job "github.com/openabstractions/abstraction-job/go"
	api "github.com/openabstractions/abstraction-job/go/abstraction/job/acceptance"
	"github.com/openabstractions/abstraction-job/go/acceptanceprovider"
	watch "github.com/openabstractions/abstraction-watch/go"
)

// ASK-N1 operation_end: the runtime posts a held notification once its
// operation is terminal, leaves it held while the operation runs or is held
// by no provider, and reports a provider it could not read.
func TestPostEndedPostsOnlyEndedOperations(t *testing.T) {
	book, err := asks.LoadApplicationBook(filepath.Join(t.TempDir(), "application.json"))
	if err != nil {
		t.Fatal(err)
	}
	program := filepath.Join(t.TempDir(), "poster.exe")
	now := time.Now()
	hold := func(key, operation string) string {
		q := wire.NotificationRequest{RequestRef: wire.RequestRef{Key: key, ReplayUntilMs: now.Add(time.Hour).UnixMilli()}, Title: "Done",
			ExpiresMs: now.Add(30 * time.Minute).UnixMilli(), OperationID: operation, Delivery: wire.NotificationDeliveryOperationEnd}
		r, _, err := book.PostNotificationFrom("scope", program, q, listen.Seen{}, asks.Publisher{}, nil)
		if err != nil || r.Outcome != wire.NotificationOutcomeScheduled {
			t.Fatal(r, err)
		}
		return r.ID
	}
	ended, running, foreign, broken := hold("a", "op-ended"), hold("b", "op-running"), hold("c", "op-foreign"), hold("d", "op-broken")
	var reported []error
	postEnded(book, func(id string) (bool, bool, error) {
		switch id {
		case "op-ended":
			return true, true, nil
		case "op-running":
			return false, true, nil
		case "op-broken":
			return false, true, errors.New("unreadable record")
		}
		return false, false, nil
	}, func(err error) { reported = append(reported, err) })
	state := func(id string) wire.NotificationState {
		r, found, err := book.NotificationRecord(id)
		if err != nil || !found {
			t.Fatal(id, found, err)
		}
		return r.State
	}
	if state(ended) != wire.NotificationStatePosted {
		t.Fatal("an ended operation's notification is posted")
	}
	for _, id := range []string{running, foreign, broken} {
		if state(id) != wire.NotificationStateScheduled {
			t.Fatal("a notification whose operation has not ended stays held", id)
		}
	}
	if len(reported) != 1 {
		t.Fatal("an unreadable operation is reported once", reported)
	}
}

// ASK-N1 operation_end is followed, not polled: a held notification posts
// when the job store announces its operation's end, and one scheduled after
// its operation ended posts on the Book's own change (ruling 49.8).
func TestPostEndedFollowsStoreAndBook(t *testing.T) {
	root := t.TempDir()
	p, err := acceptanceprovider.Open(root, "owner")
	if err != nil {
		t.Fatal(err)
	}
	acceptance := p.Bind("scope")
	window, err := acceptance.GetHistoryWindow()
	if err != nil {
		t.Fatal(err)
	}
	submit := func(key string) string {
		id := api.RequestIdentity{Key: key, HistoryEpoch: window.HistoryEpoch}
		r, err := acceptance.Submit(api.Submission{Identity: id, Kind: "fixture", Spec: []byte(`{}`)})
		if err != nil || r.Outcome != api.AcceptanceOutcomeAccepted {
			t.Fatal(r, err)
		}
		return r.Receipt.OperationID
	}
	// A runner of this process completes the operation through its own store.
	store, err := job.NewFileStore(root)
	if err != nil {
		t.Fatal(err)
	}
	complete := func(operation string) {
		claim, err := store.Claim(operation, "runner", time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = store.Update(claim.ID, claim.Lease.Epoch, func(r *job.Record) error { r.State = job.StateComplete; return nil }); err != nil {
			t.Fatal(err)
		}
	}
	book, err := asks.LoadApplicationBook(filepath.Join(t.TempDir(), "application.json"))
	if err != nil {
		t.Fatal(err)
	}
	program := filepath.Join(t.TempDir(), "poster.exe")
	hold := func(key, operation string) string {
		now := time.Now()
		q := wire.NotificationRequest{RequestRef: wire.RequestRef{Key: key, ReplayUntilMs: now.Add(time.Hour).UnixMilli()}, Title: "Done",
			ExpiresMs: now.Add(30 * time.Minute).UnixMilli(), OperationID: operation, Delivery: wire.NotificationDeliveryOperationEnd}
		r, _, err := book.PostNotificationFrom("scope", program, q, listen.Seen{}, asks.Publisher{}, nil)
		if err != nil {
			t.Fatal(r, err)
		}
		return r.ID
	}
	posted := func(id string) {
		t.Helper()
		gate := book.ChangeGate()
		ctx, cancel := testContext(t)
		defer cancel()
		for {
			r, found, err := book.NotificationRecord(id)
			if err != nil || !found {
				t.Fatal(id, found, err)
			}
			if r.State == wire.NotificationStatePosted {
				return
			}
			if ctx.Err() != nil {
				t.Fatal("operation_end notification was not posted", id, r.State)
			}
			// The post is a Book change; wait for the next one.
			gate.Wait(ctx, 5*time.Second, watch.Probe{Read: func() (bool, error) {
				r, _, err := book.NotificationRecord(id)
				return err != nil || r.State == wire.NotificationStatePosted, nil
			}, Recheck: func() error { return nil }})
		}
	}
	h := &Host{jobs: &jobHost{provider: p, root: root}, questionBook: book}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); h.postEndedOperations(ctx) }()
	defer func() { cancel(); <-done }()

	operation := submit("running")
	held := hold("held", operation)
	if r, _, _ := book.NotificationRecord(held); r.State != wire.NotificationStateScheduled {
		t.Fatal("a running operation's notification stays held", r.State)
	}
	complete(operation)
	posted(held)

	endedOperation := submit("ended")
	complete(endedOperation)
	posted(hold("late", endedOperation))
}
