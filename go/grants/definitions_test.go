package grants

import (
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"testing"

	asks "github.com/openabstractions/abstraction-asks/go"
	askswire "github.com/openabstractions/abstraction-asks/go/abstraction/asks/api"
	credentials "github.com/openabstractions/abstraction-credentials/go"
	cwire "github.com/openabstractions/abstraction-credentials/go/abstraction/credentials/api"
	dwire "github.com/openabstractions/abstraction-download/go/abstraction/download/operators"
	host "github.com/openabstractions/abstraction-facade/go/runtime"
	iwire "github.com/openabstractions/abstraction-inference/go/abstraction/inference/api"
	jwire "github.com/openabstractions/abstraction-job/go/abstraction/job/acceptance"
	rights "github.com/openabstractions/abstraction-rights/go"
	wire "github.com/openabstractions/abstraction-rights/go/abstraction/rights/api"
)

func TestHoldsDefinitionDoesNotAdmitPermissionEffects(t *testing.T) {
	const action = "abstraction.storage/holds.manage"
	catalogue, err := SelectorPermissionDefinitions(SelectorServices{})
	if err != nil {
		t.Fatal(err)
	}
	if !catalogue.ValidResource(action, "self") || catalogue.ValidResource(action, "another") ||
		catalogue.ValidResource(action, "*") || catalogue.FirstUse(action, "self") != wire.PermissionFirstUseNone {
		t.Fatal("Holds metadata must describe only self with no first use")
	}
	account, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	subject := wire.Subject{Account: account.Uid, Program: program}
	policy, err := rights.LoadDecisionPolicyWithDefinitions(filepath.Join(t.TempDir(), "rights.json"), []string{action}, catalogue)
	if err != nil {
		t.Fatal(err)
	}
	const id = "00000000000000000000000000000001"
	called := false
	authorize := func() error { called = true; return nil }
	edit := rights.RuleEdit{By: subject, Why: "test permission admission"}
	for _, profile := range []string{rights.LegacyExactResourceProfile, holdsSelfResourceProfile} {
		for _, target := range []string{`"self"`, `"another"`} {
			key := wire.PermissionKey{Action: action, ResourceProfile: profile}
			effect := wire.PermissionEffect{Subject: subject, Selections: []wire.PermissionSelection{{
				Permission: key, Selector: wire.ResourceSelector{Kind: wire.ResourceSelectorKindOne, Target: []byte(target)},
			}}}
			legacy, err := policy.ApplyLegacyPermissionEffect(t.Context(), "", effect, edit, id, []string{id}, authorize)
			if err != nil || legacy.Outcome != wire.PolicyEditOutcomeInvalid {
				t.Fatalf("legacy effect on %s %s: %+v, %v", profile, target, legacy, err)
			}
			typed, err := policy.ApplyPermissionEffect(t.Context(), "", effect, edit, id, []string{id}, authorize)
			if err != nil || typed.Outcome != wire.PolicyEditOutcomeInvalid {
				t.Fatalf("typed effect on %s %s: %+v, %v", profile, target, typed, err)
			}
			rule := wire.SelectorRule{Subject: subject, Selection: effect.Selections[0], Permit: true}
			selector, err := policy.SetSelectorRuleContext(t.Context(), "", rule, edit, authorize)
			want := wire.PolicyEditOutcomeInvalid
			if profile == holdsSelfResourceProfile {
				want = wire.PolicyEditOutcomeUnavailable
			}
			if err != nil || selector.Outcome != want {
				t.Fatalf("selector edit on %s %s: %+v, %v", profile, target, selector, err)
			}
		}
	}
	if called || policy.Decide(subject, action, "self").Outcome != wire.DecisionOutcomeNotGranted {
		t.Fatal("effect attempts changed the existing rule decision")
	}
	if err := policy.Set(subject, action, "self", false); err != nil {
		t.Fatal(err)
	}
	if policy.Decide(subject, action, "self").Outcome != wire.DecisionOutcomeDenied {
		t.Fatal("existing exact explicit block was not enforced")
	}
}

func TestDefinitionsCoverGeneratedActionOwnersAndKeepUnservedOperationsExplicit(t *testing.T) {
	for _, owner := range [][]string{askswire.ResourceActions, cwire.ResourceActions, iwire.ResourceActions, jwire.ResourceActions, wire.ResourceActions, dwire.ResourceActions} {
		for _, action := range owner {
			if _, ok := PermissionDefinition(action); !ok {
				t.Fatalf("generated owner action %s lacks a definition", action)
			}
		}
	}
	remove, ok := PermissionDefinition("abstraction.storage/content.remove")
	if !ok || !remove.Served || len(remove.EnforcedBy) != 1 || remove.EnforcedBy[0] != "abstraction.storage/content-remover@1" || remove.FirstUse != wire.PermissionFirstUseExact || FirstUseMode(ContentRemoveAction, "store:runtime-content") != wire.PermissionFirstUseNone || FirstUseMode(ContentRemoveAction, ContentRemoveAccount) != wire.PermissionFirstUseExact {
		t.Fatal("ContentRemover must disclose its exact receiving service and ask once, on the account")
	}
	lookup, _ := PermissionDefinition(ModelLookupAction)
	if !strings.Contains(lookup.Disclosure, "manifest@1 profile is defined and unserved") {
		t.Fatal("lookup hides its unserved manifest subset")
	}
	for _, operation := range lookup.Operations {
		if strings.Contains(operation, "manifest@1") {
			t.Fatal("lookup claims an unserved operation")
		}
	}
	// Every defined action reads in person words wherever a person sees it:
	// a question, the Panel's permission rows and a joined set.
	samples := []string{"", "model:example", "credential:example", "output:image", ContentRemoveAccount}
	for _, d := range PermissionDefinitions() {
		described := false
		for _, resource := range samples {
			if words, ok := PersonWords(d.Action, resource); ok && words != "" {
				described = true
				break
			}
		}
		if !described {
			t.Errorf("%s has no person words in set_words.go", d.Action)
		}
		if _, ok := setMembership[d.Action]; !ok {
			t.Errorf("%s has no row in set_membership.go", d.Action)
		}
	}
	read, ok := PermissionDefinition(host.ConfigKeyReadAction)
	if !ok || read.OwnerContract != "abstraction.config/reader@2" || read.FirstUse != wire.PermissionFirstUseNone || len(read.EnforcedBy) != 2 {
		t.Fatal("native provider reads lost their independent quiet boundary", read, ok)
	}
	selection, _ := PermissionDefinition("abstraction.inference/selection.manage_for")
	if selection.OwnerContract != "abstraction.inference/selection-operator@2" || len(selection.EnforcedBy) != 1 {
		t.Fatal("cross-program selection claims an earlier receiver")
	}
	for _, operation := range selection.Operations {
		if strings.Contains(operation, "operator@1") {
			t.Fatal("cross-program selection lists own-only operation")
		}
	}
	if !strings.Contains(selection.Disclosure, "account defaults") || !strings.Contains(selection.Lifecycle, "account defaults") {
		t.Fatal("account-default authority lacks compiled disclosure")
	}
	for _, method := range []string{"ReadAccountDefault", "PutAccountDefault", "DeleteAccountDefault"} {
		found := false
		for _, operation := range selection.Operations {
			found = found || operation == "abstraction.inference/selection-operator@2#"+method
		}
		if !found {
			t.Fatalf("account-default authority omits %s", method)
		}
	}
	table, _ := PermissionDefinition("abstraction.resource/table.read")
	for _, operation := range table.Operations {
		if strings.HasSuffix(operation, "#Resources") {
			t.Fatal("public capacity method claims table read permission")
		}
	}
	if FirstUseMode(JobSubmitAction, "abstraction.job/acceptance@1") != wire.PermissionFirstUseNone || FirstUseMode(JobSubmitAction, "job:download") != wire.PermissionFirstUseExact {
		t.Fatal("job-kind first-use eligibility widened")
	}
	verb, object, ok := FirstUseWords(JobSubmitAction, "abstraction.job/acceptance@1")
	if !ok || verb != "submit background work" || object != "" {
		t.Fatal("existing broad job record lost its display caption")
	}
}

func TestRemoteServeDefinitionCoversOfferedAccessOnly(t *testing.T) {
	d, ok := PermissionDefinition("abstraction.facade/remote.serve")
	if !ok || !d.Served || d.FirstUse != wire.PermissionFirstUseNone || d.OwnerContract != "abstraction.facade/endpoint@1" {
		t.Fatal("remote receiving access definition missing")
	}
	if !strings.Contains(d.Disclosure, "Each service retains its own resource permissions") || !strings.Contains(d.Disclosure, "no listener configuration or startup") {
		t.Fatal("remote access disclosure lost its scope")
	}
	for _, operation := range d.Operations {
		if strings.Contains(operation, "config") || strings.Contains(operation, "job") || strings.Contains(operation, "download") || strings.Contains(operation, "messages") {
			t.Fatalf("unserved authority listed: %s", operation)
		}
	}
}

func TestCredentialDefinitionAdmitsOnlyExactNamedUseAndExplainsSlotLifetime(t *testing.T) {
	d, ok := PermissionDefinition(credentials.ActionApply)
	if !ok || d.ResourceProfile != credentials.NamedUseResourceProfile || d.ResourceType != "abstraction.credentials.api.CredentialResource" || !d.Served {
		t.Fatal("credential owner binding missing")
	}
	for _, resource := range []string{"credential:demo-secret", "credential:UPPER_1.2"} {
		if FirstUseMode(credentials.ActionApply, resource) != wire.PermissionFirstUseExact {
			t.Fatal("valid named Use refused")
		}
		verb, object, ok := FirstUseWords(credentials.ActionApply, resource)
		if !ok || !strings.Contains(verb, "credential") || object == "" {
			t.Fatal("named Use explanation missing")
		}
		text := FirstUseDefinitionDetails(credentials.ActionApply, resource)
		for _, word := range []string{"designated", "recreated registration", "no holder management", "freezes no current restrictions"} {
			if !strings.Contains(text, word) {
				t.Fatalf("Use disclosure omits %q", word)
			}
		}
	}
	for _, resource := range []string{"account", "credential:*", "credential:", "credential:a/b"} {
		if FirstUseMode(credentials.ActionApply, resource) != wire.PermissionFirstUseNone {
			t.Fatal("invalid named Use admitted")
		}
	}
	for _, action := range []string{credentials.ActionManage, credentials.ActionRead, "abstraction.credentials/read", "app/unknown"} {
		if FirstUseMode(action, "credential:demo-secret") != wire.PermissionFirstUseNone {
			t.Fatal("unsupported action admitted")
		}
	}
	if FirstUseMode(ContentWriteAction, "output:image") != wire.PermissionFirstUseConsumingPaired || FirstUseMode(ContentWriteAction, "arbitrary") != wire.PermissionFirstUseNone {
		t.Fatal("paired effect widened")
	}
}

// The receiving app asks for full tools on one sender chat at first use, in
// the sensitive class; the rule on every chat of a sender is set on the
// Panel only.
func TestMessageFullToolsAskedForOneSenderChat(t *testing.T) {
	d, ok := PermissionDefinition(ApplicationMessageFullToolsAction)
	if !ok || !d.Served || d.FirstUse != wire.PermissionFirstUseExact || d.OwnerContract != "abstraction.facade/messages@1" {
		t.Fatalf("full-tools definition = %+v, %v", d, ok)
	}
	chat := MessageFullToolsChatResource("claude", "chat-1")
	if chat != "app:claude/chat/chat-1" {
		t.Fatal(chat)
	}
	if FirstUseMode(ApplicationMessageFullToolsAction, chat) != wire.PermissionFirstUseExact {
		t.Fatal("one sender chat is not asked at first use")
	}
	if FirstUseMode(ApplicationMessageFullToolsAction, "app:claude") != wire.PermissionFirstUseNone {
		t.Fatal("every chat of a sender became askable")
	}
	if FirstUseTier(ApplicationMessageFullToolsAction, chat, TierFacts{}) != asks.TierSensitive {
		t.Fatal("an answerer could allow full tool use for a peer")
	}
	if verb, object, ok := FirstUseWords(ApplicationMessageFullToolsAction, chat); !ok || verb != "work on tasks" || object != "from “claude”" {
		t.Fatal(verb, object, ok)
	}
}

// The catalog the runtime composes holds application.receive as exclusive.
func TestRuntimeCatalogHoldsReceiveExclusive(t *testing.T) {
	catalog, err := SelectorPermissionDefinitions(SelectorServices{})
	if err != nil {
		t.Fatal(err)
	}
	if !catalog.Exclusive(ApplicationReceiveAction) {
		t.Fatal("the runtime catalog does not hold application.receive as exclusive")
	}
	if catalog.Exclusive(ApplicationMessageAction) {
		t.Fatal("the runtime catalog holds application.message as exclusive")
	}
}
