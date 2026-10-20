package runtime

import (
	"context"
	"testing"
	"time"

	"github.com/openabstractions/abstraction-job/go/acceptanceprovider"
)

func TestCollectJobTmpUsesOnlyAlreadyOpenProvider(t *testing.T) {
	for _, h := range []*Host{nil, {}, {jobs: &jobHost{}}} {
		if removed, err := h.CollectJobTmp(context.Background(), time.Now(), time.Hour); err != nil || len(removed) != 0 {
			t.Fatal(removed, err)
		}
	}
	p, err := acceptanceprovider.Open(t.TempDir(), "collection-fixture")
	if err != nil {
		t.Fatal(err)
	}
	h := &Host{jobs: &jobHost{provider: p}}
	if _, err := h.CollectJobTmp(context.Background(), time.Now(), 0); err == nil {
		t.Fatal("host did not delegate provider refusal")
	}
	if removed, err := h.CollectJobTmp(context.Background(), time.Now(), time.Hour); err != nil || len(removed) != 0 {
		t.Fatal(removed, err)
	}
	h.jobs.closed = true
	if _, err := h.CollectJobTmp(context.Background(), time.Now(), time.Hour); err == nil {
		t.Fatal("closed host admitted collection after its root lifetime")
	}
}

func TestCollectJobPartialsUsesOnlyAlreadyOpenProvider(t *testing.T) {
	for _, h := range []*Host{nil, {}, {jobs: &jobHost{}}} {
		if removed, err := h.CollectJobPartials(context.Background(), time.Now(), time.Hour); err != nil || len(removed) != 0 {
			t.Fatal(removed, err)
		}
	}
	p, err := acceptanceprovider.Open(t.TempDir(), "collection-fixture")
	if err != nil {
		t.Fatal(err)
	}
	h := &Host{jobs: &jobHost{provider: p}}
	if _, err := h.CollectJobPartials(context.Background(), time.Now(), 0); err == nil {
		t.Fatal("host did not delegate provider refusal")
	}
	if removed, err := h.CollectJobPartials(context.Background(), time.Now(), time.Hour); err != nil || len(removed) != 0 {
		t.Fatal(removed, err)
	}
	h.jobs.closed = true
	if _, err := h.CollectJobPartials(context.Background(), time.Now(), time.Hour); err == nil {
		t.Fatal("closed host admitted collection after its root lifetime")
	}
}
