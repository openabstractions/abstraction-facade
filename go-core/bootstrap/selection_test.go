package bootstrap

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestInstalledSelectionRefusesTestBinaryByDefault(t *testing.T) {
	t.Setenv(allowInstalledRuntimeInTests, "")
	if !testing.Testing() {
		t.Fatal("test binary was not identified")
	}
	if _, err := SelectInstalled(context.Background()); !errors.Is(err, ErrNoTrustedInstallation) {
		t.Fatalf("default test selection: %v", err)
	}
}

func TestInstalledSelectionTestOptInAndProduction(t *testing.T) {
	for _, row := range []struct {
		name       string
		testBinary bool
		optIn      string
		calls      int
	}{
		{"unset", true, "", 0},
		{"zero", true, "0", 0},
		{"truthy", true, "true", 0},
		{"explicit-live", true, "1", 1},
		{"production-unset", false, "", 1},
		{"production-set", false, "0", 1},
	} {
		t.Run(row.name, func(t *testing.T) {
			calls := 0
			result, err := selectInstalledForCaller(context.Background(), row.testBinary, row.optIn, func(ctx context.Context) (Selection, error) {
				calls++
				deadline, ok := ctx.Deadline()
				if !ok || time.Until(deadline) > 2*time.Second {
					t.Error("selection lost its finite budget")
				}
				return Selection{Endpoint: "fixture-owned-runtime"}, nil
			})
			if calls != row.calls {
				t.Fatalf("native selector calls=%d, want %d", calls, row.calls)
			}
			if row.calls == 0 {
				if !errors.Is(err, ErrNoTrustedInstallation) || result.Endpoint != "" {
					t.Fatalf("refusal: %+v %v", result, err)
				}
			} else if err != nil || result.Endpoint != "fixture-owned-runtime" {
				t.Fatalf("admitted selection: %+v %v", result, err)
			}
		})
	}
}

func TestInstalledSelectionPreservesCancellationAndNativeError(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, optIn := range []string{"", "1"} {
		if _, err := selectInstalledForCaller(ctx, true, optIn, func(context.Context) (Selection, error) {
			t.Fatal("cancelled selection reached native lookup")
			return Selection{}, nil
		}); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	}
	failure := errors.New("fixture native refusal")
	if _, err := selectInstalledForCaller(context.Background(), true, "1", func(context.Context) (Selection, error) {
		return Selection{}, failure
	}); !errors.Is(err, failure) {
		t.Fatal(err)
	}
}
