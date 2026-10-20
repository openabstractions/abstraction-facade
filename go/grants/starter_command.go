package grants

import (
	"bytes"
	"encoding/json"
	"errors"
	"unicode/utf8"

	"github.com/openabstractions/abstraction-facade/go/abstraction/facade/appmodel"
	rights "github.com/openabstractions/abstraction-rights/go"
	wire "github.com/openabstractions/abstraction-rights/go/abstraction/rights/api"
)

// StarterCommandProfile is the resource profile of a manifest request that
// restricts one of the manifest's commands to the instance's starter
// (architect ruling 2026-11-26, starter command):
//
//	{"action": "abstraction.facade/command.<class>", "resource": {"command": "<kind>.<verb>", "caller": "starter"}, "purpose": "..."}
//
// It is a restriction. It defines no selector and no grant, and no Allow is
// saved against it: its catalogue entries are unserved.
const StarterCommandProfile = "abstraction.facade/starter-command@1"

// StarterCaller is the one value of a starter-command resource's caller.
const StarterCaller = "starter"

type starterCommandResource struct {
	Command string `json:"command"`
	Caller  string `json:"caller"`
}

// DecodeStarterCommandResource reads a starter-command resource: one JSON
// object with exactly the members command and caller, in that order, and
// caller "starter". Whitespace aside, the resource must equal its own
// encoding, so a member in another case, a repeated or extra member, or
// trailing bytes refuse it and every reader of the signed manifest reads the
// same command.
func DecodeStarterCommandResource(raw []byte) (string, bool) {
	var compact bytes.Buffer
	if len(raw) > keptTargetMaxBytes || json.Compact(&compact, raw) != nil {
		return "", false
	}
	var r starterCommandResource
	if json.Unmarshal(compact.Bytes(), &r) != nil || r.Caller != StarterCaller || r.Command == "" || len(r.Command) > 128 || !utf8.ValidString(r.Command) {
		return "", false
	}
	canonical, err := json.Marshal(r)
	if err != nil || !bytes.Equal(canonical, compact.Bytes()) {
		return "", false
	}
	return r.Command, true
}

// starterCommandDefinitions are the unserved catalogue entries, one per
// command class, that a starter-command request is checked against.
func starterCommandDefinitions() []wire.SelectorPermissionDefinition {
	defs := make([]wire.SelectorPermissionDefinition, 0, len(appmodel.CommandActions))
	for _, action := range appmodel.CommandActions {
		defs = append(defs, wire.SelectorPermissionDefinition{Definition: wire.PermissionDefinition{
			Action: action, OwnerContract: "abstraction.facade/appmodel@1", Operations: []string{"abstraction.facade/applications@3#Call"},
			ResourceProfile: StarterCommandProfile, ResourceType: "abstraction.facade.StarterCommandResource", EnforcedBy: []string{},
			Disclosure: "Only the agent whose start receipt names an OpenAbstractions-started instance may call this one declared command on it; the person calls it from the Panel. The declaration grants nothing.",
			Lifecycle:  "One command of one kept manifest revision. The start receipt lives with the instance's session in one runtime run.", FirstUse: wire.PermissionFirstUseNone,
		}, Label: "Only the instance's starter", SupportedSelectors: []wire.ResourceSelectorKind{}, FirstUseSelectors: []wire.ResourceSelectorKind{},
			Collection: "abstraction.facade/kept-applications@1", RequestType: "abstraction.facade.StarterCommandResource"})
	}
	return defs
}

func starterCommandProfile() rights.ResourceProfile {
	return rights.ResourceProfile{Prepare: func(raw []byte) ([]byte, error) {
		command, ok := DecodeStarterCommandResource(raw)
		if !ok {
			return nil, errors.New("facade: invalid starter command resource")
		}
		return json.Marshal(starterCommandResource{Command: command, Caller: StarterCaller})
	}, Validate: func(raw []byte) bool {
		command, ok := DecodeStarterCommandResource(raw)
		canonical, err := json.Marshal(starterCommandResource{Command: command, Caller: StarterCaller})
		return ok && err == nil && bytes.Equal(canonical, raw)
	}, Equal: bytes.Equal, Describe: func(raw []byte) (string, error) {
		command, ok := DecodeStarterCommandResource(raw)
		if !ok {
			return "", errors.New("facade: invalid starter command resource")
		}
		return command, nil
	}}
}
