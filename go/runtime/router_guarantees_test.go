package runtime

import (
	"context"
	"testing"
	"time"

	"github.com/openabstractions/abstraction-facade/go/client"
	router "github.com/openabstractions/abstraction-router/go"
)

func TestRouterSetupGuaranteeRequiresExplicitNativeComposition(t *testing.T) {
	for _, declared := range []bool{false, true} {
		t.Run(map[bool]string{false: "older-default", true: "declared"}[declared], func(t *testing.T) {
			o := jobOptions(t)
			o.Router, o.RouterEndpoint = router.New(), fixtureSibling(t, o.Endpoint, "-router")
			if declared {
				o.RouterGuarantees = []string{router.GuaranteeProviderSetup}
			}
			if assertDarwinNativeSocketRefusal(t, o) {
				return
			}
			_, stop := runJobRuntime(t, o)
			defer stop()
			if declared {
				o.RouterGuarantees[0] = "mutated-after-listen"
			}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			machine := fixtureMachine(t, o.Endpoint)
			if _, err := machine.ResolveRouter(ctx, client.Requirements{Scope: client.ScopeLocal}); err != nil {
				t.Fatal("ordinary router unavailable", err)
			}
			_, err := machine.ResolveRouter(ctx, client.Requirements{Scope: client.ScopeLocal, Guarantees: []string{router.GuaranteeProviderSetup}})
			if (err == nil) != declared {
				t.Fatal("guarantee inferred from ordinary router wire", declared, err)
			}
		})
	}
}
