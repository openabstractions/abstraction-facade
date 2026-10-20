package runtime

import (
	"context"
	"errors"

	configservice "github.com/openabstractions/abstraction-config/go/service"
	identity "github.com/openabstractions/abstraction-identity"
)

// ConfigEditAction and ConfigEditResource name the rights rule that authorizes
// replacing the service user's configuration rung.
const (
	ConfigEditAction   = "abstraction.config/user.replace"
	ConfigEditResource = "abstraction.config/editor@1"
)

// ConfigEditPolicyFromRights decides before each ReplaceUser. Evaluated denials
// refuse with forbidden; decision failures and unavailable catalogue decisions
// report unavailable. No permit is cached.
func ConfigEditPolicyFromRights(decisions Decider) configservice.EditPolicy {
	return func(ctx context.Context, peer *identity.Peer) error {
		return requireDecision(ctx, decisions, peer, ConfigEditAction, ConfigEditResource, configservice.ErrEditPolicyUnavailable)
	}
}

// ConfigKeyReadPolicyFromRights composes the registration owner's actual
// native-image designation with the exact key rule. Identity/name claims alone
// cannot reach the rights decision, and no permit or designation is cached.
// A key read on this machine never asks the person: it is decided quietly
// where the decider can, and a missing rule refuses. OA's own providers read
// their declared keys under the rule their registration's Keep writes. A
// remote or paired peer keeps the ordinary decision path.
func ConfigKeyReadPolicyFromRights(decisions Decider, proof configservice.KeyReadPolicy) configservice.KeyReadPolicy {
	return func(ctx context.Context, peer *identity.Peer, key string) error {
		if proof == nil {
			return configservice.ErrKeyReadPolicyUnavailable
		}
		if err := proof(ctx, peer, key); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return errors.Join(configservice.ErrKeyReadPolicyUnavailable, err)
		}
		return configKeyReadDecision(ctx, decisions, peer, key)
	}
}

// ConfigKeyReadSetPolicyFromRights is ConfigKeyReadPolicyFromRights for one
// pass over several keys: proof answers every key from one registration and
// image check, and each proven key then gets its own exact rights decision.
func ConfigKeyReadSetPolicyFromRights(decisions Decider, proof configservice.KeyReadSetPolicy) configservice.KeyReadSetPolicy {
	return func(ctx context.Context, peer *identity.Peer, keys []string) map[string]error {
		out := make(map[string]error, len(keys))
		if proof == nil {
			for _, key := range keys {
				out[key] = configservice.ErrKeyReadPolicyUnavailable
			}
			return out
		}
		proven := proof(ctx, peer, keys)
		for _, key := range keys {
			if _, done := out[key]; done {
				continue
			}
			err, ok := proven[key]
			switch {
			case !ok:
				err = configservice.ErrKeyReadPolicyUnavailable
			case err != nil:
			case ctx.Err() != nil:
				err = errors.Join(configservice.ErrKeyReadPolicyUnavailable, ctx.Err())
			default:
				err = configKeyReadDecision(ctx, decisions, peer, key)
			}
			out[key] = err
		}
		return out
	}
}

// configKeyReadDecision is the exact key.read rights decision for a proven
// peer: quiet on this machine, the ordinary path for a remote or paired peer.
func configKeyReadDecision(ctx context.Context, decisions Decider, peer *identity.Peer, key string) error {
	if remotePeer(peer) {
		return requireDecision(ctx, decisions, peer, ConfigKeyReadAction, key, configservice.ErrKeyReadPolicyUnavailable)
	}
	return quietDecision(ctx, decisions, peer, ConfigKeyReadAction, key, configservice.ErrKeyReadPolicyUnavailable)
}
