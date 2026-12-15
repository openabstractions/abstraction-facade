package grants

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"testing"

	asks "github.com/openabstractions/abstraction-asks/go"
	askclient "github.com/openabstractions/abstraction-asks/go/client"
	rights "github.com/openabstractions/abstraction-rights/go/client"
)

type receiptRetryPolicy struct {
	*policy
	replies           []rights.PolicyEdit
	lists, calls      int
	unavailableSecond bool
	emptyRevision     bool
}

func (p *receiptRetryPolicy) ListPolicyContext(context.Context, string, int64) (rights.PolicyPage, error) {
	p.lists++
	if p.emptyRevision {
		return rights.PolicyPage{Outcome: rights.PolicyPageOutcomePage}, nil
	}
	if p.unavailableSecond && p.lists == 2 {
		return rights.PolicyPage{Outcome: rights.PolicyPageOutcomeUnavailable}, nil
	}
	return rights.PolicyPage{Outcome: rights.PolicyPageOutcomePage, Revision: fmt.Sprintf("r%d", p.lists)}, nil
}
func (p *receiptRetryPolicy) ReadRuleContext(context.Context, rights.Subject, string, string) (rights.RuleRead, error) {
	return rights.RuleRead{Outcome: rights.RuleReadOutcomeUnknown, Revision: fmt.Sprintf("r%d", max(p.lists, 1))}, nil
}
func (p *receiptRetryPolicy) ApplyFirstUseAllowContext(context.Context, string, string) (rights.PolicyEdit, error) {
	reply := p.replies[p.calls]
	p.calls++
	return reply, nil
}

func TestRetryFirstUseReceiptCompletionAndBoundedStaleRevision(t *testing.T) {
	for _, name := range []string{"completed", "stale-completed", "stale-bound", "empty-revision", "empty-page", "unavailable", "stale-unavailable", "applied"} {
		t.Run(name, func(t *testing.T) {
			p := &receiptRetryPolicy{policy: &policy{}, replies: []rights.PolicyEdit{{Outcome: rights.PolicyEditOutcomeConflict, Revision: "r1"}}}
			wantCompleted := true
			wantCalls := 1
			switch name {
			case "empty-page":
				p.emptyRevision = true
				wantCalls = 0
				wantCompleted = false
			case "stale-completed":
				p.replies = []rights.PolicyEdit{{Outcome: rights.PolicyEditOutcomeConflict, Revision: "r2"}, {Outcome: rights.PolicyEditOutcomeConflict, Revision: "r2"}}
				wantCalls = 2
			case "stale-bound", "empty-revision":
				rev := "other"
				if name == "empty-revision" {
					rev = ""
				}
				p.replies = slices.Repeat([]rights.PolicyEdit{{Outcome: rights.PolicyEditOutcomeConflict, Revision: rev}}, ruleRevisionAttempts)
				wantCalls = ruleRevisionAttempts
				wantCompleted = false
			case "unavailable":
				p.replies = []rights.PolicyEdit{{Outcome: rights.PolicyEditOutcomeUnavailable}}
				wantCompleted = false
			case "stale-unavailable":
				p.replies = []rights.PolicyEdit{{Outcome: rights.PolicyEditOutcomeConflict, Revision: "r2"}}
				p.unavailableSecond = true
				wantCompleted = false
			case "applied":
				p.replies = []rights.PolicyEdit{{Outcome: rights.PolicyEditOutcomeApplied, Revision: "committed"}}
				wantCompleted = false
			}
			program := filepath.Join(t.TempDir(), "app.exe")
			q := &answering{record: askclient.RecordMetadata{Key: asks.FirstUseKey, About: program, Text: program + " wants to abstraction.model/lookup on hf", Option: "allow"}}
			result, err := RetryFirstUseRule(t.Context(), q, p, "account", "question")
			if err != nil || (result.RuleOutcome == RuleCompleted) != wantCompleted || p.calls != wantCalls {
				t.Fatal(result, err, p.calls)
			}
			if name == "stale-unavailable" && (result.Edit != nil || result.RuleOutcome != "unavailable") {
				t.Fatal("old conflict survived failed fresh listing", result)
			}
		})
	}
}
