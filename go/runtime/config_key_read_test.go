package runtime

import (
	"context"
	"errors"
	"testing"

	configservice "github.com/openabstractions/abstraction-config/go/service"
	identity "github.com/openabstractions/abstraction-identity"
	"github.com/openabstractions/abstraction-identity/remote"
	rightsclient "github.com/openabstractions/abstraction-rights/go/client"
)

type configReadDecider struct {
	calls       int
	action, key string
	err         error
}

func (d *configReadDecider) Require(_ context.Context, _ *identity.Peer, action, key string) error {
	d.calls++
	d.action, d.key = action, key
	return d.err
}

func TestConfigKeyReadProofBeforeRightsAndExactRevocation(t *testing.T) {
	ctx := context.Background()
	d := &configReadDecider{}
	if err := ConfigKeyReadPolicyFromRights(d, nil)(ctx, nil, "messages_start_notes"); !errors.Is(err, configservice.ErrKeyReadPolicyUnavailable) || d.calls != 0 {
		t.Fatal("missing proof reached granted rights", err, d.calls)
	}
	unproven := errors.New("registration image no longer matches")
	proof := func(context.Context, *identity.Peer, string) error { return unproven }
	policy := ConfigKeyReadPolicyFromRights(d, proof)
	if err := policy(ctx, nil, "messages_start_notes"); !errors.Is(err, unproven) || d.calls != 0 {
		t.Fatal("unproven peer reached rights", err, d.calls)
	}
	// This is an injected native-owner fixture, never a role/name supplied by a caller.
	proof = func(_ context.Context, _ *identity.Peer, key string) error {
		if key != "messages_start_questions" {
			return unproven
		}
		return nil
	}
	policy = ConfigKeyReadPolicyFromRights(d, proof)
	if err := policy(ctx, nil, "messages_start_questions"); err != nil || d.calls != 1 || d.action != ConfigKeyReadAction || d.key != "messages_start_questions" {
		t.Fatal("wrong exact key decision", err, d)
	}
	if err := policy(ctx, nil, "messages_start_notes"); !errors.Is(err, unproven) || d.calls != 1 {
		t.Fatal("another key inherited designation", err, d.calls)
	}
	d.err = &rightsclient.DecisionError{Outcome: "denied"}
	if err := policy(ctx, nil, "messages_start_questions"); err == nil || errors.Is(err, configservice.ErrKeyReadPolicyUnavailable) || d.calls != 2 {
		t.Fatal("cached granted read after revocation", err, d.calls)
	}
	d.err = errors.New("decision store unavailable")
	if err := policy(ctx, nil, "messages_start_questions"); !errors.Is(err, configservice.ErrKeyReadPolicyUnavailable) || d.calls != 3 {
		t.Fatal("dependency failure became a grant/refusal", err, d.calls)
	}
}

type quietConfigReadDecider struct {
	configReadDecider
	quiet int
}

func (d *quietConfigReadDecider) RequireQuietly(_ context.Context, _ *identity.Peer, action, key string) error {
	d.quiet++
	d.action, d.key = action, key
	return d.err
}

// A settings read never raises a first-use question: a decider that can
// decide quietly is asked quietly, and its refusal stays a refusal.
func TestConfigKeyReadDecidesQuietly(t *testing.T) {
	ctx := context.Background()
	d := &quietConfigReadDecider{}
	proof := func(context.Context, *identity.Peer, string) error { return nil }
	policy := ConfigKeyReadPolicyFromRights(d, proof)
	if err := policy(ctx, nil, "model_context"); err != nil || d.quiet != 1 || d.calls != 0 || d.action != ConfigKeyReadAction || d.key != "model_context" {
		t.Fatal("key read asked or decided the wrong rule", err, d)
	}
	d.err = &rightsclient.DecisionError{Outcome: "not_granted"}
	if err := policy(ctx, nil, "model_context"); err == nil || errors.Is(err, configservice.ErrKeyReadPolicyUnavailable) || d.calls != 0 {
		t.Fatal("a missing rule became a question or an outage", err, d.calls)
	}
}

// A remote or paired peer's key read keeps the ordinary decision path.
func TestConfigKeyReadFromARemotePeerTakesTheOrdinaryPath(t *testing.T) {
	ctx := context.Background()
	d := &quietConfigReadDecider{}
	proof := func(context.Context, *identity.Peer, string) error { return nil }
	policy := ConfigKeyReadPolicyFromRights(d, proof)
	if err := policy(ctx, &identity.Peer{Transport: remote.Transport}, "model_context"); err != nil || d.calls != 1 || d.quiet != 0 {
		t.Fatal("a remote peer's read was decided quietly", err, d.calls, d.quiet)
	}
	if err := policy(ctx, &identity.Peer{Transport: string(identity.TransportNamedPipe)}, "model_context"); err != nil || d.calls != 1 || d.quiet != 1 {
		t.Fatal("a local peer's read was not decided quietly", err, d.calls, d.quiet)
	}
}

// One pass over several keys keeps each key's own answer: an unproven key
// never reaches rights, each proven key gets its own exact decision, and a
// key the proof left out reads as unavailable.
func TestConfigKeyReadSetDecidesEachProvenKey(t *testing.T) {
	ctx := context.Background()
	d := &quietConfigReadDecider{}
	unproven := errors.New("not designated")
	proof := func(_ context.Context, _ *identity.Peer, keys []string) map[string]error {
		out := map[string]error{}
		for _, key := range keys {
			switch key {
			case "model_context":
				out[key] = nil
			case "nas_store":
				out[key] = unproven
			}
		}
		return out
	}
	got := ConfigKeyReadSetPolicyFromRights(d, proof)(ctx, nil, []string{"model_context", "nas_store", "logs_max_use"})
	if got["model_context"] != nil || !errors.Is(got["nas_store"], unproven) || !errors.Is(got["logs_max_use"], configservice.ErrKeyReadPolicyUnavailable) {
		t.Fatal(got)
	}
	if d.quiet != 1 || d.key != "model_context" || d.action != ConfigKeyReadAction {
		t.Fatal("rights decided other than the one proven key", d.quiet, d.key)
	}
	d.err = &rightsclient.DecisionError{Outcome: "denied"}
	if got := ConfigKeyReadSetPolicyFromRights(d, proof)(ctx, nil, []string{"model_context"}); got["model_context"] == nil || errors.Is(got["model_context"], configservice.ErrKeyReadPolicyUnavailable) {
		t.Fatal("a denied proven key", got)
	}
	if got := ConfigKeyReadSetPolicyFromRights(d, nil)(ctx, nil, []string{"model_context"}); !errors.Is(got["model_context"], configservice.ErrKeyReadPolicyUnavailable) {
		t.Fatal("missing proof", got)
	}
}
