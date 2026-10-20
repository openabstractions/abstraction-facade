package grants

import (
	"context"
	"fmt"
	"reflect"
	"runtime"
	"testing"
	"time"

	rights "github.com/openabstractions/abstraction-rights/go/client"
)

// productPolicy is an in-memory rights operator: one revision for the whole
// policy, exact rules with their setter and reason, and conditional edits.
// race, when set, lands one other edit between the next read and its write.
type productPolicy struct {
	revision int
	records  map[string]rights.RuleRecord
	expired  map[string]bool
	setter   rights.Subject
	race     func(p *productPolicy)
	writes   int
}

func productKey(subject rights.Subject, action, resource string) string {
	return subject.Account + "\x00" + subject.Program + "\x00" + action + "\x00" + resource
}

func (p *productPolicy) current() string { return fmt.Sprintf("rev-%d", p.revision) }

func (p *productPolicy) ReadRuleContext(_ context.Context, subject rights.Subject, action, resource string) (rights.RuleRead, error) {
	key := productKey(subject, action, resource)
	read := rights.RuleRead{Outcome: rights.RuleReadOutcomeUnknown, Revision: p.current()}
	if record, ok := p.records[key]; ok {
		read.Outcome, read.Record = rights.RuleReadOutcomeFound, &record
		if p.expired[key] {
			read.Outcome = rights.RuleReadOutcomeExpired
		}
	}
	if p.race != nil {
		race := p.race
		p.race = nil
		race(p)
	}
	return read, nil
}

func (p *productPolicy) SetRuleForContext(_ context.Context, expected string, rule rights.PolicyRule, _ time.Duration, why string) (rights.PolicyEdit, error) {
	if expected != p.current() {
		return rights.PolicyEdit{Outcome: rights.PolicyEditOutcomeConflict, Revision: p.current()}, nil
	}
	p.put(rule, why, p.setter)
	p.writes++
	return rights.PolicyEdit{Outcome: rights.PolicyEditOutcomeApplied, Revision: p.current()}, nil
}

func (p *productPolicy) RevokeRuleContext(_ context.Context, expected string, subject rights.Subject, action, resource string) (rights.PolicyEdit, error) {
	if expected != p.current() {
		return rights.PolicyEdit{Outcome: rights.PolicyEditOutcomeConflict, Revision: p.current()}, nil
	}
	delete(p.records, productKey(subject, action, resource))
	p.revision++
	return rights.PolicyEdit{Outcome: rights.PolicyEditOutcomeApplied, Revision: p.current()}, nil
}

// put stores rule as by set it with why, as the service's exact edit does.
func (p *productPolicy) put(rule rights.PolicyRule, why string, by rights.Subject) {
	key := productKey(rule.Subject, rule.Action, rule.Resource)
	p.records[key] = rights.RuleRecord{Rule: rule, SetBy: by, Why: why}
	delete(p.expired, key)
	p.revision++
}

var (
	productApp    = rights.Subject{Account: "S-1-5-21-1", Program: program(`C:\Apps\Coder\coder.exe`, "/opt/Coder/coder")}
	productPanel  = rights.Subject{Account: "S-1-5-21-1", Program: program(`C:\OA\tools\Abstraction Panel.exe`, "/opt/OA/tools/Abstraction Panel")}
	productPerson = rights.Subject{Account: "S-1-5-21-1", Program: program(`C:\OA\tools\prompt.exe`, "/opt/OA/tools/prompt")}
	productChat   = Rule{Action: "abstraction.inference/complete", Resource: "host:modelhost"}
)

// program is an absolute program path on this platform, which subject
// program comparison requires.
func program(windows, unix string) string {
	if runtime.GOOS == "windows" {
		return windows
	}
	return unix
}

func newProductPolicy() *productPolicy {
	return &productPolicy{records: map[string]rights.RuleRecord{}, expired: map[string]bool{}, setter: productPanel}
}

// A product grant writes only where no rule exists; a permit or a deny the
// person holds stays as they set it, reported held, and an expired rule is
// written over.
func TestWriteProductLeavesThePersonsRules(t *testing.T) {
	ctx := context.Background()
	p := newProductPolicy()
	result, err := WriteProduct(ctx, p, productApp, []Rule{productChat}, 0, "setup")
	if err != nil || !reflect.DeepEqual(result.Written, []Rule{productChat}) || len(result.Held) != 0 {
		t.Fatalf("absent rule: %+v, %v", result, err)
	}
	if record := p.records[productKey(productApp, productChat.Action, productChat.Resource)]; !ProductWrote(&record, productPanel, "setup") {
		t.Fatalf("written record = %+v", record)
	}

	for _, permit := range []bool{true, false} {
		p = newProductPolicy()
		p.put(rights.PolicyRule{Subject: productApp, Action: productChat.Action, Resource: productChat.Resource, Permit: permit}, "the person's", productPerson)
		result, err = WriteProduct(ctx, p, productApp, []Rule{productChat}, 0, "setup")
		record := p.records[productKey(productApp, productChat.Action, productChat.Resource)]
		if err != nil || len(result.Written) != 0 || !reflect.DeepEqual(result.Held, []Rule{productChat}) || p.writes != 0 ||
			record.Rule.Permit != permit || record.Why != "the person's" || record.SetBy != productPerson {
			t.Fatalf("person's permit=%v: %+v, %v record %+v", permit, result, err, record)
		}
	}

	p = newProductPolicy()
	p.put(rights.PolicyRule{Subject: productApp, Action: productChat.Action, Resource: productChat.Resource, Permit: true}, "for an hour", productPerson)
	p.expired[productKey(productApp, productChat.Action, productChat.Resource)] = true
	if result, err = WriteProduct(ctx, p, productApp, []Rule{productChat}, 0, "setup"); err != nil || len(result.Written) != 1 {
		t.Fatalf("expired rule: %+v, %v", result, err)
	}
}

// The read and the write are one compare-and-set on the policy revision: a
// person's edit that lands between them makes the write a conflict, and the
// writer reads again and finds the person's rule.
func TestWriteProductReadsAgainAfterARace(t *testing.T) {
	p := newProductPolicy()
	p.race = func(p *productPolicy) {
		p.put(rights.PolicyRule{Subject: productApp, Action: productChat.Action, Resource: productChat.Resource, Permit: false}, "Don't allow", productPerson)
	}
	result, err := WriteProduct(context.Background(), p, productApp, []Rule{productChat}, 0, "setup")
	record := p.records[productKey(productApp, productChat.Action, productChat.Resource)]
	if err != nil || len(result.Written) != 0 || len(result.Held) != 1 || p.writes != 0 || record.Rule.Permit || record.Why != "Don't allow" {
		t.Fatalf("race: %+v, %v record %+v", result, err, record)
	}
	// An unrelated edit between read and write retries and then writes.
	p = newProductPolicy()
	other := rights.Subject{Account: "S-1-5-21-1", Program: program(`C:\Apps\Other\other.exe`, "/opt/Other/other")}
	p.race = func(p *productPolicy) {
		p.put(rights.PolicyRule{Subject: other, Action: productChat.Action, Resource: productChat.Resource, Permit: true}, "elsewhere", productPerson)
	}
	if result, err = WriteProduct(context.Background(), p, productApp, []Rule{productChat}, 0, "setup"); err != nil || len(result.Written) != 1 {
		t.Fatalf("unrelated race: %+v, %v", result, err)
	}
}

// RemoveProduct removes only the product's own standing grant: a rule the
// person set or changed since stays.
func TestRemoveProductRemovesOnlyItsOwnGrant(t *testing.T) {
	ctx := context.Background()
	p := newProductPolicy()
	if _, err := WriteProduct(ctx, p, productApp, []Rule{productChat}, 0, "setup"); err != nil {
		t.Fatal(err)
	}
	if err := RemoveProduct(ctx, p, productPanel, productApp, []Rule{productChat}, "setup"); err != nil || len(p.records) != 0 {
		t.Fatalf("own grant: %v records %+v", err, p.records)
	}
	p.put(rights.PolicyRule{Subject: productApp, Action: productChat.Action, Resource: productChat.Resource, Permit: true}, "setup", productPerson)
	if err := RemoveProduct(ctx, p, productPanel, productApp, []Rule{productChat}, "setup"); err != nil || len(p.records) != 1 {
		t.Fatalf("another setter's rule with the same reason: %v records %+v", err, p.records)
	}
}
