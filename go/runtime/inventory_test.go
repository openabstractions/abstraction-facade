package runtime

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/openabstractions/abstraction-facade/go/client"
	api "github.com/openabstractions/abstraction-job/go/abstraction/job/acceptance"
)

func TestResolvedInventoryPagesAndDrainedClose(t *testing.T) {
	if programProofUnavailable() {
		t.Skip("current Program proof limitation")
	}
	o := jobOptions(t)
	h, stop := runJobRuntime(t, o)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	m := fixtureMachine(t, o.Endpoint)
	jobs, err := m.ResolveJobAcceptance(ctx, client.Requirements{})
	if err != nil {
		t.Fatal(err)
	}
	w, err := jobs.WithContext(ctx).GetHistoryWindow()
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		r, err := jobs.WithContext(ctx).Submit(api.Submission{Identity: api.RequestIdentity{Key: fmt.Sprint(i), HistoryEpoch: w.HistoryEpoch}, Kind: "download", Spec: []byte(`{"source":"test"}`)})
		if err != nil || r.Outcome.String() != "accepted" {
			t.Fatalf("submit %+v %v", r, err)
		}
	}
	inventory, err := m.ResolveJobInventory(ctx, client.Requirements{})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	cursor := ""
	firstCursor := ""
	for i := 0; i < 20; i++ {
		p, err := inventory.WithContext(ctx).ListWork(cursor, 1)
		if err != nil || p.Outcome.String() != "page" {
			t.Fatalf("page %+v %v", p, err)
		}
		for _, s := range p.Snapshots {
			if seen[s.Receipt.OperationID] {
				t.Fatal("duplicate operation")
			}
			seen[s.Receipt.OperationID] = true
		}
		if firstCursor == "" {
			firstCursor = p.Next
		}
		if p.Complete {
			break
		}
		cursor = p.Next
	}
	if len(seen) != 3 {
		t.Fatalf("inventory lost operations: %d", len(seen))
	}
	gap, err := inventory.WithContext(ctx).ListWork(firstCursor, 1)
	if err != nil || gap.Outcome.String() != "gap" {
		t.Fatalf("old cursor %+v %v", gap, err)
	}
	canceled, abort := context.WithCancel(ctx)
	abort()
	if _, err := inventory.WithContext(canceled).ListWork("", 1); err == nil {
		t.Fatal("canceled wait succeeded")
	}
	if _, err := inventory.WithContext(ctx).ListWork("", 1); err != nil {
		t.Fatal("binding poisoned", err)
	}
	stop()
	p, err := h.jobs.provider.BindInventory("test").ListWork("", 1)
	if err != nil || p.Outcome.String() != "unavailable" {
		t.Fatalf("inventory survived drained host %+v %v", p, err)
	}
}
