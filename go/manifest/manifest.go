package manifest

import (
	"errors"
	"fmt"
	registrationwire "github.com/openabstractions/abstraction-facade/go/abstraction/facade/registration"
	"github.com/openabstractions/abstraction-facade/go/internal/applicationschema"
	"github.com/openabstractions/abstraction-facade/go/internal/manifesttext"
	"slices"
	"strings"
	"unicode/utf8"

	downloadrequest "github.com/openabstractions/abstraction-download/go/abstraction/download/request"
	legacy "github.com/openabstractions/abstraction-facade/go/abstraction/facade"
	wire "github.com/openabstractions/abstraction-facade/go/abstraction/facade/applications"
	"github.com/openabstractions/abstraction-facade/go/abstraction/facade/appmodel"
	inference "github.com/openabstractions/abstraction-inference/go/abstraction/inference/api"
	rights "github.com/openabstractions/abstraction-rights/go/names"
	router "github.com/openabstractions/abstraction-router/go/abstraction/router"
	"github.com/openabstractions/abstraction-storage/go/digest"
)

// Rename allowance, P4, 2026-11-04: 16 model needs +16 chooser entries
// each gain one byte (profile -> modality), and HostRecipe gains one byte.
const MaxApplicationManifestBytes = 262144 + 16 + 16 + 1

// ValidateApplicationSchema applies the receiving AppModel schema vocabulary.
// Application authors use their generated definition and JSON Schema.
func ValidateApplicationSchema(schema, value []byte) error {
	return applicationschema.ValidateApplicationSchema(schema, value)
}

// RefusedSchemaKeyword returns the keyword a ValidateApplicationSchema error
// names when the schema profile refused one (FAC-M29), or "".
func RefusedSchemaKeyword(err error) string {
	return applicationschema.RefusedKeyword(err)
}

// ManifestOwners supplies native receiving owners, never claims decoded from a
// manifest. ValidateServer must inspect the actual held image/signature and
// shared-host eligibility. PrepareResource selects the registered action's
// actual resource input owner; its result says whether purpose is required.
// Missing owners refuse. Successful parsing establishes no grant, process,
// policy approval, need satisfaction or private-channel ownership.
type ManifestOwners struct {
	ValidateServer  func(*registrationwire.Manifest) error
	PrepareResource func(action, input string) (sensitive bool, err error)
	KnownModality   func(string) bool
	ValidateFile    func(*downloadrequest.Request) error
}

// ParseApplicationManifest decodes the closed @3 document and applies Q61's
// declaration checks before invoking the actual server owner. @2 remains in
// ParseApplicationDescriptor; it never accepts these new members.
func ParseApplicationManifest(data []byte, owners ManifestOwners) (*registrationwire.Manifest, error) {
	if len(data) > MaxApplicationManifestBytes {
		return nil, errors.New("size")
	}
	v, err := registrationwire.DecodeManifest(data)
	if err != nil {
		return nil, err
	}
	// Canonical indentation/escaping can expand a compact embedded document.
	// The two actual byte caps are independent of each member's maximum.
	if len(registrationwire.EncodeManifest(v)) > MaxApplicationManifestBytes {
		return nil, errors.New("size")
	}
	if err = validateApplicationManifest(v, owners); err != nil {
		return nil, err
	}
	return v, nil
}

func manifestReason(reason string) error { return errors.New(reason) }
func boundedManifestText(s string, min, max int) bool {
	return len(s) >= min && len(s) <= max && utf8.ValidString(s) && !strings.ContainsRune(s, 0)
}
func localName(s string) bool {
	if len(s) < 1 || len(s) > 64 || s[0] < 'a' || s[0] > 'z' {
		return false
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_') {
			return false
		}
	}
	return true
}
func commandName(s string) bool {
	p := strings.Split(s, ".")
	return len(p) == 2 && localName(p[0]) && localName(p[1]) && len(s) <= 128
}

func activationName(s string) bool {
	return localName(s) && !slices.Contains(appmodel.BindingTools, s)
}

func validateApplicationManifest(v *registrationwire.Manifest, owners ManifestOwners) error {
	if v.Version != "applications@3" || !slices.Contains(appmodel.Versions, v.Offers.Version) {
		return manifestReason("version")
	}
	seen := map[string]bool{}
	for i, c := range v.Offers.Commands {
		if !commandName(c.Name) || seen[c.Name] || i >= 128 {
			return manifestReason("name:" + c.Name)
		}
		seen[c.Name] = true
		if !c.Class.Known() {
			return manifestReason("class:" + c.Name)
		}
	}
	// Selection declarations are inert names in the existing program policy
	// namespace. Validate the whole list before any native owner is invoked.
	if v.Choosers != nil {
		if len(v.Choosers.Entries) > 16 {
			return manifestReason("choosers")
		}
		names := map[string]bool{}
		for _, entry := range v.Choosers.Entries {
			if !manifesttext.Name.MatchString(entry.Name) || names[entry.Name] || !slices.Contains(router.Profiles, entry.Modality) {
				return manifestReason("choosers")
			}
			names[entry.Name] = true
		}
	}
	// This owner must receive actual held native identity. Program spelling,
	// script_host and publisher metadata cannot establish it.
	if owners.ValidateServer == nil {
		return manifestReason("server")
	}
	if err := owners.ValidateServer(v); err != nil {
		return fmt.Errorf("server: %w", err)
	}
	if !manifesttext.Name.MatchString(v.Name) || !boundedManifestText(v.Title, 1, 256) || !boundedManifestText(v.Description, 0, 4096) || !boundedManifestText(v.Purpose, 0, 4096) {
		return manifestReason("description")
	}
	if len(v.Host.Arguments) > 64 || v.Host.ReadinessDeadlineMs < 100 || v.Host.ReadinessDeadlineMs > 30000 {
		return manifestReason("host")
	}
	for _, arg := range v.Host.Arguments {
		if !boundedManifestText(arg, 1, 4096) {
			return manifestReason("host")
		}
	}
	if err := manifesttext.Validate(legacy.ApplicationDescriptor{Title: v.Title, StartGuidance: v.Description, Activation: &legacy.ApplicationActivationRecipe{Arguments: v.Host.Arguments}}); err != nil {
		return manifestReason("description")
	}
	if len(v.Requests) > 128 || len(v.Network.Hosts) > 64 || len(v.Needs.Files) > 64 || len(v.Needs.Models) > 16 || len(v.Verbs) > 128 {
		return manifestReason("bounds")
	}
	for _, r := range v.Requests {
		if !rights.ValidActionName(r.Action) || len(r.Resource) == 0 || len(r.Resource) > rights.MaxTargetBytes || !boundedManifestText(r.Purpose, 0, 4096) || owners.PrepareResource == nil {
			return manifestReason("request:" + r.Action)
		}
		sensitive, err := owners.PrepareResource(r.Action, r.Resource)
		if err != nil || sensitive && strings.TrimSpace(r.Purpose) == "" {
			return manifestReason("request:" + r.Action)
		}
	}
	seen = map[string]bool{}
	for _, h := range v.Network.Hosts {
		if !manifestHost(h) || seen[h] {
			return manifestReason("network")
		}
		seen[h] = true
	}
	for _, f := range v.Needs.Files {
		if !digest.Valid(f.Artifact.Digest) || f.Artifact.Size < 0 || owners.ValidateFile == nil {
			return manifestReason("file")
		}
		if err := owners.ValidateFile(&f); err != nil {
			return manifestReason("file")
		}
	}
	for _, m := range v.Needs.Models {
		known := slices.Contains(router.Profiles, m.Modality)
		if owners.KnownModality != nil {
			known = owners.KnownModality(m.Modality)
		}
		if !known || !m.Placement.Known() || m.MinimumContext < 0 || m.Reserve < 0 {
			return manifestReason("model")
		}
		seen = map[string]bool{}
		for _, f := range m.RequiredFeatures {
			if !slices.Contains(inference.Features, f) || seen[f] {
				return manifestReason("feature:" + f)
			}
			seen[f] = true
		}
	}
	seen = map[string]bool{}
	for _, verb := range v.Verbs {
		if !activationName(verb.Name) || seen[verb.Name] {
			return manifestReason("verb:" + verb.Name)
		}
		seen[verb.Name] = true
		if !verb.Class.Known() {
			return manifestReason("class:" + verb.Name)
		}
		if _, err := applicationschema.Parse(verb.InputSchema); err != nil {
			return fmt.Errorf("schema:%s: %w", verb.Name, err)
		}
	}
	return nil
}

// This is the credential holder's hostname grammar (holder.go validHost),
// applied to each declaration; use-time credential/reach policy stays there.
func manifestHost(h string) bool {
	if len(h) < 1 || len(h) > 253 {
		return false
	}
	for _, label := range strings.Split(h, ".") {
		if len(label) < 1 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
	}
	return true
}

// ValidateApplicationActivationPayload applies the declared local verb schema
// before an activation handler. Routing/authorization/owned-session checks are
// separate native owners and are required before effects.
func ValidateApplicationActivationPayload(v *registrationwire.Manifest, request *wire.ActivateRequest) error {
	if v == nil || request == nil || request.Application != v.Name {
		return manifestReason("application")
	}
	if len(request.Payload) > 65536 {
		return manifestReason("payload")
	}
	if !activationName(request.Verb) {
		return manifestReason("verb")
	}
	for _, verb := range v.Verbs {
		if verb.Name == request.Verb {
			if err := applicationschema.ValidateApplicationSchema([]byte(verb.InputSchema), nil); err != nil {
				return manifestReason("schema")
			}
			value, err := applicationschema.JSON(request.Payload)
			if err != nil {
				return manifestReason("payload")
			}
			if _, ok := value.(map[string]any); !ok || applicationschema.ValidateApplicationSchema([]byte(verb.InputSchema), []byte(request.Payload)) != nil {
				return manifestReason("payload")
			}
			return nil
		}
	}
	return manifestReason("verb")
}
