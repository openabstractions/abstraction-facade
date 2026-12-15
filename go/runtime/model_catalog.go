package runtime

import (
	"context"
	"errors"
	"fmt"
	"strings"

	identity "github.com/openabstractions/abstraction-identity"
	modelservice "github.com/openabstractions/abstraction-model/go/service"
	"github.com/openabstractions/abstraction-resource/go/instrument"
	resourceservice "github.com/openabstractions/abstraction-resource/go/service"
	router "github.com/openabstractions/abstraction-router/go"
	routerservice "github.com/openabstractions/abstraction-router/go/service"
)

// modelCatalogSources binds catalog@1 Fit to this runtime's own resource
// table and router (research/first-run/DECISION.md §4), over the catalogue
// catalogue answers. Fit owns the rule; the pool and served reads only report
// the machine and what runtimes serve.
func modelCatalogSources(r *router.Router, table *resourceservice.Table, leases *resourceservice.Book, catalogue func(context.Context) (modelservice.Catalogue, error)) modelservice.CatalogSources {
	return modelservice.CatalogSources{
		Catalogue: catalogue,
		Pool:      func(ctx context.Context) (int64, error) { return catalogPool(ctx, table, leases) },
		Measured:  func(context.Context) bool { return table.Measured(instrument.Card0) },
		Served: func(ctx context.Context, profile string) ([]modelservice.ServedFamily, error) {
			return catalogServed(ctx, r, profile)
		},
	}
}

// ModelCatalogSources is catalog@1 Fit's reads bound to a runtime's own
// router and resource table, for a runtime-side reader of the same Fit, such
// as applications@3 RequestSetup's already-set-up and cannot-run answers.
func ModelCatalogSources(r *router.Router, table *resourceservice.Table, leases *resourceservice.Book, catalogue func(context.Context) (modelservice.Catalogue, error)) modelservice.CatalogSources {
	return modelCatalogSources(r, table, leases, catalogue)
}

// catalogPool is what the fit rule compares against: card:0's pool by the
// resource table's own pool rule (Table.Pool, the rule the lease book admits
// by), less measured use and unoccupied live reservations through Book.Free. A card carved
// from memory, or one the instrument cannot read, takes the machine's memory
// as its pool (RES-L2). A machine that reports no pool at all is unavailable.
func catalogPool(ctx context.Context, table *resourceservice.Table, leases *resourceservice.Book) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	pool := table.Pool(instrument.Card0)
	if pool <= 0 {
		return 0, errors.New("model catalogue: this machine reports no memory pool")
	}
	return leases.Free(instrument.Card0, false)
}

// catalogServed lists the families the router offers for profile on this
// computer and on paired runtimes. A hosted (cloud) server serves no
// download decision: the person chooses those through their own flow.
func catalogServed(ctx context.Context, r *router.Router, profile string) ([]modelservice.ServedFamily, error) {
	offers, _, err := r.OfferContext(ctx, router.Request{Op: router.OpOffer, Profile: profile, Placement: router.PlacementAny})
	if err != nil {
		return nil, err
	}
	return servedFamilies(offers, r.Hosts()), nil
}

// servedFamilies classifies each offer's servers: a server on this machine
// serves here, <remote>/<server> and an oa-remote@1 host serve on that paired
// runtime, and a hosted (cloud) server is left out.
func servedFamilies(offers []router.Offer, hosts []*router.Host) []modelservice.ServedFamily {
	byName := map[string]*router.Host{}
	for _, h := range hosts {
		byName[h.Name] = h
	}
	served := []modelservice.ServedFamily{}
	for _, offer := range offers {
		for _, server := range offer.Servers {
			if remote, _, paired := strings.Cut(server, "/"); paired {
				served = append(served, modelservice.ServedFamily{Family: offer.Family, Machine: remote})
				continue
			}
			h := byName[server]
			switch {
			case h == nil:
			case !h.Hosted:
				served = append(served, modelservice.ServedFamily{Family: offer.Family})
			case h.Wire == router.WireRemote:
				served = append(served, modelservice.ServedFamily{Family: offer.Family, Machine: server})
			}
		}
	}
	return served
}

// modelCatalogPolicy gates Fit like router@1 Offer: abstraction.router/
// inventory.read on abstraction.router/inventory (VISION L2475), since a
// served entry discloses an offer.
func modelCatalogPolicy(policy routerservice.Policy) func(context.Context, *identity.Peer) error {
	return func(ctx context.Context, peer *identity.Peer) error {
		err := policy(ctx, peer, routerservice.ActionInventory, routerservice.ResourceInventory)
		if err != nil && errors.Is(err, routerservice.ErrPolicyUnavailable) {
			return fmt.Errorf("%w: %v", modelservice.ErrPolicyUnavailable, err)
		}
		return err
	}
}
