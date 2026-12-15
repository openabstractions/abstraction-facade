package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	dwire "github.com/openabstractions/abstraction-download/go/abstraction/download/operators"
	wire "github.com/openabstractions/abstraction-rights/go/abstraction/rights/api"
)

func repository(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs("../../../../..")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "scripts", "split.manifest")); os.IsNotExist(err) {
		t.Skip("private monorepo source integration; standalone Facade checkout has no source layout")
	} else if err != nil {
		t.Fatal(err)
	}
	return root
}

// Portable rendering/codec/freshness tests use declaration fixtures. Actual
// authored-source coverage remains the separate integration test and --check.
func fixtureRepository(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	definitions, bundles, err := compiled()
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range append([]string{"serve"}, ownerGoPaths()...) {
		if err := os.MkdirAll(filepath.Join(root, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	for _, owner := range owners {
		path := filepath.Join(root, "openabstractions-flat", "abstraction-"+owner, "README.md")
		if err := os.WriteFile(path, []byte("# "+owner+"\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	actions, services := map[string]bool{}, map[string]map[string]bool{}
	var recordActions []string
	service := func(name string) {
		if services[name] == nil {
			services[name] = map[string]bool{}
		}
	}
	for _, d := range definitions {
		actions[d.Definition.Action] = true
		if d.Definition.OwnerContract == "abstraction.facade/appmodel@1" {
			recordActions = append(recordActions, d.Definition.Action)
		} else {
			service(d.Definition.OwnerContract)
		}
		for _, name := range d.Definition.EnforcedBy {
			service(name)
		}
		for _, operation := range d.Definition.Operations {
			name, method, ok := strings.Cut(operation, "#")
			if !ok {
				t.Fatal("invalid compiled operation", operation)
			}
			service(name)
			services[name][method] = true
		}
	}
	for _, b := range bundles {
		service(b.OwnerContract)
	}
	var declaration strings.Builder
	var words []string
	for action := range actions {
		words = append(words, strconv.Quote(action))
	}
	slices.Sort(words)
	fmt.Fprintf(&declaration, "const list<string> resource_actions = [%s]\n", strings.Join(words, ","))
	var names []string
	for name := range services {
		names = append(names, name)
	}
	slices.Sort(names)
	for i, name := range names {
		fmt.Fprintf(&declaration, "service Fixture%d {\n", i)
		var methods []string
		for method := range services[name] {
			methods = append(methods, method)
		}
		slices.Sort(methods)
		for _, method := range methods {
			fmt.Fprintf(&declaration, "string %s()\n", method)
		}
		fmt.Fprintf(&declaration, "}(wire_name=%s)\n", strconv.Quote(name))
	}
	path := filepath.Join(root, "openabstractions-flat", "abstraction-facade", "fixture.thrift")
	if err := os.WriteFile(path, []byte(declaration.String()), 0644); err != nil {
		t.Fatal(err)
	}
	if len(recordActions) > 0 {
		slices.Sort(recordActions)
		var record strings.Builder
		record.WriteString("namespace * abstraction.facade.appmodel\nconst list<string> versions = [\"appmodel@1\"]\nconst list<string> command_actions = [\n")
		// The closed IDL lists actions once even when the catalogue has multiple profiles.
		for _, action := range slices.Compact(recordActions) {
			fmt.Fprintf(&record, " %q,\n", action)
		}
		record.WriteString("] (catalogue = \"closed\", closed_by = \"FAC-M19\")\n")
		if err := os.WriteFile(filepath.Join(root, "openabstractions-flat", "abstraction-facade", "appmodel.thrift"), []byte(record.String()), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestProjectionPreservesFullKeysCodecsAndFiniteBundle(t *testing.T) {
	files, err := generate(fixtureRepository(t))
	if err != nil {
		t.Fatal(err)
	}
	var c catalogue
	if err := json.Unmarshal(files[filepath.Join("openabstractions-flat", "abstraction-credentials", "RIGHTS.json")], &c); err != nil {
		t.Fatal(err)
	}
	if c.Format != format || !strings.Contains(c.Availability, "Connected-runtime") || !strings.Contains(c.Generated, "Do not edit") || !c.Receivers.Credentials || !c.Receivers.ApplicationLogs {
		t.Fatal("projection omitted its format/source/availability qualification")
	}
	apply := map[string]bool{}
	for _, raw := range c.Definitions {
		d, err := wire.DecodeSelectorPermissionDefinition(raw)
		if err != nil {
			t.Fatal(err)
		}
		if d.Definition.Action == "abstraction.credentials/apply" {
			apply[d.Definition.ResourceProfile] = true
		}
	}
	if len(apply) != 2 || !apply["abstraction.credentials/named-use@1"] || !apply["abstraction.credentials/named-use@2"] {
		t.Fatal("projection reduced action/profile pairs to an action name")
	}
	if len(c.Bundles) != 1 {
		t.Fatal("missing finite credential bundle")
	}
	bundle, err := wire.DecodePermissionBundleDefinition(c.Bundles[0])
	if err != nil || len(bundle.Members) != 6 || bundle.BundleRef != "abstraction.credentials/full-control@1" || bundle.DefinitionDigest == "" {
		t.Fatalf("finite bundle changed: %+v, %v", bundle, err)
	}
	// The download layer owns its operator's actions (DL-O1).
	var downloads catalogue
	if err := json.Unmarshal(files[filepath.Join("openabstractions-flat", "abstraction-download", "RIGHTS.json")], &downloads); err != nil {
		t.Fatal(err)
	}
	var projected []string
	for _, raw := range downloads.Definitions {
		d, err := wire.DecodeSelectorPermissionDefinition(raw)
		if err != nil {
			t.Fatal(err)
		}
		projected = append(projected, d.Definition.Action)
	}
	slices.Sort(projected)
	owned := slices.Sorted(slices.Values(dwire.ResourceActions))
	if !slices.Equal(projected, owned) || len(downloads.Bundles) != 0 {
		t.Fatalf("download projection: %v, %d bundles; want its operator's actions %v", projected, len(downloads.Bundles), owned)
	}
	for _, owner := range []string{"cas", "identity", "watch", "rights"} {
		var empty catalogue
		base := filepath.Join("openabstractions-flat", "abstraction-"+owner)
		if err := json.Unmarshal(files[filepath.Join(base, "RIGHTS.json")], &empty); err != nil {
			t.Fatal(err)
		}
		if len(empty.Definitions) != 0 || len(empty.Bundles) != 0 || empty.Coverage == "" || !bytes.Contains(files[filepath.Join(base, "README.md")], []byte("[RIGHTS.json]")) {
			t.Fatalf("%s projection hides its coverage or invents actions", owner)
		}
	}
}

func TestTypedReadFirstUseRendersItsOfferedSelectors(t *testing.T) {
	definitions, _, err := compiled()
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range definitions {
		if d.Definition.Action == "abstraction.credentials/secret.read" {
			if d.Definition.FirstUse != wire.PermissionFirstUseNone || firstUseTargets(d) != "One, All" {
				t.Fatal("typed first-use support was reduced to the legacy projection")
			}
			text := render("credentials", []wire.SelectorPermissionDefinition{d}, nil)
			if !strings.Contains(text, "| One, All |") || strings.Contains(text, "| `none` |") {
				t.Fatal("README says none despite the offered One/All selectors")
			}
			return
		}
	}
	t.Fatal("typed Read definition missing")
}

func TestCurrentSourceCoverageExposesRemovedDefinitionsAndUnknownMethods(t *testing.T) {
	definitions, bundles, err := compiled()
	if err != nil {
		t.Fatal(err)
	}
	root := repository(t)
	if err := validateSources(root, definitions, bundles); err != nil {
		t.Fatal(err)
	}
	missing := slices.DeleteFunc(slices.Clone(definitions), func(d wire.SelectorPermissionDefinition) bool {
		return d.Definition.Action == "abstraction.facade/application.activate"
	})
	if err := validateSources(root, missing, bundles); err == nil || !strings.Contains(err.Error(), "lacks a compiled definition") {
		t.Fatalf("source declaration removal stayed green: %v", err)
	}
	bad := slices.Clone(definitions)
	bad[0].Definition.Operations = []string{bad[0].Definition.OwnerContract + "#NoSuchMethod"}
	if err := validateSources(root, bad, bundles); err == nil || !strings.Contains(err.Error(), "undeclared operation") {
		t.Fatalf("invalid owning operation stayed green: %v", err)
	}
	badBundle := slices.Clone(bundles)
	badBundle[0].Members = []wire.PermissionKey{{Action: "abstraction.credentials/apply", ResourceProfile: "abstraction.credentials/unknown@1"}}
	if err := validateSources(root, definitions, badBundle); err == nil || !strings.Contains(err.Error(), "absent action/profile") {
		t.Fatalf("invalid finite bundle key stayed green: %v", err)
	}
}

func TestFreshnessDetectsProfileAndREADMEChanges(t *testing.T) {
	files, err := generate(fixtureRepository(t))
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	for _, name := range []string{"RIGHTS.json", "README.md"} {
		path := filepath.Join("openabstractions-flat", "abstraction-credentials", name)
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, path)), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, path), files[path], 0644); err != nil {
			t.Fatal(err)
		}
		if err := fresh(root, path, files[path]); err != nil {
			t.Fatal(err)
		}
		changed := bytes.Replace(files[path], []byte("named-use@2"), []byte("named-use@9"), 1)
		if bytes.Equal(changed, files[path]) {
			t.Fatal("mutation did not reach the generated profile")
		}
		if err := os.WriteFile(filepath.Join(root, path), changed, 0644); err != nil {
			t.Fatal(err)
		}
		if err := fresh(root, path, files[path]); err == nil {
			t.Fatalf("%s profile/documentation drift stayed green", name)
		}
	}
}

func TestCoverageScanRefusesUnsupportedLayouts(t *testing.T) {
	for _, text := range []string{
		"const list<string> resource_actions = [\n\"abstraction.test/read\"]\n",
		"const   list<string>   resource_actions = [\n\"abstraction.test/read\"]\n",
		"service Example {\nstring Read(\n1:string x)\n}(wire_name=\"abstraction.test/reader@1\")\n",
		"service Example {\nstring Read()\n}\n",
	} {
		if err := declarations("test.thrift", []byte(text), map[string]bool{}, map[string]bool{}, map[string]bool{}, nil); err == nil {
			t.Fatal("unsupported declaration layout escaped the bounded source-reference scan")
		}
	}
	section := render("rights", nil, nil)
	text, err := replaceSection("# Rights\r\n", section)
	if err != nil {
		t.Fatal(err)
	}
	second, err := replaceSection(text, section)
	if err != nil || second != text {
		t.Fatal("generated README section is not idempotent")
	}
	if _, err := replaceSection(text+end, section); err == nil {
		t.Fatal("duplicate README marker accepted")
	}
}

func TestCoverageScanReadsClosedCommandActionsAndPreservesExistingLists(t *testing.T) {
	text := `const list<string> resource_actions = ["example/resource"]
const list<string> registry_actions = ["example/registry"]
const list<string> command_actions = [
 "abstraction.facade/command.read",
 "abstraction.facade/command.propose"
] (catalogue = "closed", closed_by = "FAC-M19")
service Applications {
 string Call()
}(wire_name="abstraction.facade/applications@3")
`
	for _, raw := range []string{text, strings.ReplaceAll(text, "\n", "\r\n")} {
		actions, services, methods := map[string]bool{}, map[string]bool{}, map[string]bool{}
		if err := declarations("test.thrift", []byte(raw), actions, services, methods, nil); err != nil {
			t.Fatal(err)
		}
		if len(actions) != 4 || !actions["example/resource"] || !actions["example/registry"] || !actions["abstraction.facade/command.read"] || !actions["abstraction.facade/command.propose"] || !services["abstraction.facade/applications@3"] || !methods["abstraction.facade/applications@3#Call"] {
			t.Fatal(actions, services, methods)
		}
	}
}

func TestCoverageScanRejectsMalformedCommandActions(t *testing.T) {
	valid := `const list<string> command_actions = [
 "abstraction.facade/command.read"
] (catalogue = "closed", closed_by = "FAC-M19")
`
	for name, text := range map[string]string{
		"unfinished":  strings.Split(valid, "]")[0],
		"not closed":  strings.Replace(valid, `catalogue = "closed"`, `catalogue = "open"`, 1),
		"wrong owner": strings.Replace(valid, "FAC-M19", "OTHER", 1),
		"duplicate":   strings.Replace(valid, ` "abstraction.facade/command.read"`, ` "abstraction.facade/command.read",`+"\n"+` "abstraction.facade/command.read"`, 1),
		"injected":    strings.Replace(valid, ` "abstraction.facade/command.read"`, ` "abstraction.facade/command.read" + untrusted`, 1),
		"escaped":     strings.Replace(valid, "command.read", `command.\u0072ead`, 1),
		"empty":       "const list<string> command_actions = [\n] (catalogue = \"closed\", closed_by = \"FAC-M19\")\n",
	} {
		t.Run(name, func(t *testing.T) {
			if err := declarations("test.thrift", []byte(text), map[string]bool{}, map[string]bool{}, map[string]bool{}, nil); err == nil {
				t.Fatal("malformed closed list admitted")
			}
		})
	}
	var large strings.Builder
	large.WriteString("const list<string> command_actions = [\n")
	for i := range 65 {
		fmt.Fprintf(&large, " \"example/action%d\",\n", i)
	}
	large.WriteString("] (catalogue = \"closed\", closed_by = \"FAC-M19\")\n")
	if err := declarations("test.thrift", []byte(large.String()), map[string]bool{}, map[string]bool{}, map[string]bool{}, nil); err == nil {
		t.Fatal("unbounded command action list admitted")
	}
}

func TestRecordOwnerRequiresActualAppmodelFamilyVersionAndAction(t *testing.T) {
	const path = "openabstractions-flat/abstraction-facade/appmodel.thrift"
	const text = `namespace * abstraction.facade.appmodel
const list<string> versions = ["appmodel@1"]
const list<string> command_actions = [
 "abstraction.facade/command.read"
] (catalogue = "closed", closed_by = "FAC-M19")
`
	read := wire.SelectorPermissionDefinition{Definition: wire.PermissionDefinition{Action: "abstraction.facade/command.read", OwnerContract: "abstraction.facade/appmodel@1", ResourceProfile: "exact@1", Operations: []string{"abstraction.facade/applications@3#Call"}, EnforcedBy: []string{"abstraction.facade/applications@3"}}}
	for _, tc := range []struct {
		name, path, text string
		valid            bool
	}{
		{"actual", path, text, true},
		{"unrelated namespace", path, strings.Replace(text, "namespace * abstraction.facade.appmodel", "namespace * unrelated.records", 1), false},
		{"unrelated version", path, strings.Replace(text, "appmodel@1", "appmodel@2", 1), false},
		{"unrelated record file", "openabstractions-flat/abstraction-facade/applications.thrift", text, false},
		{"duplicate namespace", path, text + "namespace * unrelated.records\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			actions, services, methods := map[string]bool{}, map[string]bool{"abstraction.facade/applications@3": true}, map[string]bool{"abstraction.facade/applications@3#Call": true}
			records := map[string]map[string]bool{}
			if err := declarations(tc.path, []byte(tc.text), actions, services, methods, records); err != nil {
				t.Fatal(err)
			}
			if services["abstraction.facade/appmodel@1"] {
				t.Fatal("record family became a service")
			}
			err := validateReferences([]wire.SelectorPermissionDefinition{read}, nil, actions, services, methods, records)
			if (err == nil) != tc.valid {
				t.Fatal(records, err)
			}
			if !tc.valid {
				return
			}
			for _, mutate := range []func(*wire.SelectorPermissionDefinition){
				func(d *wire.SelectorPermissionDefinition) { d.Definition.OwnerContract = "unrelated/records@1" },
				func(d *wire.SelectorPermissionDefinition) {
					d.Definition.Action = "abstraction.facade/command.send"
				},
				func(d *wire.SelectorPermissionDefinition) {
					d.Definition.EnforcedBy = []string{"abstraction.facade/appmodel@1"}
				},
				func(d *wire.SelectorPermissionDefinition) {
					d.Definition.Operations = []string{"abstraction.facade/appmodel@1#Call"}
				},
			} {
				changed := read
				mutate(&changed)
				candidateActions := map[string]bool{changed.Definition.Action: true}
				if err := validateReferences([]wire.SelectorPermissionDefinition{changed}, nil, candidateActions, services, methods, records); err == nil || !strings.Contains(err.Error(), "undeclared") {
					t.Fatal("record owner bypassed exact owner/action/service boundary", changed)
				}
			}
		})
	}
}

func TestReferenceFailuresAreBatchedDeterministicallyBeforeWrite(t *testing.T) {
	root := fixtureRepository(t)
	path := filepath.Join(root, "openabstractions-flat", "abstraction-facade", "fixture.thrift")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	raw = bytes.ReplaceAll(raw, []byte("string Call()"), []byte("string MissingCall()"))
	raw = bytes.ReplaceAll(raw, []byte("string Activate()"), []byte("string MissingActivate()"))
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	var previous string
	for range 2 {
		var out, diagnostics bytes.Buffer
		if code := run([]string{"--root", root, "--write"}, &out, &diagnostics); code != 1 || out.Len() != 0 || !strings.Contains(diagnostics.String(), "applications@3#Call") || !strings.Contains(diagnostics.String(), "applications@3#Activate") {
			t.Fatal(code, out.String(), diagnostics.String())
		}
		if previous != "" && previous != diagnostics.String() {
			t.Fatal("reference diagnostics changed order")
		}
		previous = diagnostics.String()
		files, err := filepath.Glob(filepath.Join(root, "openabstractions-flat", "*", "RIGHTS.json"))
		if err != nil || len(files) != 0 {
			t.Fatal("invalid references wrote output", files, err)
		}
	}
}

func TestHelpAndNoArgumentsDoNotWrite(t *testing.T) {
	for _, args := range [][]string{nil, {"--help"}} {
		var out, errors bytes.Buffer
		if code := run(args, &out, &errors); code != 0 || out.Len() == 0 || errors.Len() != 0 {
			t.Fatalf("help outcome %d, %s, %s", code, &out, &errors)
		}
	}
}

func TestExplicitCheckRequiresItsSourceRoot(t *testing.T) {
	var out, errors bytes.Buffer
	if code := run([]string{"--root", t.TempDir(), "--check"}, &out, &errors); code != 1 || !strings.Contains(errors.String(), "no owning Thrift definitions") {
		t.Fatalf("malformed explicit source root was skipped: %d, %s", code, &errors)
	}
}
