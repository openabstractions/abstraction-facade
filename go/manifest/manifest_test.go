package manifest

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	registrationwire "github.com/openabstractions/abstraction-facade/go/abstraction/facade/registration"
	appservice "github.com/openabstractions/abstraction-facade/go/service/applications"
	"strings"
	"testing"

	request "github.com/openabstractions/abstraction-download/go/abstraction/download/request"
	downloadserve "github.com/openabstractions/abstraction-download/go/serve"
	wire "github.com/openabstractions/abstraction-facade/go/abstraction/facade/applications"
	"github.com/openabstractions/abstraction-facade/go/abstraction/facade/appmodel"
	"github.com/openabstractions/abstraction-rights/go"
	rightswire "github.com/openabstractions/abstraction-rights/go/abstraction/rights/api"
	router "github.com/openabstractions/abstraction-router/go/abstraction/router"
)

func manifestFixture() *registrationwire.Manifest {
	return &registrationwire.Manifest{Version: "applications@3", Name: "app", Title: "App", Offers: appmodel.CommandDeclaration{Version: "appmodel@1"}, Host: registrationwire.HostRecipe{ReadinessDeadlineMs: 100}}
}
func manifestTestOwners() ManifestOwners {
	return ManifestOwners{ValidateServer: func(*registrationwire.Manifest) error { return nil }}
}
func TestApplicationManifestDeclarationBeforeNativeOwner(t *testing.T) {
	for _, count := range []int{128, 129} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			v := manifestFixture()
			for i := 0; i < count; i++ {
				v.Offers.Commands = append(v.Offers.Commands, appmodel.DeclaredCommand{Name: fmt.Sprintf("node.c%d", i), Class: appmodel.CommandClassRead})
			}
			calls := 0
			owners := ManifestOwners{ValidateServer: func(*registrationwire.Manifest) error { calls++; return errors.New("shared") }}
			_, err := ParseApplicationManifest(registrationwire.EncodeManifest(v), owners)
			if count == 129 {
				if err == nil || err.Error() != "name:node.c128" || calls != 0 {
					t.Fatalf("129=%v nativecalls=%d", err, calls)
				}
			} else if err == nil || err.Error() != "server: shared" || calls != 1 {
				t.Fatalf("128=%v nativecalls=%d", err, calls)
			}
		})
	}
	for _, reason := range []string{"version", "name:node.a", "class:node.a"} {
		v := manifestFixture()
		switch reason {
		case "version":
			v.Offers.Version = "future"
		case "name:node.a":
			v.Offers.Commands = []appmodel.DeclaredCommand{{Name: "node.a", Class: appmodel.CommandClassRead}, {Name: "node.a", Class: appmodel.CommandClassRead}}
		case "class:node.a":
			v.Offers.Commands = []appmodel.DeclaredCommand{{Name: "node.a", Class: appmodel.CommandClass(999)}}
		}
		calls := 0
		err := validateApplicationManifest(v, ManifestOwners{ValidateServer: func(*registrationwire.Manifest) error { calls++; return nil }})
		if err == nil || err.Error() != reason || calls != 0 {
			t.Fatalf("%s: %v nativecalls%d", reason, err, calls)
		}
	}
}
func TestApplicationManifestEvidenceAndLegacySeparation(t *testing.T) {
	v := manifestFixture()
	raw := registrationwire.EncodeManifest(v)
	if _, err := ParseApplicationManifest(raw, ManifestOwners{}); err == nil || err.Error() != "server" {
		t.Fatalf("missing evidence=%v", err)
	}
	if _, err := ParseApplicationManifest(raw, manifestTestOwners()); err != nil {
		t.Fatal(err)
	}
	if _, err := appservice.ParseApplicationDescriptor(raw); err == nil {
		t.Fatal("@2 accepted @3 manifest")
	}
	if _, err := ParseApplicationManifest([]byte(`{"name":"app","program":"/app","title":"App","start_guidance":""}`), manifestTestOwners()); err == nil {
		t.Fatal("@3 accepted @2 descriptor")
	}
	if _, err := ParseApplicationManifest([]byte(strings.Repeat(" ", MaxApplicationManifestBytes+1)), manifestTestOwners()); err == nil || err.Error() != "size" {
		t.Fatalf("aggregate=%v", err)
	}
	bad := strings.Replace(string(raw), `"version": "applications@3"`, `"version": "applications@3", "version":"applications@3"`, 1)
	if _, err := ParseApplicationManifest([]byte(bad), manifestTestOwners()); err == nil {
		t.Fatal("duplicate field accepted")
	}
}

func TestApplicationManifestRawAndCanonicalCapsAreIndependent(t *testing.T) {
	v := manifestFixture()
	small := registrationwire.EncodeManifest(v)
	padded := append(bytes.Repeat([]byte(" "), MaxApplicationManifestBytes), small...)
	if _, err := ParseApplicationManifest(padded, manifestTestOwners()); err == nil || err.Error() != "size" {
		t.Fatalf("raw cap: %v", err)
	}
	// Find the actual boundary where compact raw JSON fits but the fixed
	// generated indentation expands it past the whole-manifest cap. Every
	// individual argument remains within its approved4096-byte bound.
	found := false
	for n := 4000; n <= 4096; n++ {
		v.Host.Arguments = make([]string, 64)
		for i := range v.Host.Arguments {
			v.Host.Arguments[i] = strings.Repeat("a", n)
		}
		canonical := registrationwire.EncodeManifest(v)
		var compact bytes.Buffer
		if err := json.Compact(&compact, canonical); err != nil {
			t.Fatal(err)
		}
		if compact.Len() <= MaxApplicationManifestBytes && len(canonical) > MaxApplicationManifestBytes {
			found = true
			calls := 0
			owners := ManifestOwners{ValidateServer: func(*registrationwire.Manifest) error { calls++; return nil }}
			if _, err := ParseApplicationManifest(compact.Bytes(), owners); err == nil || err.Error() != "size" || calls != 0 {
				t.Fatalf("canonical cap: %v, native calls%d", err, calls)
			}
			break
		}
	}
	if !found {
		t.Fatal("no compact/raw versus canonical boundary fixture")
	}
}
func TestApplicationManifestFiniteBoundsAndNeeds(t *testing.T) {
	cases := []struct {
		name string
		edit func(*registrationwire.Manifest)
	}{
		{"args", func(v *registrationwire.Manifest) { v.Host.Arguments = make([]string, 65) }},
		{"budget", func(v *registrationwire.Manifest) { v.Host.ReadinessDeadlineMs = 99 }},
		{"requests", func(v *registrationwire.Manifest) { v.Requests = make([]registrationwire.RequestedPermission, 129) }},
		{"hosts", func(v *registrationwire.Manifest) { v.Network.Hosts = make([]string, 65) }},
		{"host-url", func(v *registrationwire.Manifest) { v.Network.Hosts = []string{"https://example.invalid"} }},
		{"host-duplicate", func(v *registrationwire.Manifest) { v.Network.Hosts = []string{"example.invalid", "example.invalid"} }},
		{"files", func(v *registrationwire.Manifest) { v.Needs.Files = make([]request.Request, 65) }},
		{"unknown-digest", func(v *registrationwire.Manifest) {
			v.Needs.Files = []request.Request{{Artifact: request.Artifact{Digest: "sha256-foreign"}}}
		}},
		{"models", func(v *registrationwire.Manifest) { v.Needs.Models = make([]registrationwire.ModelNeed, 17) }},
		{"unknown-profile", func(v *registrationwire.Manifest) {
			v.Needs.Models = []registrationwire.ModelNeed{{Modality: "fiction", Placement: registrationwire.PlacementLocal}}
		}},
		{"unknown-feature", func(v *registrationwire.Manifest) {
			v.Needs.Models = []registrationwire.ModelNeed{{Modality: "chat", Placement: registrationwire.PlacementLocal, RequiredFeatures: []string{"tools"}}}
		}},
		{"negative-context", func(v *registrationwire.Manifest) {
			v.Needs.Models = []registrationwire.ModelNeed{{Modality: "chat", Placement: registrationwire.PlacementLocal, MinimumContext: -1}}
		}},
		{"verbs", func(v *registrationwire.Manifest) { v.Verbs = make([]registrationwire.ActivationVerb, 129) }},
		{"foreign-kind-name", func(v *registrationwire.Manifest) {
			v.Verbs = []registrationwire.ActivationVerb{{Name: "node.open", Class: appmodel.CommandClassReveal, InputSchema: `{}`}}
		}},
		{"schema-reference", func(v *registrationwire.Manifest) {
			v.Verbs = []registrationwire.ActivationVerb{{Name: "open", Class: appmodel.CommandClassReveal, InputSchema: `{"$ref":"remote"}`}}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			v := manifestFixture()
			c.edit(v)
			if err := validateApplicationManifest(v, manifestTestOwners()); err == nil {
				t.Fatal("invalid declaration accepted")
			}
		})
	}
	v := manifestFixture()
	v.Network.Hosts = []string{"example.invalid"}
	v.Needs.Files = []request.Request{{Artifact: request.Artifact{Digest: "sha256:" + strings.Repeat("a", 64)}}}
	v.Needs.Models = []registrationwire.ModelNeed{{Modality: "chat", Placement: registrationwire.PlacementLocal, MinimumContext: 8192, Reserve: 100, RequiredFeatures: []string{"abstraction.inference/tools@1"}}}
	if err := validateApplicationManifest(v, manifestTestOwners()); err == nil {
		t.Fatal("file admission accepted without owner")
	}
	owners := manifestTestOwners()
	owners.ValidateFile = func(*request.Request) error { return nil }
	if err := validateApplicationManifest(v, owners); err != nil {
		t.Fatal(err)
	} // declaration only; no need is fulfilled or granted.
}
func TestApplicationManifestResourcesRequireActualOwner(t *testing.T) {
	v := manifestFixture()
	v.Requests = []registrationwire.RequestedPermission{{Action: "test.owner/use", Resource: `{"name":"one"}`, Purpose: "Read this item"}}
	if err := validateApplicationManifest(v, manifestTestOwners()); err == nil {
		t.Fatal("resource accepted without owner")
	}
	calls := 0
	owners := manifestTestOwners()
	owners.PrepareResource = func(action, input string) (bool, error) {
		calls++
		if action != "test.owner/use" || input != `{"name":"one"}` {
			return false, errors.New("input")
		}
		return true, nil
	}
	if err := validateApplicationManifest(v, owners); err != nil || calls != 1 {
		t.Fatalf("owner:%v calls%d", err, calls)
	}
	v.Requests[0].Purpose = " "
	if err := validateApplicationManifest(v, owners); err == nil {
		t.Fatal("sensitive purpose absent")
	}
	v.Requests[0].Purpose = "Read"
	v.Requests[0].Resource = `{"permission":{},"target":"forged evidence"}`
	if err := validateApplicationManifest(v, owners); err == nil {
		t.Fatal("caller evidence accepted")
	}
	owners.PrepareResource = func(string, string) (bool, error) { return false, errors.New("owner unavailable") }
	if err := validateApplicationManifest(v, owners); err == nil {
		t.Fatal("owner unavailable accepted")
	}
}

func TestApplicationManifestResourceUsesRightsPreparation(t *testing.T) {
	base, err := rights.NewDefinitionCatalog(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	const action = "test.owner/use"
	const profile = "test.owner/resource@1"
	prepared := []byte(`{"name":"one","epoch":"received"}`)
	calls := 0
	catalog, err := base.WithSelectors([]rightswire.SelectorPermissionDefinition{{Definition: rightswire.PermissionDefinition{Action: action, OwnerContract: "test.owner/service@1", Operations: []string{"Use"}, ResourceProfile: profile, ResourceType: "Target", EnforcedBy: []string{"Use"}, Disclosure: "One fixture resource", Lifecycle: "Current fixture", FirstUse: rightswire.PermissionFirstUseNone, Served: true}, Label: "Use", SupportedSelectors: []rightswire.ResourceSelectorKind{rightswire.ResourceSelectorKindOne}, Collection: "Fixture resources", RequestType: "TargetInput"}}, map[string]rights.ResourceProfile{profile: {
		Prepare: func(raw []byte) ([]byte, error) {
			calls++
			if !bytes.Equal(raw, []byte(`{"name":"one"}`)) {
				return nil, errors.New("invalid owning input")
			}
			return prepared, nil
		},
		Validate: func(raw []byte) bool { return bytes.Equal(raw, prepared) }, Equal: bytes.Equal,
	}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	owners := manifestTestOwners()
	owners.PrepareResource = func(a, input string) (bool, error) {
		defs := catalog.SelectorDefinitions()
		for _, d := range defs {
			if d.Definition.Action == a && d.Definition.Served {
				_, err := catalog.PrepareSelection(rightswire.PermissionSelection{Permission: rightswire.PermissionKey{Action: a, ResourceProfile: d.Definition.ResourceProfile}, Selector: rightswire.ResourceSelector{Kind: rightswire.ResourceSelectorKindOne, Target: []byte(input)}})
				return true, err
			}
		}
		return false, errors.New("unregistered action")
	}
	v := manifestFixture()
	v.Requests = []registrationwire.RequestedPermission{{Action: action, Resource: `{"name":"one"}`, Purpose: "Use fixture"}}
	if err := validateApplicationManifest(v, owners); err != nil || calls != 1 {
		t.Fatalf("actual prepare:%v calls%d", err, calls)
	}
	v.Requests[0].Resource = string(prepared)
	if err := validateApplicationManifest(v, owners); err == nil {
		t.Fatal("received evidence accepted as raw input")
	}
	v.Requests[0].Action = "test.owner/missing"
	if err := validateApplicationManifest(v, owners); err == nil {
		t.Fatal("unknown action accepted")
	}
}

func TestApplicationManifestFileNeedsUseExistingDownloadValidation(t *testing.T) {
	v := manifestFixture()
	v.Needs.Files = []request.Request{{Artifact: request.Artifact{Digest: "sha256:" + strings.Repeat("a", 64)}, Sources: []request.Source{{Scheme: "https", Locator: "https://example.invalid/file", Credential: "fixture"}}}}
	owners := manifestTestOwners()
	calls := 0
	owners.ValidateFile = func(f *request.Request) error {
		calls++
		// Existing pure receiving validator: checks the declared profile's
		// source/credential/constraint grammar and performs no request/job.
		return downloadserve.ValidateRequest(request.Encode(f))
	}
	if err := validateApplicationManifest(v, owners); err != nil || calls != 1 {
		t.Fatalf("download owner: %v calls%d", err, calls)
	}
	v.Needs.Files[0].Sources[0].Scheme = "ftp"
	v.Needs.Files[0].Sources[0].Locator = "ftp://example.invalid/file"
	if err := validateApplicationManifest(v, owners); err == nil {
		t.Fatal("unsupported source accepted")
	}
	v.Needs.Files[0].Sources[0].Scheme = "https"
	v.Needs.Files[0].Sources[0].Locator = "https://example.invalid/file"
	v.Needs.Files[0].Sources[0].Credential = "invalid credential name"
	if err := validateApplicationManifest(v, owners); err == nil {
		t.Fatal("invalid credential reference accepted")
	}
	// A valid declaration supplies no current credential, reach grant or
	// artifact bytes. Those remain activation/use-time receiving owners.
}
func TestApplicationActivationUsesClosedPanelPayload(t *testing.T) {
	v := manifestFixture()
	v.Verbs = []registrationwire.ActivationVerb{{Name: "open", Class: appmodel.CommandClassReveal, InputSchema: `{"type":"object","properties":{"page":{"type":"string","enum":["credentials"]}},"required":["page"],"additionalProperties":false}`}}
	for _, raw := range []string{`{"page":"credentials"}`, `{"page":"credentials","path":"/secret"}`, `{"page":"https://example.invalid"}`, `{}`, `[]`, `{"page":"credentials","page":"credentials"}`} {
		r := &wire.ActivateRequest{Application: "app", Verb: "open", Payload: raw}
		err := ValidateApplicationActivationPayload(v, r)
		if (err == nil) != (raw == `{"page":"credentials"}`) {
			t.Errorf("payload%s=%v", raw, err)
		}
	}
}

func TestApplicationActivationRawPayloadWithoutContext(t *testing.T) {
	v := manifestFixture()
	v.Verbs = []registrationwire.ActivationVerb{{Name: "open", Class: appmodel.CommandClassReveal, InputSchema: `{"type":"object","properties":{"page":{"const":"credentials"}},"required":["page"],"additionalProperties":false}`}}
	raw := "{\n  \"page\" : \"credentials\"\n}\n"
	r := &wire.ActivateRequest{Application: "app", Verb: "open", Payload: raw}
	if err := ValidateApplicationActivationPayload(v, r); err != nil {
		t.Fatal(err)
	}
	if r.Context != "" || r.Payload != raw {
		t.Fatal("initial activation changed its routing context or raw payload")
	}
	answer, err := appservice.ParseHostActivationResult([]byte(`{"outcome":"applied","reason":""}`))
	if err != nil || answer.Outcome != wire.HostActivationOutcomeApplied || answer.Reason != "" {
		t.Fatalf("host delivery answer: %v %v", answer, err)
	}
	// This pure receiving test supplies no UI, owned session or service-ready proof.
}

func TestApplicationActivationBindingNamesReserved(t *testing.T) {
	for _, name := range appmodel.BindingTools {
		t.Run(name, func(t *testing.T) {
			v := manifestFixture()
			v.Verbs = []registrationwire.ActivationVerb{{Name: name, Class: appmodel.CommandClassRead, InputSchema: `{"type":"object"}`}}
			if _, err := ParseApplicationManifest(registrationwire.EncodeManifest(v), manifestTestOwners()); err == nil || err.Error() != "verb:"+name {
				t.Fatalf("reserved manifest verb: %v", err)
			}
			if err := ValidateApplicationActivationPayload(v, &wire.ActivateRequest{Application: "app", Verb: name, Payload: `{}`}); err == nil || err.Error() != "verb" {
				t.Fatalf("reserved payload bypass: %v", err)
			}
		})
	}
	v := manifestFixture()
	v.Verbs = []registrationwire.ActivationVerb{{Name: "app_custom", Class: appmodel.CommandClassRead, InputSchema: `{"type":"object"}`}}
	if _, err := ParseApplicationManifest(registrationwire.EncodeManifest(v), manifestTestOwners()); err != nil {
		t.Fatalf("unreserved local name: %v", err)
	}
}

func TestHostActivationResultSemanticsAndBounds(t *testing.T) {
	for _, outcome := range []wire.HostActivationOutcome{wire.HostActivationOutcomeApplied, wire.HostActivationOutcomeRefused, wire.HostActivationOutcomeUnavailable} {
		for _, reason := range []string{"", strings.Repeat("é", 2048)} {
			v := &wire.HostActivationResult{Outcome: outcome, Reason: reason}
			data := wire.EncodeHostActivationResult(v)
			if _, err := wire.DecodeHostActivationResult(data); err != nil {
				t.Fatal(err)
			}
			got, err := appservice.ParseHostActivationResult(data)
			if outcome == wire.HostActivationOutcomeApplied && reason != "" {
				if err == nil || err.Error() != "activation:reason" {
					t.Fatalf("applied reason: %v", err)
				}
			} else if err != nil || got.Outcome != outcome || got.Reason != reason {
				t.Fatalf("host answer: %v %v", got, err)
			}
		}
	}
	for _, raw := range []string{
		`{"outcome":"ready","reason":""}`, `{"outcome":"accepted","reason":""}`,
		`{"outcome":"applied"}`, `{"reason":""}`,
		`{"outcome":"applied","reason":"","context":{}}`,
		`{"outcome":"applied","reason":"","revision_after":"invented"}`,
		`{"outcome":"applied","reason":"","job":"invented"}`,
		`{"outcome":"applied","outcome":"refused","reason":""}`,
		`{"outcome":"refused","reason":` + fmt.Sprintf("%q", strings.Repeat("é", 2049)) + `}`,
	} {
		if _, err := appservice.ParseHostActivationResult([]byte(raw)); err == nil {
			t.Errorf("invalid host answer accepted: %.80s", raw)
		}
	}
	func() {
		defer func() {
			if _, ok := recover().(*wire.Refusal); !ok {
				t.Error("host writer accepted an oversized UTF-8 reason")
			}
		}()
		wire.EncodeHostActivationResult(&wire.HostActivationResult{Outcome: wire.HostActivationOutcomeRefused, Reason: strings.Repeat("é", 2049)})
	}()
}

func TestApplicationManifestChoosers(t *testing.T) {
	for _, profile := range router.Profiles {
		v := manifestFixture()
		v.Choosers = &registrationwire.Choosers{Entries: []registrationwire.Chooser{{Name: "editor-chat", Modality: profile}}}
		raw := registrationwire.EncodeManifest(v)
		got, err := ParseApplicationManifest(raw, manifestTestOwners())
		if err != nil || got.Choosers == nil || got.Choosers.Entries[0].Modality != profile {
			t.Fatalf("%s: %+v %v", profile, got, err)
		}
	}
	absent := manifestFixture()
	raw := registrationwire.EncodeManifest(absent)
	if bytes.Contains(raw, []byte(`"choosers"`)) {
		t.Fatal("absent declaration changed legacy manifest bytes")
	}
	empty := manifestFixture()
	empty.Choosers = &registrationwire.Choosers{Entries: []registrationwire.Chooser{}}
	got, err := ParseApplicationManifest(registrationwire.EncodeManifest(empty), manifestTestOwners())
	if err != nil || got.Choosers == nil || len(got.Choosers.Entries) != 0 || bytes.Equal(raw, registrationwire.EncodeManifest(empty)) {
		t.Fatal("absent and explicit empty collapsed")
	}
	cases := map[string][]registrationwire.Chooser{
		"unknown": {{Name: "choice", Modality: "invented"}}, "badname": {{Name: "Bad name", Modality: "chat"}},
		"duplicate": {{Name: "choice", Modality: "chat"}, {Name: "choice", Modality: "image"}},
	}
	for i := 0; i < 17; i++ {
		cases["oversized"] = append(cases["oversized"], registrationwire.Chooser{Name: fmt.Sprintf("p%d", i), Modality: "chat"})
	}
	for name, entries := range cases {
		t.Run(name, func(t *testing.T) {
			v := manifestFixture()
			v.Choosers = &registrationwire.Choosers{Entries: entries}
			calls := 0
			// Malformed input crosses the decoder; the generated encoder correctly
			// refuses an out-of-bound native value before it could produce bytes.
			var raw map[string]json.RawMessage
			if err := json.Unmarshal(registrationwire.EncodeManifest(manifestFixture()), &raw); err != nil {
				t.Fatal(err)
			}
			items := []map[string]string{}
			for _, entry := range entries {
				items = append(items, map[string]string{"name": entry.Name, "modality": entry.Modality})
			}
			raw["choosers"], _ = json.Marshal(map[string]any{"entries": items})
			body, _ := json.Marshal(raw)
			_, err := ParseApplicationManifest(body, ManifestOwners{ValidateServer: func(*registrationwire.Manifest) error { calls++; return nil }})
			if err == nil || calls != 0 {
				t.Fatalf("invalid declaration reached native owner: %v calls%d", err, calls)
			}
		})
	}
}
