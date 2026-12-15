package grants

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"

	"github.com/openabstractions/abstraction-facade/go/abstraction/facade/appmodel"
	rights "github.com/openabstractions/abstraction-rights/go"
	wire "github.com/openabstractions/abstraction-rights/go/abstraction/rights/api"
)

const AppCommandProfile = "abstraction.facade/app-command@1"

// AppCommandTarget is one app's declared command. The class belongs to the
// action, and the receiving gateway takes both from the current declaration.
type AppCommandTarget struct {
	App     string `json:"app"`
	Command string `json:"command"`
}

func appCommandBytes(target AppCommandTarget) ([]byte, error) {
	if !agentApplicationName.MatchString(target.App) || len(target.Command) > 128 || !keptCommandName.MatchString(target.Command) {
		return nil, errors.New("facade: invalid app command")
	}
	return json.Marshal(target)
}

func DecodeAppCommandTarget(raw []byte) (AppCommandTarget, error) {
	var target AppCommandTarget
	var compact bytes.Buffer
	if len(raw) > keptTargetMaxBytes || json.Compact(&compact, raw) != nil || json.Unmarshal(compact.Bytes(), &target) != nil {
		return target, errors.New("facade: invalid app command")
	}
	canonical, err := appCommandBytes(target)
	if err != nil || !bytes.Equal(canonical, compact.Bytes()) {
		return target, errors.New("facade: noncanonical app command")
	}
	return target, nil
}

func AppCommandSelection(action string, target AppCommandTarget) (wire.PermissionSelection, error) {
	if !slices.Contains(appmodel.CommandActions, action) {
		return wire.PermissionSelection{}, errors.New("facade: invalid command class")
	}
	raw, err := appCommandBytes(target)
	if err != nil {
		return wire.PermissionSelection{}, err
	}
	return wire.PermissionSelection{
		Permission: wire.PermissionKey{Action: action, ResourceProfile: AppCommandProfile},
		Selector:   wire.ResourceSelector{Kind: wire.ResourceSelectorKindOne, Target: raw},
	}, nil
}

func appCommandDefinitions() []wire.SelectorPermissionDefinition {
	definitions := make([]wire.SelectorPermissionDefinition, 0, len(appmodel.CommandActions))
	for _, row := range applicationPermissionDefinitions() {
		row.ResourceProfile = AppCommandProfile
		row.ResourceType = "abstraction.facade.AppCommandTarget"
		row.Operations = []string{"abstraction.facade/applications@3#Call"}
		row.FirstUse = wire.PermissionFirstUseNone
		row.Disclosure = "Use one named command in the selected application."
		row.Lifecycle = "The registered application and its command in this class. The current declaration and caller restrictions still apply."
		definitions = append(definitions, wire.SelectorPermissionDefinition{
			Definition: row, Label: "Use one app command",
			SupportedSelectors: []wire.ResourceSelectorKind{wire.ResourceSelectorKindOne},
			FirstUseSelectors:  []wire.ResourceSelectorKind{},
			Collection:         "abstraction.facade/app-commands@1", RequestType: row.ResourceType,
		})
	}
	return definitions
}

func appCommandProfile() rights.ResourceProfile {
	prepare := func(raw []byte) ([]byte, error) {
		target, err := DecodeAppCommandTarget(raw)
		if err != nil {
			return nil, err
		}
		return appCommandBytes(target)
	}
	return rights.ResourceProfile{
		Prepare: prepare,
		Validate: func(raw []byte) bool {
			canonical, err := prepare(raw)
			return err == nil && bytes.Equal(canonical, raw)
		},
		Equal: bytes.Equal,
		Describe: func(raw []byte) (string, error) {
			target, err := DecodeAppCommandTarget(raw)
			return target.Command + " in " + target.App, err
		},
	}
}
