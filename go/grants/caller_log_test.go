package grants

import (
	"context"
	logwire "github.com/openabstractions/abstraction-logging/go/abstraction/logging"
	logstore "github.com/openabstractions/abstraction-logging/go/service/store"
	rights "github.com/openabstractions/abstraction-rights/go"
	wire "github.com/openabstractions/abstraction-rights/go/abstraction/rights/api"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// caller-log@1 (LOG-P9) is narrower than any application-log@1 grant: a permit
// for it leaves one-app and all-apps application history refused, its target
// cannot name a program, and a legacy whole-history block covers it.
func TestCallerLogGrantLeavesApplicationLogsRefused(t *testing.T) {
	catalog, err := SelectorPermissionDefinitions(SelectorServices{ApplicationLogs: true})
	if err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	s := wire.Subject{Account: "test-account", Program: exe}
	p, err := rights.LoadDecisionPolicyWithDefinitions(filepath.Join(t.TempDir(), "rights.json"), []string{logstore.ApplicationLogReadAction}, catalog)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	revision := func() string {
		v, err := p.OperatorSnapshot()
		if err != nil {
			t.Fatal(err)
		}
		return v.Revision
	}
	callerKey := wire.PermissionKey{Action: logstore.ApplicationLogReadAction, ResourceProfile: logstore.CallerLogResourceProfile}
	appKey := wire.PermissionKey{Action: logstore.ApplicationLogReadAction, ResourceProfile: logstore.ApplicationLogResourceProfile}
	named, err := logstore.PrepareApplicationLogTarget(logwire.EncodeApplicationLogResource(&logwire.ApplicationLogResource{Program: exe}))
	if err != nil {
		t.Fatal(err)
	}
	// The profile's one target is the subject itself; naming a program is refused.
	if v, err := p.SetSelectorRuleContext(ctx, revision(), wire.SelectorRule{Subject: s, Selection: wire.PermissionSelection{Permission: callerKey, Selector: wire.ResourceSelector{Kind: wire.ResourceSelectorKindOne, Target: named}}, Permit: true}, rights.RuleEdit{By: s}, func() error { return nil }); err == nil && v.Outcome == wire.PolicyEditOutcomeApplied {
		t.Fatal("caller-log accepted a named program")
	}
	if v, err := p.SetSelectorRuleContext(ctx, revision(), wire.SelectorRule{Subject: s, Selection: wire.PermissionSelection{Permission: callerKey, Selector: wire.ResourceSelector{Kind: wire.ResourceSelectorKindAll}}, Permit: true}, rights.RuleEdit{By: s}, func() error { return nil }); err == nil && v.Outcome == wire.PolicyEditOutcomeApplied {
		t.Fatal("caller-log accepted an all selector")
	}
	v, err := p.SetSelectorRuleContext(ctx, revision(), wire.SelectorRule{Subject: s, Selection: wire.PermissionSelection{Permission: callerKey, Selector: wire.ResourceSelector{Kind: wire.ResourceSelectorKindOne, Target: logstore.CallerLogTarget()}}, Permit: true}, rights.RuleEdit{By: s}, func() error { return nil })
	if err != nil || v.Outcome != wire.PolicyEditOutcomeApplied {
		t.Fatal(v, err)
	}
	about := p.CheckBatchContext(ctx, s, wire.CheckBatchRequest{Resources: []wire.ConcreteResource{{Permission: callerKey, Target: logstore.CallerLogTarget()}}})
	if about.Outcome != wire.BatchCheckOutcomeChecked || about.Outcomes[0] != wire.DecisionOutcomePermitted {
		t.Fatalf("caller-log permit: %+v", about)
	}
	one := p.CheckBatchContext(ctx, s, wire.CheckBatchRequest{Resources: []wire.ConcreteResource{{Permission: appKey, Target: named}}})
	if one.Outcome != wire.BatchCheckOutcomeChecked || one.Outcomes[0] == wire.DecisionOutcomePermitted {
		t.Fatalf("caller-log permit granted its own program's application log: %+v", one)
	}
	all := p.CheckBatchContext(ctx, s, wire.CheckBatchRequest{Resources: []wire.ConcreteResource{}, CollectionAdmission: &appKey})
	if all.Outcome != wire.BatchCheckOutcomeChecked || all.CollectionOutcome == nil || *all.CollectionOutcome == wire.DecisionOutcomePermitted {
		t.Fatalf("caller-log permit granted all application logs: %+v", all)
	}
	// A block on the legacy whole history also blocks reads about the caller.
	if err := p.Set(s, logstore.ApplicationLogReadAction, "abstraction.logging/history", false); err != nil {
		t.Fatal(err)
	}
	blocked := p.CheckBatchContext(ctx, s, wire.CheckBatchRequest{Resources: []wire.ConcreteResource{{Permission: callerKey, Target: logstore.CallerLogTarget()}}})
	if blocked.Outcome != wire.BatchCheckOutcomeChecked || blocked.Outcomes[0] == wire.DecisionOutcomePermitted {
		t.Fatalf("legacy history block did not cover caller-log: %+v", blocked)
	}
}

// caller-log@1 discloses both reader@2 reads about the caller: the page and
// its observing wait.
func TestCallerLogListsReadAndObserveAboutCaller(t *testing.T) {
	catalog, err := SelectorPermissionDefinitions(SelectorServices{ApplicationLogs: true})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, d := range catalog.SelectorDefinitions() {
		if d.Definition.ResourceProfile != logstore.CallerLogResourceProfile {
			continue
		}
		found = true
		if !slices.Equal(d.Definition.Operations, []string{"abstraction.logging/reader@2#ReadAboutCaller", "abstraction.logging/reader@2#ObserveAboutCaller"}) {
			t.Fatal(d.Definition.Operations)
		}
	}
	if !found {
		t.Fatal("caller-log@1 is not in the catalogue")
	}
}
