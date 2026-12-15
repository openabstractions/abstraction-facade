package runtime_test

import (
	"context"
	"errors"
	"fmt"
	"github.com/openabstractions/abstraction-identity/listen"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/openabstractions/abstraction-facade/go/grants"
	oaruntime "github.com/openabstractions/abstraction-facade/go/runtime"
	identity "github.com/openabstractions/abstraction-identity"
	model "github.com/openabstractions/abstraction-model/go"
	modelclient "github.com/openabstractions/abstraction-model/go/abstraction/model/api"
	modelservice "github.com/openabstractions/abstraction-model/go/service"
	router "github.com/openabstractions/abstraction-router/go"
	rwire "github.com/openabstractions/abstraction-router/go/abstraction/router"
	routerclient "github.com/openabstractions/abstraction-router/go/abstraction/router"
	routerservice "github.com/openabstractions/abstraction-router/go/service"
)

// chatGate decides exactly the chat feature's rules, as the rights host does
// for an app granted chat and nothing else.
func chatGate(t *testing.T, host string) routerservice.Policy {
	t.Helper()
	rules, err := grants.FeatureRules(grants.Chat, grants.For{Hosts: []string{host}})
	if err != nil {
		t.Fatal(err)
	}
	return func(_ context.Context, _ *identity.Peer, action, resource string) error {
		for _, rule := range rules {
			if rule.Action == action && rule.Resource == resource {
				return nil
			}
		}
		return errors.New("not granted")
	}
}

// catalogTestPipes numbers this process's fixture pipes; the process id and
// the counter keep two fixtures apart where the wall clock repeats.
var catalogTestPipes atomic.Uint64

func catalogTestEndpoint(t *testing.T, name string) string {
	t.Helper()
	if goruntime.GOOS == "windows" {
		return fmt.Sprintf(`\\.\pipe\runtime-%s-test-%d-%d`, name, os.Getpid(), catalogTestPipes.Add(1))
	}
	dir, err := os.MkdirTemp("/tmp", "runtime-"+name+"-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return filepath.Join(dir, "s")
}

// The chat grant alone (complete on its host and inventory.read) reads both
// router@1 Offer and catalog@1 Fit through the gates this runtime binds:
// an app given chat lists the models it may ask for and what fits.
func TestChatGrantAloneReadsOfferAndFit(t *testing.T) {
	if goruntime.GOOS == "darwin" {
		t.Skip("Program process/path evidence is not implemented on macOS")
	}
	if err := identity.CanEver(router.Bound); err != nil {
		t.Skip(err)
	}
	gate := chatGate(t, "openrouter")
	ctx := context.Background()

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"data":[{"id":"offer-model"}]}`))
	}))
	defer upstream.Close()
	r := router.New(router.NewHosted("openrouter", upstream.URL+"/api/v1", router.WireOpenAICompatible, ""))
	routerEndpoint := catalogTestEndpoint(t, "router")
	rh, err := routerservice.Listen(routerEndpoint, r)
	if err != nil {
		t.Fatal(err)
	}
	if err := rh.EnablePolicy(gate); err != nil {
		t.Fatal(err)
	}
	rctx, stopRouter := context.WithCancel(ctx)
	routerDone := make(chan error, 1)
	go func() { routerDone <- rh.Serve(rctx) }()
	defer func() { stopRouter(); <-routerDone }()
	offered, err := routerclient.NewRouterClient(listen.FrameClient{Endpoint: routerEndpoint}).Offer(routerclient.OfferRequest{Placement: routerclient.PlacementHosted, Reserve: 4096, Fresh: true})
	if err != nil || offered.Outcome != rwire.OfferOutcomeOffered {
		t.Fatalf("chat grant Offer = %+v, %v", offered, err)
	}

	catalogue := modelservice.NewCatalogue("fixture", "1", []modelservice.Offer{{Model: "fixture-chat", Title: "Fixture chat", License: "MIT", Chat: true,
		Files: []modelservice.OfferFile{{Name: "fixture-chat.gguf", Digest: "sha256:" + strings.Repeat("a", 64), Size: 1 << 30}}}})
	sources := modelservice.CatalogSources{
		Catalogue: func(context.Context) (modelservice.Catalogue, error) { return catalogue, nil },
		Pool:      func(context.Context) (int64, error) { return 1 << 40, nil },
		Served:    func(context.Context, string) ([]modelservice.ServedFamily, error) { return nil, nil },
	}
	fit := func(policy routerservice.Policy) modelclient.FitResult {
		t.Helper()
		endpoint := catalogTestEndpoint(t, "model")
		mh, err := modelservice.Listen(endpoint, model.NewServiceRegistry())
		if err != nil {
			t.Fatal(err)
		}
		if err := mh.EnableCatalog(sources, oaruntime.ModelCatalogPolicyForTest(policy)); err != nil {
			t.Fatal(err)
		}
		mctx, stop := context.WithCancel(ctx)
		done := make(chan error, 1)
		go func() { done <- mh.Serve(mctx) }()
		defer func() { stop(); <-done }()
		got, err := modelclient.NewModelCatalogClient(listen.FrameClient{Endpoint: endpoint}).WithContext(ctx).Fit(modelclient.CatalogUseCode)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := fit(gate); got.Outcome != modelclient.FitOutcomeFitted || len(got.Entries) == 0 {
		t.Fatalf("chat grant Fit = %+v", got)
	}
	// The route rule alone, which chat does not hold, reads no Fit.
	routeOnly := func(_ context.Context, _ *identity.Peer, action, resource string) error {
		if action == routerservice.ActionRoute && resource == routerservice.ResourceRoutes {
			return nil
		}
		return errors.New("not granted")
	}
	if got := fit(routeOnly); got.Outcome != modelclient.FitOutcomeForbidden || len(got.Entries) != 0 {
		t.Fatalf("route-only Fit = %+v", got)
	}
}
