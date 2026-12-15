package grants

import (
	"context"
	"errors"
	"fmt"
	"github.com/openabstractions/abstraction-identity/listen"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"

	identity "github.com/openabstractions/abstraction-identity"
	router "github.com/openabstractions/abstraction-router/go"
	wire "github.com/openabstractions/abstraction-router/go/abstraction/router"
	client "github.com/openabstractions/abstraction-router/go/abstraction/router"
	routerservice "github.com/openabstractions/abstraction-router/go/service"
)

// The chat feature's rules alone, complete on its host and inventory.read,
// read the router's Offer: an app given chat lists the models it may ask for
// (router CONTRACT.md ROUTE-A2; VISION ROUTE-D8 "read under inventory.read").
// Pick decides route, which the chat feature does not hold.
func TestChatFeatureReadsTheRouterOffer(t *testing.T) {
	if err := identity.CanEver(router.Bound); err != nil {
		t.Skip(err)
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"data":[{"id":"offer-model"}]}`))
	}))
	defer upstream.Close()
	r := router.New(router.NewHosted("openrouter", upstream.URL+"/api/v1", router.WireOpenAICompatible, ""))

	rules, err := FeatureRules(Chat, For{Hosts: []string{"openrouter"}})
	if err != nil {
		t.Fatal(err)
	}
	endpoint := routerTestEndpoint(t)
	h, err := routerservice.Listen(endpoint, r)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.EnablePolicy(func(_ context.Context, _ *identity.Peer, action, resource string) error {
		for _, rule := range rules {
			if rule.Action == action && rule.Resource == resource {
				return nil
			}
		}
		return errors.New("not granted")
	}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- h.Serve(ctx) }()
	defer func() { cancel(); <-done }()

	c := client.NewRouterClient(listen.FrameClient{Endpoint: endpoint})
	offered, err := c.Offer(client.OfferRequest{Placement: client.PlacementHosted, Reserve: 4096, Fresh: true})
	if err != nil || offered.Outcome != wire.OfferOutcomeOffered || len(offered.Offers) != 1 {
		t.Fatalf("chat feature Offer = %+v, %v", offered, err)
	}
	var refused *wire.ServiceError
	if _, err := c.Pick(client.PickRequest{Model: "offer-model"}); !errors.As(err, &refused) || refused.Code != wire.ServiceErrorCode(routerservice.CodeForbidden) {
		t.Fatalf("chat feature Pick without the route rule: %v, want a forbidden refusal", err)
	}
}

// routerTestPipes numbers this process's fixture pipes; the process id and
// the counter keep two fixtures apart where the wall clock repeats.
var routerTestPipes atomic.Uint64

func routerTestEndpoint(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		return fmt.Sprintf(`\\.\pipe\grants-router-test-%d-%d`, os.Getpid(), routerTestPipes.Add(1))
	}
	dir, err := os.MkdirTemp("/tmp", "grants-router-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return filepath.Join(dir, "s")
}
