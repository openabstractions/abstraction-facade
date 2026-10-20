package client

import (
	"context"
	"testing"

	api "github.com/openabstractions/abstraction-job/go/abstraction/job/acceptance"
	watch "github.com/openabstractions/abstraction-watch/go"
)

func TestFollowWorkChecksShapeAndFixedReceipt(t *testing.T) {
	id := api.RequestIdentity{Key: "key", HistoryEpoch: "epoch"}
	c, _, _ := jobsFixture(t)
	if err := c.validateObservation(observation(id), id); err != nil {
		t.Fatal(err)
	}
	for name, edit := range map[string]func(*api.WorkObservation){
		"missing snapshot":   func(p *api.WorkObservation) { p.Snapshot = nil },
		"foreign receipt":    func(p *api.WorkObservation) { p.Snapshot.Receipt.Identity.Key = "foreign" },
		"foreign owner":      func(p *api.WorkObservation) { p.Snapshot.Receipt.LogicalOwner = "foreign" },
		"empty cursor":       func(p *api.WorkObservation) { p.Next = "" },
		"same cursor":        func(p *api.WorkObservation) { p.Next = "before" },
		"unchanged snapshot": func(p *api.WorkObservation) { p.Outcome = api.WorkObservationOutcomeUnchanged; p.Next = "before" },
		"refusal snapshot":   func(p *api.WorkObservation) { p.Outcome = api.WorkObservationOutcomeForbidden; p.Next = "" },
	} {
		t.Run(name, func(t *testing.T) {
			h := &operationHandler{follow: func(id api.RequestIdentity, after string, waitMS int64) (api.WorkObservation, error) {
				p := api.WorkObservation{Outcome: api.WorkObservationOutcomeChanged, Next: "next", Snapshot: observation(id).Snapshot, Mechanism: api.WorkObservationMechanismPolled}
				edit(&p)
				return p, nil
			}}
			c.transport = &operationTransport{dispatcher: api.OperationControlDispatcher{Handler: h}}
			if _, err := c.FollowWork(context.Background(), id, "before", 0); err == nil {
				t.Fatal("accepted inconsistent page")
			}
		})
	}
	h := &operationHandler{}
	c.transport = &operationTransport{dispatcher: api.OperationControlDispatcher{Handler: h}}
	page, err := c.FollowWork(context.Background(), id, "", 0)
	if err != nil || page.Snapshot == nil || page.Outcome != api.WorkObservationOutcomeChanged {
		t.Fatal(page, err)
	}
}

func TestFollowWorkOldProviderUnsupportedEndsSequence(t *testing.T) {
	c, _, _ := jobsFixture(t)
	h := &operationHandler{follow: func(api.RequestIdentity, string, int64) (api.WorkObservation, error) {
		return api.WorkObservation{}, api.DispatchError("unknown_method")
	}}
	c.transport = &operationTransport{dispatcher: api.OperationControlDispatcher{Handler: h}}
	count := 0
	c.FollowWorkPages(context.Background(), api.RequestIdentity{Key: "key", HistoryEpoch: "epoch"}, "", 1)(func(p api.WorkObservation, e error) bool {
		count++
		if e != nil || p.Outcome != api.WorkObservationOutcomeUnsupported || p.Snapshot != nil || p.Next != "" {
			t.Fatal(p, e)
		}
		return true
	})
	if count != 1 || h.calls != 1 {
		t.Fatal(count, h.calls)
	}
}

func TestFollowWorkFollowerRestartsGapThenCloses(t *testing.T) {
	c, _, _ := jobsFixture(t)
	id := api.RequestIdentity{Key: "key", HistoryEpoch: "epoch"}
	seen := []string{}
	h := &operationHandler{follow: func(id api.RequestIdentity, after string, waitMS int64) (api.WorkObservation, error) {
		seen = append(seen, after)
		if after == "old" {
			return api.WorkObservation{Outcome: api.WorkObservationOutcomeGap, Next: after, Mechanism: api.WorkObservationMechanismPolled}, nil
		}
		return api.WorkObservation{Outcome: api.WorkObservationOutcomeChanged, Next: "fresh", Snapshot: observation(id).Snapshot, Mechanism: api.WorkObservationMechanismPolled}, nil
	}}
	c.transport = &operationTransport{dispatcher: api.OperationControlDispatcher{Handler: h}}
	f := watch.Follow(context.Background(), "old", func(ctx context.Context, after string) func(func(api.WorkObservation, error) bool) {
		return c.FollowWorkPages(ctx, id, after, 100)
	}, func(p api.WorkObservation) (string, bool) { return p.Next, p.Outcome == api.WorkObservationOutcomeGap })
	page, err := f.Next(context.Background())
	f.Close()
	if err != nil || page.Snapshot == nil || len(seen) < 2 || seen[0] != "old" || seen[1] != "" {
		t.Fatal(page, err, seen)
	}
}

// JOB-N3: FollowJob goes out as its own method with the caller's cursor and
// wait, its page is checked as FollowWork's is, and an operations@1 provider
// before it reads unsupported.
func TestFollowJobSendsItsOwnMethodAndOldProviderReadsUnsupported(t *testing.T) {
	c, _, _ := jobsFixture(t)
	id := api.RequestIdentity{Key: "key", HistoryEpoch: "epoch"}
	var gotAfter string
	var gotWait int64
	h := &operationHandler{followJob: func(id api.RequestIdentity, after string, waitMS int64) (api.WorkObservation, error) {
		gotAfter, gotWait = after, waitMS
		return api.WorkObservation{Outcome: api.WorkObservationOutcomeChanged, Next: "next", Snapshot: observation(id).Snapshot, Mechanism: api.WorkObservationMechanismNative}, nil
	}}
	c.transport = &operationTransport{dispatcher: api.OperationControlDispatcher{Handler: h}}
	page, err := c.FollowJob(context.Background(), id, "before", 1234)
	if err != nil || page.Outcome != api.WorkObservationOutcomeChanged || page.Next != "next" || gotAfter != "before" || gotWait != 1234 || h.calls != 1 {
		t.Fatal(page, err, gotAfter, gotWait, h.calls)
	}
	h.followJob = func(id api.RequestIdentity, after string, waitMS int64) (api.WorkObservation, error) {
		p := api.WorkObservation{Outcome: api.WorkObservationOutcomeChanged, Next: "next", Snapshot: observation(id).Snapshot, Mechanism: api.WorkObservationMechanismNative}
		p.Snapshot.Receipt.Identity.Key = "foreign"
		return p, nil
	}
	if _, err := c.FollowJob(context.Background(), id, "before", 0); err == nil {
		t.Fatal("accepted a foreign receipt")
	}
	h.followJob = nil
	page, err = c.FollowJob(context.Background(), id, "", 0)
	if err != nil || page.Outcome != api.WorkObservationOutcomeUnsupported || page.Snapshot != nil || page.Next != "" {
		t.Fatal(page, err)
	}
}
