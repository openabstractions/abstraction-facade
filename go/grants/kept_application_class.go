package grants

import (
	"bytes"
	"encoding/json"
	"errors"
	"regexp"

	asks "github.com/openabstractions/abstraction-asks/go"
	askswire "github.com/openabstractions/abstraction-asks/go/abstraction/asks/api"
	wire "github.com/openabstractions/abstraction-rights/go/abstraction/rights/api"
)

const KeptApplicationClassProfile = "abstraction.facade/kept-application-class@1"

// GraphEditCommand is the edit-class command a graph editor declares (P15). The
// gateway reads which commands take this permission from each kept manifest's
// RequestedPermission (ruling 49.4), never from this name.
const GraphEditCommand = "graph.edit"
const graphEditAction = "abstraction.facade/command.edit"

// keptCommandName is a manifest command name: <kind>.<verb>, each part 1..64
// bytes of a-z, 0-9 and _ starting with a letter, at most 128 bytes in all.
var keptCommandName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}\.[a-z][a-z0-9_]{0,63}$`)

// keptTargetMaxBytes bounds one canonical target: a 64-byte application, a
// 128-byte command and two 48-byte tokens with their member names.
const keptTargetMaxBytes = 512

// KeptApplicationClassTarget binds one edit-class command a kept application
// declares to the requester enrollment and the target's Keep identity.
type KeptApplicationClassTarget struct {
	Application string `json:"application"`
	Keep        string `json:"keep"`
	Command     string `json:"command"`
	Class       string `json:"class"`
	Enrollment  string `json:"enrollment"`
}

func validKeptToken(s string) bool {
	if len(s) != 48 {
		return false
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// KeptApplicationClassSelection is called with server-captured identities.
// The gateway checks that the target's kept manifest declares the command in
// the edit class and asks for this permission for it.
func KeptApplicationClassSelection(v KeptApplicationClassTarget) (wire.PermissionSelection, error) {
	if !agentApplicationName.MatchString(v.Application) || !validKeptToken(v.Keep) || !validKeptToken(v.Enrollment) {
		return wire.PermissionSelection{}, errors.New("facade: invalid kept application identity")
	}
	if len(v.Command) > 128 || !keptCommandName.MatchString(v.Command) || v.Class != "edit" {
		return wire.PermissionSelection{}, errors.New("facade: unsupported kept application command")
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return wire.PermissionSelection{}, err
	}
	return wire.PermissionSelection{
		Permission: wire.PermissionKey{Action: graphEditAction, ResourceProfile: KeptApplicationClassProfile},
		Selector:   wire.ResourceSelector{Kind: wire.ResourceSelectorKindOne, Target: raw},
	}, nil
}

// KeptGraphEditTarget accepts only the single canonical selection owned by
// the gateway. The caller must independently prove its live parties.
func KeptGraphEditTarget(effect wire.PermissionEffect) (KeptApplicationClassTarget, bool) {
	if effect.Bundle != nil || len(effect.Selections) != 1 {
		return KeptApplicationClassTarget{}, false
	}
	s := effect.Selections[0]
	if s.Permission.Action != graphEditAction || s.Permission.ResourceProfile != KeptApplicationClassProfile || s.Selector.Kind != wire.ResourceSelectorKindOne {
		return KeptApplicationClassTarget{}, false
	}
	v, err := DecodeKeptApplicationClassTarget(s.Selector.Target)
	return v, err == nil
}

// KeptGraphEditPermission is the typed permission for one kept target. title
// is the target's manifest title.
func KeptGraphEditPermission(subject wire.Subject, target KeptApplicationClassTarget, title string) (asks.TypedPermission, error) {
	s, err := KeptApplicationClassSelection(target)
	operation, ok := ApplicationCommandSentence(target.Class, title)
	if err != nil || !ok {
		return asks.TypedPermission{}, errors.New("facade: invalid kept graph edit permission")
	}
	effect := wire.PermissionEffect{Subject: subject, Selections: []wire.PermissionSelection{s}}
	p := asks.TypedPermission{Effect: effect, Origin: "service", Digest: asks.PermissionEffectDigest(effect), Display: askswire.PermissionDisplay{
		Selections: []askswire.PermissionDisplaySelection{{Operation: operation, Target: title, Collection: "This kept application", Disclosure: "Change what is open through " + target.Command + ". Applied changes appear in Activity."}},
	}}
	if !asks.ValidTypedPermission(p) {
		return asks.TypedPermission{}, errors.New("facade: invalid kept graph edit display")
	}
	return p, nil
}

func DecodeKeptApplicationClassTarget(raw []byte) (KeptApplicationClassTarget, error) {
	var target KeptApplicationClassTarget
	if len(raw) > keptTargetMaxBytes || json.Unmarshal(raw, &target) != nil {
		return target, errors.New("facade: invalid kept application selector")
	}
	selection, err := KeptApplicationClassSelection(target)
	if err != nil || !bytes.Equal(raw, selection.Selector.Target) {
		return target, errors.New("facade: noncanonical kept application selector")
	}
	return target, nil
}
