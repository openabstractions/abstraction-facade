package runtime

import (
	"errors"
	"testing"

	"github.com/openabstractions/abstraction-facade/go-core/bootstrap"
	"github.com/openabstractions/abstraction-facade/go-core/resolution"
)

func TestRuntimeAndResolvingCallerShareBootstrap(t *testing.T) {
	t.Setenv("ABSTRACTION_RUNTIME_ENDPOINT", "")
	if _, err := configureEndpoints(Options{JobRoot: "configured", JobOwner: "owner"}); !errors.Is(err, bootstrap.ErrNoTrustedInstallation) {
		t.Fatalf("host default lookup: %v", err)
	}
	if endpoint, err := resolution.CheckedDefaultEndpoint(); endpoint != "" || !errors.Is(err, bootstrap.ErrNoTrustedInstallation) {
		t.Fatalf("caller default lookup: %q %v", endpoint, err)
	}
	absent, err := configureEndpoints(Options{Endpoint: "fixture-runtime", LogEndpoint: "fixture-log", ConfigEndpoint: "fixture-config"})
	if err != nil || absent.JobEndpoint != "" {
		t.Fatalf("unconfigured jobs: %+v %v", absent, err)
	}

}

func TestExplicitRuntimeEndpointsRemainVerbatim(t *testing.T) {
	t.Setenv("ABSTRACTION_RUNTIME_ENDPOINT", "environment-override")
	o := Options{Endpoint: "explicit-runtime", LogEndpoint: "explicit-log", ConfigEndpoint: "explicit-config", JobEndpoint: "explicit-job", JobRoot: "configured", JobOwner: "owner"}
	actual, err := configureEndpoints(o)
	if err != nil {
		t.Fatal(err)
	}
	if actual.Endpoint != o.Endpoint || actual.LogEndpoint != o.LogEndpoint || actual.ConfigEndpoint != o.ConfigEndpoint || actual.JobEndpoint != o.JobEndpoint {
		t.Fatal("explicit endpoint changed")
	}
	actual, err = configureEndpoints(Options{LogEndpoint: "fixture-log", ConfigEndpoint: "fixture-config"})
	if err != nil || actual.Endpoint != "environment-override" {
		t.Fatalf("environment override: %+v %v", actual, err)
	}
	if value, err := resolution.CheckedDefaultEndpoint(); err != nil || value != "environment-override" {
		t.Fatalf("caller environment override: %q %v", value, err)
	}
}
