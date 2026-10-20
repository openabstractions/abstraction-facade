package runtime

import (
	"context"
	"errors"
	"reflect"
	"testing"

	identity "github.com/openabstractions/abstraction-identity"
	modelservice "github.com/openabstractions/abstraction-model/go/service"
	"github.com/openabstractions/abstraction-resource/go/instrument"
	resourceservice "github.com/openabstractions/abstraction-resource/go/service"
	router "github.com/openabstractions/abstraction-router/go"
	routerservice "github.com/openabstractions/abstraction-router/go/service"
	"time"
)

// TestServedFamiliesPlacesEachServer is the remote case of catalog@1 Fit: a
// family a paired runtime serves is reported on that runtime, a family this
// computer serves is reported here, and a hosted (cloud) server is no
// setup answer.
func TestServedFamiliesPlacesEachServer(t *testing.T) {
	local := &router.Host{Name: "llama-server"}
	cloud := &router.Host{Name: "openrouter", Hosted: true, Wire: "openai-compatible"}
	paired := &router.Host{Name: "desktop", Hosted: true, Wire: router.WireRemote}
	offers := []router.Offer{
		{Family: "qwen3.6-35b-a3b", Servers: []string{"desktop/llama-server"}},
		{Family: "llama3.2", Servers: []string{"llama-server", "openrouter"}},
		{Family: "gpt-oss", Servers: []string{"openrouter"}},
		{Family: "qwen3-8b", Servers: []string{"desktop"}},
		{Family: "unknown-server", Servers: []string{"gone"}},
	}
	got := servedFamilies(offers, []*router.Host{local, cloud, paired})
	want := []modelservice.ServedFamily{
		{Family: "qwen3.6-35b-a3b", Machine: "desktop"},
		{Family: "llama3.2"},
		{Family: "qwen3-8b", Machine: "desktop"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("served = %+v, want %+v", got, want)
	}
}

func TestModelCatalogPolicyIsTheOfferGate(t *testing.T) {
	var action, resource string
	allow := modelCatalogPolicy(func(_ context.Context, _ *identity.Peer, a, r string) error {
		action, resource = a, r
		return nil
	})
	if err := allow(context.Background(), nil); err != nil || action != routerservice.ActionInventory || resource != routerservice.ResourceInventory {
		t.Fatalf("gate asked %q on %q: %v", action, resource, err)
	}
	down := modelCatalogPolicy(func(context.Context, *identity.Peer, string, string) error { return routerservice.ErrPolicyUnavailable })
	if err := down(context.Background(), nil); !errors.Is(err, modelservice.ErrPolicyUnavailable) {
		t.Fatalf("undecided gate = %v", err)
	}
	refused := modelCatalogPolicy(func(context.Context, *identity.Peer, string, string) error { return errors.New("no") })
	if err := refused(context.Background(), nil); err == nil || errors.Is(err, modelservice.ErrPolicyUnavailable) {
		t.Fatalf("refusal = %v", err)
	}
}

// catalogPool on a real resource table whose instrument reports no
// capacity, as every real instrument does: the card is carved from memory,
// so Fit reads the machine's memory less what the card holds, and a machine
// that reports no pool at all is unavailable.
func TestCatalogPoolOnARealTableWithoutCapacity(t *testing.T) {
	memory := instrument.MachineMemory()
	if memory <= 0 {
		t.Skip("this platform reports no machine memory")
	}
	in := instrument.NewFixed()
	in.Set(instrument.Card0, instrument.FixedResource{Pool: instrument.Memory,
		Samples: []instrument.Sample{{PID: 4242, Program: "llama-server.exe", Image: "llama-server.exe", Amount: 2 << 30}}})
	table := resourceservice.NewTable(in, nil, time.Minute)
	book, err := resourceservice.OpenBook(resourceservice.BookOptions{Table: table})
	if err != nil {
		t.Fatal(err)
	}
	// A card the instrument gives no capacity is carved from memory less the
	// system's reserve (the table's one pool rule).
	free, err := catalogPool(context.Background(), table, book)
	if err != nil || free != instrument.SharedCardCapacity(memory)-2<<30 {
		t.Fatalf("free = %d, %v; machine memory %d, shared card %d", free, err, memory, instrument.SharedCardCapacity(memory))
	}
	own := instrument.NewFixed()
	own.Set(instrument.Card0, instrument.FixedResource{})
	if _, err := catalogPool(context.Background(), resourceservice.NewTable(own, nil, time.Minute), book); err == nil {
		t.Fatal("a machine with no pool read as a pool")
	}
	if _, err := catalogPool(context.Background(), table, nil); err == nil {
		t.Fatal("missing lease facts read as free capacity")
	}
}

func TestCatalogPoolIncludesOutstandingReservations(t *testing.T) {
	in := instrument.NewFixed()
	in.Set(instrument.Card0, instrument.FixedResource{Capacity: 130 << 30})
	table := resourceservice.NewTable(in, nil, time.Minute)
	book, err := resourceservice.OpenBook(resourceservice.BookOptions{Table: table, Hold: func(context.Context, *identity.Peer, string, string) error { return nil }})
	if err != nil {
		t.Fatal(err)
	}
	granted := book.AcquireFree(t.Context(), resourceservice.Subject{Program: "modelhost", Account: "fixture"}, &identity.Peer{}, instrument.Card0, 120<<30)
	if granted.Lease == nil {
		t.Fatal(granted)
	}
	free, err := catalogPool(t.Context(), table, book)
	if err != nil || free != 10<<30 {
		t.Fatal(free, err)
	}
}
