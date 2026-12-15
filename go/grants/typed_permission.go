package grants

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/openabstractions/abstraction-asks/go/typedpermission"
	"log/slog"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	asks "github.com/openabstractions/abstraction-asks/go"
	askswire "github.com/openabstractions/abstraction-asks/go/abstraction/asks/api"
	"github.com/openabstractions/abstraction-facade/go/abstraction/facade/appmodel"
	rights "github.com/openabstractions/abstraction-rights/go"
	rightswire "github.com/openabstractions/abstraction-rights/go/abstraction/rights/api"
)

const applicationCommandPrefix = "abstraction.facade/command."

func applicationResource(resource string) bool {
	name, ok := strings.CutPrefix(resource, "app:")
	return ok && name != "" && len(resource) <= 1024 && utf8.ValidString(name) && strings.IndexFunc(name, unicode.IsControl) < 0 && !strings.ContainsAny(name, "*?\\/")
}

// ApplicationCommandAction is the finite FAC-M19 class/resource validator.
// The native enforcer and consent adapter read the same generated class set.
func ApplicationCommandAction(class, resource string) (string, bool) {
	_, ok := appmodel.ParseCommandClass(class)
	return applicationCommandPrefix + class, ok && applicationResource(resource)
}

func applicationClasses(class string) ([]string, string) {
	switch class {
	case "read", "reveal", "propose":
		return []string{"propose", "read", "reveal"}, "routine"
	case "edit", "commit", "spend":
		return []string{"commit", "edit", "spend"}, "standing"
	}
	return nil, ""
}

var applicationWords = map[string]string{"read": "Read what is open", "reveal": "Point things out", "propose": "Suggest changes", "edit": "Change what is open", "commit": "Run and queue work", "spend": "Spend money within the application's limit", "destroy": "Delete or overwrite", "send": "Send data off this device"}

func applicationTitle(title string) bool {
	return title != "" && len(title) <= 1024 && utf8.ValidString(title) && strings.IndexFunc(title, unicode.IsControl) < 0
}

// ApplicationCommandSentence projects the finite class and captured title to
// person text. It constructs no permission effect or one-call approval.
func ApplicationCommandSentence(class, title string) (string, bool) {
	if _, ok := appmodel.ParseCommandClass(class); !ok || !applicationTitle(title) {
		return "", false
	}
	switch class {
	case "send":
		return "Send data from " + title + " off this device", true
	case "spend":
		return "Spend money in " + title + " within the application's limit", true
	default:
		return applicationWords[class] + " in " + title, true
	}
}

func applicationPermissionDefinitions() []rightswire.PermissionDefinition {
	var rows []rightswire.PermissionDefinition
	for _, class := range appmodel.CommandClassValues() {
		word := class.String()
		mode := rightswire.PermissionFirstUseNone
		if _, kind := applicationClasses(word); kind == "routine" {
			mode = rightswire.PermissionFirstUseExact
		}
		operations := []string{"abstraction.facade/applications@3#Call", "abstraction.facade/applications@3#Activate"}
		if word == "read" {
			operations = append(operations, "abstraction.facade/applications@3#Describe", "abstraction.facade/applications@3#Commands")
		}
		rows = append(rows, rightswire.PermissionDefinition{Action: applicationCommandPrefix + word, OwnerContract: "abstraction.facade/appmodel@1", Operations: operations, ResourceProfile: rights.LegacyExactResourceProfile, ResourceType: "app:<registered application name>", EnforcedBy: []string{"abstraction.facade/applications@3"}, Disclosure: applicationWords[word] + " in the captured application.", Lifecycle: "One exact kept application; current policy, manifest revision and owned instance are rechecked before dispatch and protected replay. Routine and standing effects retain all three operations; destroy/send occurrence consent creates no reusable grant.", FirstUse: mode, Served: true})
	}
	return rows
}

// ApplicationPermission prepares the complete visible FAC-M19/M20 effect.
// It accepts only an already captured application resource and bound subject.
func ApplicationPermission(subject rightswire.Subject, resource, title, class string) (asks.TypedPermission, error) {
	classes, kind := applicationClasses(class)
	if _, ok := ApplicationCommandAction(class, resource); !ok || kind == "" || !applicationTitle(title) || !asks.ValidPermissionTarget(asks.PermissionTarget{Account: subject.Account, Program: subject.Program, Action: applicationCommandPrefix + class, Resource: resource}) {
		return asks.TypedPermission{}, errors.New("facade: invalid application permission")
	}
	target, _ := json.Marshal(resource)
	p := asks.TypedPermission{Effect: rightswire.PermissionEffect{Subject: subject}, Origin: "service"}
	for _, member := range classes {
		p.Effect.Selections = append(p.Effect.Selections, rightswire.PermissionSelection{Permission: rightswire.PermissionKey{Action: applicationCommandPrefix + member, ResourceProfile: rights.LegacyExactResourceProfile}, Selector: rightswire.ResourceSelector{Kind: rightswire.ResourceSelectorKindOne, Target: slices.Clone(target)}})
		sentence, _ := ApplicationCommandSentence(member, title)
		p.Display.Selections = append(p.Display.Selections, askswire.PermissionDisplaySelection{Operation: applicationWords[member], Target: title, Collection: "This application", Disclosure: sentence + "."})
	}
	p.Display.BundleLabel = "Access to " + title
	p.Display.BundleDisclosure = "Exactly these three operations on this application (registered name: " + strings.TrimPrefix(resource, "app:") + ")."
	if kind == "standing" {
		p.Display.BundleDisclosure += " The three capabilities follow what this application offers now and through updates. Spending follows the application's own limit. Only the person can allow this standing permission."
	}
	p.Digest = asks.PermissionEffectDigest(p.Effect)
	if !asks.ValidTypedPermission(p) {
		return asks.TypedPermission{}, errors.New("facade: application permission exceeds bounds")
	}
	return p, nil
}

// ApplicationPermissionRules validates the whole retained finite effect and
// projects its exact three selections to existing legacy policy rules.
func ApplicationPermissionRules(effect rightswire.PermissionEffect) ([]rightswire.PolicyRule, string, bool) {
	if effect.Bundle != nil || len(effect.Selections) != 3 {
		return nil, "", false
	}
	first := effect.Selections[0]
	class, ok := strings.CutPrefix(first.Permission.Action, applicationCommandPrefix)
	var resource string
	if !ok || json.Unmarshal(first.Selector.Target, &resource) != nil {
		return nil, "", false
	}
	expected, err := ApplicationPermission(effect.Subject, resource, resource, class)
	if err != nil || asks.PermissionEffectDigest(effect) != expected.Digest || !bytes.Equal(first.Selector.Target, expected.Effect.Selections[0].Selector.Target) {
		return nil, "", false
	}
	// Digest binds the full action/profile/target set. Display remains a frozen
	// owner explanation; it never supplies any part of this projection.
	_, kind := applicationClasses(class)
	rules := make([]rightswire.PolicyRule, 0, 3)
	for _, s := range effect.Selections {
		rules = append(rules, rightswire.PolicyRule{Subject: effect.Subject, Action: s.Permission.Action, Resource: resource, Permit: true})
	}
	return rules, kind, true
}

type PermissionQuestionOperator interface {
	typedpermission.PermissionDetailsReader
	AnswerPermissionIfPendingContext(ctx context.Context, id, option string) (askswire.OperatorDecision, error)
}
type PermissionRuleOperator interface {
	ListSelectorRulesContext(ctx context.Context, cursor string, limit int64) (rightswire.SelectorRulePage, error)
	ApplyPermissionAllowContext(ctx context.Context, expectedRevision, id string) (rightswire.SelectorEdit, error)
}

type PermissionEffectUndoOperator interface {
	ListSelectorRulesContext(context.Context, string, int64) (rightswire.SelectorRulePage, error)
	UndoPermissionEffectContext(context.Context, string, string) (rightswire.SelectorEdit, error)
}

// UndoPermissionQuestion addresses only the retained occurrence. The receiving
// owner validates its full effect and actual actor before removing current rules.
func UndoPermissionQuestion(ctx context.Context, questions typedpermission.PermissionDetailsReader, policy PermissionEffectUndoOperator, account, id string) (rightswire.SelectorEdit, error) {
	details, err := readTypedPermissionDetails(ctx, questions, account, id)
	if err != nil {
		return rightswire.SelectorEdit{}, err
	}
	q := details.Question.Question
	if q.Outcome != askswire.OperatorQuestionOutcomeFound || q.Record == nil || q.Record.Option != "allow" || q.AnsweredBy == nil || details.Effect == nil || policy == nil {
		return rightswire.SelectorEdit{}, errors.New("asks: retained permission Allow required")
	}
	if *q.AnsweredBy == askswire.AnswererResponder {
		if _, kind, ok := ApplicationPermissionRules(*details.Effect); !ok || kind != "routine" {
			return rightswire.SelectorEdit{}, errors.New("asks: unsupported responder permission")
		}
	} else if *q.AnsweredBy != askswire.AnswererOperator {
		return rightswire.SelectorEdit{}, errors.New("asks: permission actor unavailable")
	}
	page, err := policy.ListSelectorRulesContext(ctx, "", 1)
	if err != nil {
		return rightswire.SelectorEdit{}, err
	}
	if page.Outcome != rightswire.PolicyPageOutcomePage {
		return rightswire.SelectorEdit{}, errors.New("rights: permission revision unavailable")
	}
	return policy.UndoPermissionEffectContext(ctx, page.Revision, id)
}

type PermissionAnswered struct {
	Decision    askswire.OperatorDecision    `json:"decision"`
	Effect      *rightswire.PermissionEffect `json:"effect,omitempty"`
	Edit        *rightswire.SelectorEdit     `json:"edit,omitempty"`
	RuleOutcome string                       `json:"rule_outcome,omitempty"`
	// NotSaved is an Allow whose permission its owner could not save. The
	// owner released the answer: the app's next request asks afresh.
	NotSaved bool `json:"not_saved,omitempty"`
	// Replaced is an Allow that a later decision of the person replaced
	// while it waited for its save: the save conflicted and the question is
	// gone. The newer decision counts, and nothing is reported.
	Replaced bool `json:"replaced,omitempty"`
	// Later, set when the caller's time ended while the Allow's save ran,
	// delivers the save's own outcome once it ends.
	Later <-chan PermissionSaveEnd `json:"-"`
}

// PermissionSaveEnd is the outcome of an Allow's save that outlived its
// caller: the answer and the save's error.
type PermissionSaveEnd struct {
	Answered PermissionAnswered
	Err      error
}

// Conditional answer and complete immutable rule effect are separate commits.
// Only the retained occurrence ID reaches Rights; no UI supplies rule targets.
func AnswerPermissionQuestion(ctx context.Context, questions PermissionQuestionOperator, policy PermissionRuleOperator, account, id, option string) (PermissionAnswered, error) {
	decision, err := questions.AnswerPermissionIfPendingContext(ctx, id, option)
	result := PermissionAnswered{Decision: decision}
	if err != nil || decision.Outcome != askswire.OperatorDecisionOutcomeAnswered || decision.Record == nil {
		return result, err
	}
	if option != "allow" {
		return result, nil
	}
	return completePermission(ctx, questions, policy, account, id, result)
}
func RetryPermissionEffect(ctx context.Context, questions typedpermission.PermissionDetailsReader, policy PermissionRuleOperator, account, id string) (PermissionAnswered, error) {
	return completePermission(ctx, questions, policy, account, id, PermissionAnswered{})
}
func completePermission(ctx context.Context, questions typedpermission.PermissionDetailsReader, policy PermissionRuleOperator, account, id string, result PermissionAnswered) (PermissionAnswered, error) {
	details, err := readTypedPermissionDetails(ctx, questions, account, id)
	if err != nil {
		return result, err
	}
	q := details.Question.Question
	if q.Outcome != askswire.OperatorQuestionOutcomeFound || q.Record == nil || q.Record.Option != "allow" || q.AnsweredBy == nil || *q.AnsweredBy != askswire.AnswererOperator || details.Effect == nil {
		return result, errors.New("asks: retained typed operator Allow required")
	}
	if result.Decision.Record != nil && (result.Decision.Record.ID != id || result.Decision.Record.Option != "allow") {
		return result, errors.New("asks: different permission answer won")
	}
	result.Decision = askswire.OperatorDecision{Outcome: askswire.OperatorDecisionOutcomeAnswered, Record: q.Record}
	result.Effect = details.Effect
	if policy == nil {
		result.RuleOutcome = "unavailable"
		return result, errors.New("rights: typed effect completion unavailable")
	}
	// The person's Allow is OpenAbstractions' own work: it runs to its end
	// with the caller's values after the asking call has left, and the
	// caller waits for it within its own time. The save has no deadline of
	// its own beyond the rights service's.
	type saved struct {
		result PermissionAnswered
		err    error
	}
	done := make(chan saved, 1)
	work := context.WithoutCancel(ctx)
	go func(result PermissionAnswered) {
		r, err := applyPermissionAllow(work, questions, policy, account, id, result)
		done <- saved{r, err}
	}(result)
	select {
	case s := <-done:
		return s.result, s.err
	case <-ctx.Done():
		slog.Info("asks: a permission Allow is still being saved after its caller left", "question_id", id)
		later := make(chan PermissionSaveEnd, 1)
		go func() {
			s := <-done
			later <- PermissionSaveEnd{Answered: s.result, Err: s.err}
		}()
		result.Later = later
		return result, ctx.Err()
	}
}

// applyPermissionAllow applies the retained Allow at a freshly listed
// revision. A conflict lists again, within ruleRevisionAttempts. Rights
// answers applied for an Allow another writer saved first; a Never, a
// removal or a consent block stays. An Allow left unsaved logs the edit's
// outcome.
func applyPermissionAllow(ctx context.Context, questions typedpermission.PermissionDetailsReader, policy PermissionRuleOperator, account, id string, result PermissionAnswered) (PermissionAnswered, error) {
	for attempt := 1; ; attempt++ {
		page, err := policy.ListSelectorRulesContext(ctx, "", 1)
		if err != nil {
			slog.Warn("asks: a permission Allow was not saved", "question_id", id, "error", PermissionErrorClass(err))
			return result, err
		}
		if page.Outcome != rightswire.PolicyPageOutcomePage {
			result.RuleOutcome = page.Outcome.String()
			slog.Warn("asks: a permission Allow was not saved", "question_id", id, "outcome", result.RuleOutcome)
			return result, nil
		}
		edit, err := policy.ApplyPermissionAllowContext(ctx, page.Revision, id)
		if err != nil {
			slog.Warn("asks: a permission Allow was not saved", "question_id", id, "error", PermissionErrorClass(err))
			result.NotSaved = allowReleased(ctx, questions, account, id)
			return result, err
		}
		result.Edit = &edit
		if edit.Outcome == rightswire.PolicyEditOutcomeApplied {
			return result, nil
		}
		if edit.Outcome == rightswire.PolicyEditOutcomeConflict && attempt < ruleRevisionAttempts {
			continue
		}
		released := allowReleased(ctx, questions, account, id)
		if released && edit.Outcome == rightswire.PolicyEditOutcomeConflict {
			slog.Info("asks: a permission Allow was replaced by a later decision", "question_id", id)
			result.Replaced = true
			return result, nil
		}
		slog.Warn("asks: a permission Allow was not saved", "question_id", id, "outcome", edit.Outcome.String(), "attempts", attempt)
		result.NotSaved = released
		return result, nil
	}
}

func allowReleased(ctx context.Context, questions typedpermission.PermissionDetailsReader, account, id string) bool {
	return questionReleased(ctx, func(ctx context.Context) (askswire.OperatorQuestionOutcome, error) {
		details, err := readTypedPermissionDetails(ctx, questions, account, id)
		return details.Question.Question.Outcome, err
	})
}
