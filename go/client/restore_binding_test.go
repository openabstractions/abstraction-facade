//go:build windows || linux

package client_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/openabstractions/abstraction-facade/go-core/bootstrap"
	"github.com/openabstractions/abstraction-facade/go-core/resolution"
	wire "github.com/openabstractions/abstraction-facade/go/abstraction/facade"
	client "github.com/openabstractions/abstraction-facade/go/client"
	identity "github.com/openabstractions/abstraction-identity"
	"github.com/openabstractions/abstraction-identity/go/privatedir/privatetest"
	"github.com/openabstractions/abstraction-identity/listen"
	api "github.com/openabstractions/abstraction-job/go/abstraction/job/acceptance"
	"github.com/openabstractions/abstraction-job/go/abstraction/job/recipes"
)

// savedJobs answers GetHistoryWindow and Reconcile for one logical owner.
type savedJobs struct{ owner string }

func (h savedJobs) GetHistoryWindow() (api.HistoryWindow, error) {
	return api.HistoryWindow{LogicalOwner: h.owner, HistoryEpoch: "epoch", MinimumRetentionMs: 60000}, nil
}
func (h savedJobs) Submit(api.Submission) (api.AcceptanceResult, error) {
	return api.AcceptanceResult{}, errors.New("unexpected submit")
}
func (h savedJobs) SubmitWithExtensions(api.SubmissionWithExtensions) (api.AcceptanceResult, error) {
	return api.AcceptanceResult{}, errors.New("unexpected submit")
}
func (h savedJobs) SubmitSet(api.JobSet) (api.SetAcceptance, error) {
	return api.SetAcceptance{}, errors.New("unexpected submit")
}
func (h savedJobs) Reconcile(id api.RequestIdentity) (api.AcceptanceResult, error) {
	return api.AcceptanceResult{Outcome: api.AcceptanceOutcomeAccepted, Receipt: &api.Receipt{Identity: id, LogicalOwner: h.owner, OperationID: "op", HistoryRetentionMs: 60000}}, nil
}
func (h savedJobs) CancelWork(api.RequestIdentity) (api.CancellationResult, error) {
	return api.CancellationResult{Outcome: api.CancellationOutcomeRequested}, nil
}

// serveSavedJobs answers generated acceptance frames on a real Program-bound
// endpoint owned by this test process.
func serveSavedJobs(t *testing.T, ctx context.Context, owner string) string {
	t.Helper()
	endpoint := savedJobsEndpoint(t)
	listener, err := listen.Listen(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				call, err := listen.ReceiveFramed(ctx, conn, listen.Program, 1<<20)
				if err != nil {
					conn.Close()
					return
				}
				defer call.Close()
				dispatcher := api.RecoverableAcceptanceDispatcher{Handler: savedJobs{owner: owner}}
				if reply, err := dispatcher.ExchangeFrame(call.Frame); err == nil {
					call.Reply(reply)
				}
			}()
		}
	}()
	return endpoint
}

// A saved job binding is bound again under the installation's identity or the
// provider trust policy, and the saved owner is checked by the generated calls.
func TestRestoreBindingAuthenticatesSavedServer(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	endpoint := serveSavedJobs(t, ctx, "owner")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	current, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	expected := listen.ServerExpectation{Principal: identity.User{Kind: "windows", SID: current.Uid}, Program: exe}
	if runtime.GOOS == "linux" {
		expected.Principal = identity.User{Kind: "posix", UID: os.Geteuid(), GID: -1}
	}
	installed := func(server listen.ServerExpectation) *client.Machine {
		// The resolver endpoint is never contacted by restoration.
		return client.NewVerified("resolver-not-contacted", server)
	}
	saved := wire.ServiceReference{Provider: "jobs-provider", Capability: "abstraction.job", Contract: client.JobAcceptanceContract,
		Guarantees: []string{"bound"}, Scope: wire.ScopeLocal, Transport: resolution.LocalTransport, Endpoint: endpoint}
	id := api.RequestIdentity{Key: "saved-key", HistoryEpoch: "epoch"}
	reconcile := func(m *client.Machine, owner string) error {
		binding, err := m.RestoreBinding(ctx, client.JobAcceptanceContract, saved)
		if err != nil {
			return err
		}
		out, err := recipes.Reconcile(ctx, binding.Transport(), recipes.ReconcileInput{Identity: id, Owner: owner})
		if err == nil && (out.Result.Receipt == nil || out.Result.Receipt.LogicalOwner != owner) {
			return fmt.Errorf("reconcile answered %+v", out.Result)
		}
		return err
	}

	if err := reconcile(installed(expected), "owner"); err != nil {
		t.Fatalf("reconcile after restore: %v", err)
	}
	wrongProgram := expected
	wrongProgram.Program = filepath.Join(privatetest.Dir(t), "impostor.exe")
	if err := reconcile(installed(wrongProgram), "owner"); !errors.Is(err, listen.ErrServerUntrusted) {
		t.Fatalf("untrusted server restored: %v", err)
	}
	policy := installed(expected).WithProviderTrust(func(context.Context, wire.ServiceReference) (listen.ServerExpectation, error) {
		return wrongProgram, nil
	})
	if err := reconcile(policy, "owner"); !errors.Is(err, listen.ErrServerUntrusted) {
		t.Fatalf("provider trust policy ignored: %v", err)
	}
	var step *recipes.StepError
	if err := reconcile(installed(expected), "another-owner"); !errors.As(err, &step) {
		t.Fatalf("changed owner accepted: %v", err)
	}
	unusable := saved
	unusable.Endpoint = ""
	var refused *client.ResolutionError
	if _, err := installed(expected).RestoreBinding(ctx, client.JobAcceptanceContract, unusable); !errors.As(err, &refused) || refused.Status != client.InvalidResolution {
		t.Fatalf("a reference without an endpoint was restored: %v", err)
	}
	// A reference saved for another service is refused before any call.
	if _, err := installed(expected).RestoreBinding(ctx, client.JobOperationsContract, saved); !errors.As(err, &refused) || refused.Status != client.InvalidResolution {
		t.Fatalf("a reference to another service was restored: %v", err)
	}
	// The test's per-user folders hold no installation.
	if err := reconcile(client.Discover(), "owner"); !errors.Is(err, bootstrap.ErrNoTrustedInstallation) {
		t.Fatalf("missing installation: %v", err)
	}
}
