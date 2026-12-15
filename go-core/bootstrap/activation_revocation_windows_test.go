package bootstrap

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	identity "github.com/openabstractions/abstraction-identity"

	"github.com/openabstractions/abstraction-facade/go-core/ownpublisher"
)

// revocationEnv starts the installed selection through the production
// verify step, with a cached-revocation check the test controls in place of
// identity's.
func revocationEnv(t *testing.T, fake *fakeActivation, code identity.Code, proof identity.Proof, unknown bool, lines *[]string) activationEnv {
	savedVerify, savedInfo := runtimeImageVerify, runtimeImageInfo
	t.Cleanup(func() { runtimeImageVerify, runtimeImageInfo = savedVerify, savedInfo })
	runtimeImageVerify = func(*os.File) (identity.Code, identity.Proof, bool, error) {
		return code, proof, unknown, nil
	}
	runtimeImageInfo = func(msg string, _ ...any) { *lines = append(*lines, msg) }
	env := fake.env(os.Stat)
	env.verify = systemActivationEnv().verify
	return env
}

// A runtime whose certificate the machine's cache knows as revoked starts
// nothing, and the refusal names the revocation.
func TestActivationRefusesRevokedRuntime(t *testing.T) {
	selection, _ := installedSelection(t)
	fake := &fakeActivation{}
	var lines []string
	env := revocationEnv(t, fake, identity.Code{Status: "signed by a revoked certificate"}, identity.ProofInvalid, false, &lines)
	err := activateWith(context.Background(), selection, env)
	if !errors.Is(err, ErrActivationRefused) || !strings.Contains(err.Error(), "revoked") || len(fake.runs) != 0 {
		t.Fatalf("revoked runtime: %v runs=%v", err, fake.runs)
	}
}

// With no cached revocation answer the signature decides: the OA-signed
// runtime starts, and one line says the revocation was not cached.
func TestActivationStartsAndLogsWhenRevocationUnknown(t *testing.T) {
	selection, program := installedSelection(t)
	fake := &fakeActivation{output: "started\n"}
	var lines []string
	env := revocationEnv(t, fake, ownpublisher.WindowsRelease(), identity.ProofBound, true, &lines)
	if err := activateWith(context.Background(), selection, env); err != nil {
		t.Fatalf("revocation unknown: %v", err)
	}
	if len(fake.runs) != 1 || !identity.SamePathName(fake.runs[0][0], program) {
		t.Fatalf("runs %v, want %s", fake.runs, program)
	}
	logged := 0
	for _, line := range lines {
		if line == "runtime revocation not cached; its signature decides" {
			logged++
		}
	}
	if logged == 0 {
		t.Fatalf("no revocation line: %v", lines)
	}
}
