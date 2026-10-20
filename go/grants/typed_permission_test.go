package grants

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	asks "github.com/openabstractions/abstraction-asks/go"
	askswire "github.com/openabstractions/abstraction-asks/go/abstraction/asks/api"
	rightswire "github.com/openabstractions/abstraction-rights/go/abstraction/rights/api"
)

func TestApplicationPermissionExactCompleteEffects(t *testing.T) {
	subject := rightswire.Subject{Account: "test-account", Program: filepath.Join(t.TempDir(), "beneficiary.exe")}
	for _, tc := range []struct {
		class, kind string
		actions     []string
	}{
		{"read", "routine", []string{"propose", "read", "reveal"}},
		{"edit", "standing", []string{"commit", "edit", "spend"}},
	} {
		p, err := ApplicationPermission(subject, "app:editor", "Editor", tc.class)
		if err != nil || !asks.ValidTypedPermission(p) {
			t.Fatal(p, err)
		}
		rules, kind, ok := ApplicationPermissionRules(p.Effect)
		if !ok || kind != tc.kind || len(rules) != 3 || len(p.Display.Selections) != 3 {
			t.Fatal(rules, kind, ok)
		}
		for i, rule := range rules {
			if rule.Subject != subject || rule.Resource != "app:editor" || rule.Action != applicationCommandPrefix+tc.actions[i] || !rule.Permit {
				t.Fatal(rule)
			}
			if p.Display.Selections[i].Operation == "" || p.Display.Selections[i].Target != "Editor" {
				t.Fatal(p.Display)
			}
		}
		if tc.kind == "standing" && (!strings.Contains(p.Display.Selections[2].Operation, "Spend money") || !strings.Contains(p.Display.BundleDisclosure, "Only the person")) {
			t.Fatal(p.Display)
		}
		for _, class := range tc.actions {
			same, err := ApplicationPermission(subject, "app:editor", "Changed trusted title", class)
			if err != nil || same.Digest != p.Digest || same.Display.Selections[0].Target != "Changed trusted title" {
				t.Fatal("title/class changed authority", same, err)
			}
		}
		for _, mutate := range []func(*rightswire.PermissionEffect){
			func(e *rightswire.PermissionEffect) { e.Selections = e.Selections[:2] },
			func(e *rightswire.PermissionEffect) { e.Selections[2].Selector.Target = []byte(`"app:other"`) },
			func(e *rightswire.PermissionEffect) {
				e.Selections[2].Permission.Action = applicationCommandPrefix + "destroy"
			},
			func(e *rightswire.PermissionEffect) {
				e.Selections[0], e.Selections[1] = e.Selections[1], e.Selections[0]
			},
		} {
			changed, err := asks.CloneTypedPermission(p)
			if err != nil {
				t.Fatal(err)
			}
			mutate(&changed.Effect)
			if _, _, ok := ApplicationPermissionRules(changed.Effect); ok {
				t.Fatal("accepted changed complete effect", changed.Effect)
			}
		}
	}
	for _, class := range []string{"destroy", "send", "unknown"} {
		if _, err := ApplicationPermission(subject, "app:editor", "Editor", class); err == nil {
			t.Fatal("reusable grant for", class)
		}
	}
	for _, resource := range []string{"app:", "app:*", "file:editor"} {
		if _, err := ApplicationPermission(subject, resource, "Editor", "read"); err == nil {
			t.Fatal("accepted", resource)
		}
	}
	for _, title := range []string{"", "bad\ntitle", string([]byte{0xff})} {
		if _, err := ApplicationPermission(subject, "app:editor", title, "read"); err == nil {
			t.Fatal("invalid trusted title", title)
		}
	}
	permission := asks.PermissionRequest{Targets: []asks.PermissionTarget{{Account: subject.Account, Program: subject.Program, Action: applicationCommandPrefix + "read", Resource: "app:editor"}}}
	if rules := FirstUsePermissionRules(subject.Account, askswire.RecordMetadata{Key: asks.FirstUseKey, Option: "allow"}, permission); len(rules) != 0 {
		t.Fatal("singleton bypass", rules)
	}
	permission.Targets[0].Resource = "app:*"
	if rules := FirstUsePermissionRules(subject.Account, askswire.RecordMetadata{Key: asks.FirstUseKey, Option: "allow"}, permission); len(rules) != 0 {
		t.Fatal("malformed app resource used singleton bypass", rules)
	}
	definitions := applicationPermissionDefinitions()
	if len(definitions) != 8 || !slices.ContainsFunc(definitions, func(d rightswire.PermissionDefinition) bool {
		return d.Action == applicationCommandPrefix+"send" && d.FirstUse == rightswire.PermissionFirstUseNone
	}) {
		t.Fatal(definitions)
	}
}

func TestApplicationCommandSentenceUsesCapturedTitleAndNoEffect(t *testing.T) {
	for _, class := range []string{"read", "reveal", "propose", "edit", "commit", "spend", "destroy", "send"} {
		text, ok := ApplicationCommandSentence(class, "Editor")
		if !ok || !strings.Contains(text, "Editor") || strings.Contains(text, "app:") {
			t.Fatal(class, text, ok)
		}
		if class == "send" && text != "Send data from Editor off this device" {
			t.Fatal(text)
		}
		if class == "spend" && text != "Spend money in Editor within the application's limit" {
			t.Fatal(text)
		}
	}
	for _, tc := range [][2]string{{"unknown", "Editor"}, {"read", ""}, {"read", "bad\ntitle"}} {
		if text, ok := ApplicationCommandSentence(tc[0], tc[1]); ok || text != "" {
			t.Fatal(tc, text, ok)
		}
	}
}

type typedQuestionsFixture struct {
	details  askswire.TypedPermissionDetails
	decision askswire.OperatorDecision
}

func (q *typedQuestionsFixture) ReadPermissionDetailsContext(context.Context, string) (askswire.TypedPermissionDetails, error) {
	return q.details, nil
}
func (q *typedQuestionsFixture) AnswerPermissionIfPendingContext(_ context.Context, id, option string) (askswire.OperatorDecision, error) {
	if q.decision.Outcome != 0 {
		return q.decision, nil
	}
	r := q.details.Question.Question.Record
	r.Option, r.Yes, r.Answered = option, option == "allow", time.Now().UTC().Format(time.RFC3339Nano)
	by := askswire.AnswererOperator
	q.details.Question.Question.AnsweredBy = &by
	return askswire.OperatorDecision{Outcome: askswire.OperatorDecisionOutcomeAnswered, Record: r}, nil
}

type typedRulesFixture struct {
	revision string
	id       string
	calls    int
	err      error
}

func (p *typedRulesFixture) ListSelectorRulesContext(context.Context, string, int64) (rightswire.SelectorRulePage, error) {
	return rightswire.SelectorRulePage{Outcome: rightswire.PolicyPageOutcomePage, Revision: "revision"}, nil
}
func (p *typedRulesFixture) ApplyPermissionAllowContext(_ context.Context, revision, id string) (rightswire.SelectorEdit, error) {
	p.revision, p.id, p.calls = revision, id, p.calls+1
	return rightswire.SelectorEdit{Outcome: rightswire.PolicyEditOutcomeApplied, Revision: "next"}, p.err
}
func typedQuestions() *typedQuestionsFixture {
	effect := rightswire.PermissionEffect{Subject: rightswire.Subject{Account: "account", Program: filepath.Join(os.TempDir(), "requester.exe")}, Selections: []rightswire.PermissionSelection{{Permission: rightswire.PermissionKey{Action: "abstraction.credentials/read", ResourceProfile: "abstraction.credentials/named@1"}, Selector: rightswire.ResourceSelector{Kind: rightswire.ResourceSelectorKindAll}}}}
	return &typedQuestionsFixture{details: askswire.TypedPermissionDetails{Question: askswire.AttributedQuestion{Question: askswire.OperatorQuestion{Outcome: askswire.OperatorQuestionOutcomeFound, Record: &askswire.RecordMetadata{ID: "question", Asker: "requester", About: effect.Subject.Program, Key: asks.TypedPermissionKey, Text: "OA permission request", Options: []string{"allow", "refuse"}, Asked: time.Now().UTC().Format(time.RFC3339Nano)}}}, Effect: &effect, EffectDigest: asks.PermissionEffectDigest(effect), Origin: "application", Display: &askswire.PermissionDisplay{Selections: []askswire.PermissionDisplaySelection{{Operation: "Read secret values", Target: "All saved secrets", Collection: "Saved secrets in this account", AllEffect: "Present and future saved secrets", Disclosure: "Exports raw secret values"}}}}}
}

func TestTypedPermissionCompletionUsesRetainedIDAndSeparateEffect(t *testing.T) {
	ctx := context.Background()
	q, p := typedQuestions(), &typedRulesFixture{}
	out, err := AnswerPermissionQuestion(ctx, q, p, "account", "question", "allow")
	if err != nil || out.Effect == nil || out.Edit == nil || out.Edit.Outcome != rightswire.PolicyEditOutcomeApplied || p.id != "question" || p.revision != "revision" || p.calls != 1 {
		t.Fatalf("completion = %+v, %v; policy %+v", out, err, p)
	}
	p.err = errors.New("lost effect reply")
	out, err = RetryPermissionEffect(ctx, q, p, "account", "question")
	if err == nil || out.Decision.Record == nil || out.Effect == nil || out.Edit != nil {
		t.Fatalf("uncertain effect inferred applied: %+v, %v", out, err)
	}
	q, p = typedQuestions(), &typedRulesFixture{}
	out, err = AnswerPermissionQuestion(ctx, q, p, "account", "question", "refuse")
	if err != nil || out.Effect != nil || out.Edit != nil || p.calls != 0 {
		t.Fatalf("refusal wrote effect: %+v, %v", out, err)
	}
	q = typedQuestions()
	out, err = AnswerPermissionQuestion(ctx, q, nil, "account", "question", "allow")
	if err == nil || out.Decision.Record == nil || out.Effect == nil || out.Edit != nil || out.RuleOutcome != "unavailable" {
		t.Fatalf("unavailable owner claimed completion: %+v %v", out, err)
	}
}
func TestTypedPermissionCompletionRejectsForeignOrResponderAnswers(t *testing.T) {
	for _, mutate := range []func(*typedQuestionsFixture){
		func(q *typedQuestionsFixture) { q.details.Effect.Subject.Account = "other" },
		func(q *typedQuestionsFixture) {
			by := askswire.AnswererResponder
			q.details.Question.Question.AnsweredBy = &by
		},
		func(q *typedQuestionsFixture) {
			q.details.Question.Question.Record.Option = "refuse"
			q.details.Question.Question.Record.Yes = false
		},
	} {
		q, p := typedQuestions(), &typedRulesFixture{}
		_, _ = q.AnswerPermissionIfPendingContext(context.Background(), "question", "allow")
		mutate(q)
		if _, err := RetryPermissionEffect(context.Background(), q, p, "account", "question"); err == nil || p.calls != 0 {
			t.Fatalf("invalid effect reached policy: %v, %+v", err, p)
		}
	}
}
