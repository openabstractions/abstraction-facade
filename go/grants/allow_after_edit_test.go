package grants

import (
	"context"
	"strconv"
	"testing"

	rightswire "github.com/openabstractions/abstraction-rights/go/abstraction/rights/api"
)

// movingRules is a rights owner whose revision another writer moves between
// the person's read and the Allow's apply, as the rights service answers.
type movingRules struct {
	revision int
	// between runs after each list, before the apply: another writer's edit.
	between func(*movingRules)
	// saved is the Allow on record; never is a Never the person set; block
	// is a consent block, whose rules all permit.
	saved, never, block bool
	applies, writes     int
}

func (m *movingRules) ListSelectorRulesContext(context.Context, string, int64) (rightswire.SelectorRulePage, error) {
	page := rightswire.SelectorRulePage{Outcome: rightswire.PolicyPageOutcomePage, Revision: strconv.Itoa(m.revision)}
	if m.between != nil {
		m.between(m)
	}
	return page, nil
}

func (m *movingRules) ApplyPermissionAllowContext(_ context.Context, expected, _ string) (rightswire.SelectorEdit, error) {
	m.applies++
	now := strconv.Itoa(m.revision)
	switch {
	case m.saved:
		// Rights answers an applied answer id as applied and writes nothing.
		return rightswire.SelectorEdit{Outcome: rightswire.PolicyEditOutcomeApplied, Revision: now, Current: []rightswire.SelectorRuleRecord{{Rule: rightswire.SelectorRule{Permit: true}}}}, nil
	case expected != now:
		return rightswire.SelectorEdit{Outcome: rightswire.PolicyEditOutcomeConflict, Revision: now}, nil
	case m.never:
		return rightswire.SelectorEdit{Outcome: rightswire.PolicyEditOutcomeConflict, Revision: now, Current: []rightswire.SelectorRuleRecord{{Rule: rightswire.SelectorRule{Permit: false}}}}, nil
	case m.block:
		return rightswire.SelectorEdit{Outcome: rightswire.PolicyEditOutcomeConflict, Revision: now, Current: []rightswire.SelectorRuleRecord{{Rule: rightswire.SelectorRule{Permit: true}}}}, nil
	}
	m.saved, m.revision, m.writes = true, m.revision+1, m.writes+1
	return rightswire.SelectorEdit{Outcome: rightswire.PolicyEditOutcomeApplied, Revision: strconv.Itoa(m.revision)}, nil
}

// An edit placed between the read and the apply moves the revision: the
// Allow is applied at a fresh revision. An Allow another writer saved first
// counts as saved, and a Never the person set after the read stays.
func TestAnAllowIsSavedWhenAnotherEditCameFirst(t *testing.T) {
	ctx := t.Context()
	t.Run("another edit", func(t *testing.T) {
		once := false
		m := &movingRules{between: func(m *movingRules) {
			if !once {
				once, m.revision = true, m.revision+1
			}
		}}
		out, err := AnswerPermissionQuestion(ctx, typedQuestions(), m, "account", "question", "allow")
		if err != nil || out.NotSaved || out.Edit == nil || out.Edit.Outcome != rightswire.PolicyEditOutcomeApplied || !m.saved {
			t.Fatalf("an Allow after another edit: %+v %v; rules %+v", out, err, m)
		}
	})
	for name, questions := range map[string]func() *typedQuestionsFixture{"typed": typedQuestions, "application": applicationQuestions(t)} {
		t.Run("saved first by the runtime, "+name, func(t *testing.T) {
			once := false
			m := &movingRules{between: func(m *movingRules) {
				if !once {
					once, m.saved, m.revision = true, true, m.revision+1
				}
			}}
			out, err := AnswerPermissionQuestion(ctx, questions(), m, "account", "question", "allow")
			if err != nil || out.NotSaved || out.Edit == nil || out.Edit.Outcome != rightswire.PolicyEditOutcomeApplied || m.writes != 0 {
				t.Fatalf("an Allow the runtime saved first: %+v %v; rules %+v", out, err, m)
			}
		})
	}
	t.Run("a consent block whose rules all permit", func(t *testing.T) {
		m := &movingRules{block: true}
		out, _ := AnswerPermissionQuestion(ctx, typedQuestions(), m, "account", "question", "allow")
		if m.saved || out.Edit == nil || out.Edit.Outcome == rightswire.PolicyEditOutcomeApplied {
			t.Fatalf("a consent block read as saved: %+v; rules %+v", out, m)
		}
	})
	t.Run("a later Never", func(t *testing.T) {
		once := false
		m := &movingRules{between: func(m *movingRules) {
			if !once {
				once, m.never, m.revision = true, true, m.revision+1
			}
		}}
		out, _ := AnswerPermissionQuestion(ctx, typedQuestions(), m, "account", "question", "allow")
		if m.saved || out.Edit == nil || out.Edit.Outcome == rightswire.PolicyEditOutcomeApplied {
			t.Fatalf("a later Never was replaced: %+v; rules %+v", out, m)
		}
	})
}

// applicationQuestions is typedQuestions for an application permission.
func applicationQuestions(t *testing.T) func() *typedQuestionsFixture {
	return func() *typedQuestionsFixture {
		q := typedQuestions()
		p, err := ApplicationPermission(q.details.Effect.Subject, "app:editor", "Editor", "read")
		if err != nil {
			t.Fatal(err)
		}
		q.details.Effect, q.details.EffectDigest, q.details.Origin = &p.Effect, p.Digest, "service"
		display := p.Display
		q.details.Display = &display
		return q
	}
}
