package appmodelhost

import (
	"context"
	"errors"
	wire "github.com/openabstractions/abstraction-facade/go/abstraction/facade"
	"io"
	"strings"
	"testing"
)

func TestServiceIssuedInstanceAndWithdrawal(t *testing.T) {
	lib := library(t)
	announced, withdrawn := 0, 0
	calls := presenceCalls{
		announce: func(ctx context.Context, key string, p wire.ApplicationPresence) (wire.ApplicationChange, error) {
			announced++
			if !strings.HasPrefix(key, "a3.") || p.Instance != "" || p.Application != "fixture" || p.LeaseMs != 30000 {
				t.Fatalf("announcement %+v", p)
			}
			return wire.ApplicationChange{Outcome: wire.ApplicationOutcomeApplied, Instance: "service-issued-fixture"}, nil
		},
		withdraw: func(ctx context.Context, app, instance string) error {
			withdrawn++
			if app != "fixture" || instance != "service-issued-fixture" {
				t.Fatal("wrong native instance withdrawn")
			}
			return nil
		},
	}
	out := &output{}
	err := servePresence(context.Background(), calls, lib, "fixture", "0", io.NopCloser(strings.NewReader("{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"tools/list\"}\n")), out)
	if err != nil {
		t.Fatal(err)
	}
	if announced != 1 || withdrawn != 1 || out.Len() == 0 {
		t.Fatal("native lifetime incomplete")
	}
}

func TestUncertainOrRefusedAnnouncementDoesNotCreateHost(t *testing.T) {
	for _, uncertain := range []bool{false, true} {
		count := 0
		sentinel := errors.New("lost initial reply")
		calls := presenceCalls{announce: func(context.Context, string, wire.ApplicationPresence) (wire.ApplicationChange, error) {
			count++
			if uncertain {
				return wire.ApplicationChange{}, sentinel
			}
			return wire.ApplicationChange{Outcome: wire.ApplicationOutcomeForbidden, Reason: "proof"}, nil
		}, withdraw: func(context.Context, string, string) error { t.Fatal("unadmitted instance withdrawn"); return nil }}
		out := &output{}
		err := servePresence(context.Background(), calls, "never-loaded-relative.dll", "fixture", "0", io.NopCloser(strings.NewReader("")), out)
		if err == nil || count != 1 || out.Len() != 0 {
			t.Fatal("announcement refusal was bypassed or replayed")
		}
		if uncertain && !errors.Is(err, sentinel) {
			t.Fatal("uncertainty hidden")
		}
	}
}

func TestRenewalRequiresCurrentServiceInstance(t *testing.T) {
	for _, current := range []wire.ApplicationChange{{Outcome: wire.ApplicationOutcomeApplied, Instance: "kept"}, {Outcome: wire.ApplicationOutcomeApplied, Instance: "replacement"}, {Outcome: wire.ApplicationOutcomeForbidden, Reason: "proof"}} {
		calls := presenceCalls{announce: func(ctx context.Context, key string, p wire.ApplicationPresence) (wire.ApplicationChange, error) {
			if p.Instance != "kept" || p.Application != "fixture" || p.LeaseMs != 30000 || !strings.HasPrefix(key, "a3.") {
				t.Fatal("renewal lost its owner binding")
			}
			return current, nil
		}}
		err := renewPresence(context.Background(), calls, "fixture", "kept")
		if (err == nil) != (current.Outcome == wire.ApplicationOutcomeApplied && current.Instance == "kept") {
			t.Fatal("stale/refused renewal accepted")
		}
	}
}
