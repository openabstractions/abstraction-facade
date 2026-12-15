package grants

import (
	"context"
	"testing"

	askswire "github.com/openabstractions/abstraction-asks/go/abstraction/asks/api"
	rightswire "github.com/openabstractions/abstraction-rights/go/abstraction/rights/api"
)

// goneRules answers every Allow's apply with outcome, and the question is
// gone by then: the runtime replaced or released it.
type goneRules struct {
	questions *typedQuestionsFixture
	outcome   rightswire.PolicyEditOutcome
}

func (g *goneRules) ListSelectorRulesContext(context.Context, string, int64) (rightswire.SelectorRulePage, error) {
	return rightswire.SelectorRulePage{Outcome: rightswire.PolicyPageOutcomePage, Revision: "revision"}, nil
}

func (g *goneRules) ApplyPermissionAllowContext(context.Context, string, string) (rightswire.SelectorEdit, error) {
	g.questions.details = askswire.TypedPermissionDetails{Question: askswire.AttributedQuestion{Question: askswire.OperatorQuestion{Outcome: askswire.OperatorQuestionOutcomeUnknown}}}
	return rightswire.SelectorEdit{Outcome: g.outcome, Revision: "revision"}, nil
}

// A later decision of the person replaced the Allow while its save waited:
// the save conflicts and the question is gone. Nothing is reported.
func TestAnAllowReplacedByALaterDecisionReportsNothing(t *testing.T) {
	q := typedQuestions()
	out, err := AnswerPermissionQuestion(t.Context(), q, &goneRules{questions: q, outcome: rightswire.PolicyEditOutcomeConflict}, "account", "question", "allow")
	if err != nil || out.NotSaved || !out.Replaced {
		t.Fatalf("a replaced Allow: %+v %v", out, err)
	}
}

// Rights refuses the Allow as invalid and the question is released: the
// Allow is reported not saved.
func TestAnAllowRefusedAsInvalidIsReportedNotSaved(t *testing.T) {
	q := typedQuestions()
	out, err := AnswerPermissionQuestion(t.Context(), q, &goneRules{questions: q, outcome: rightswire.PolicyEditOutcomeInvalid}, "account", "question", "allow")
	if err != nil || !out.NotSaved || out.Replaced {
		t.Fatalf("a refused Allow: %+v %v", out, err)
	}
}
