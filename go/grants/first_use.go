package grants

import (
	"context"
	"errors"
	"log/slog"
	"github.com/openabstractions/abstraction-asks/go/typedpermission"
	"slices"
	"strings"
	"time"

	asks "github.com/openabstractions/abstraction-asks/go"
	askclient "github.com/openabstractions/abstraction-asks/go/client"
	rights "github.com/openabstractions/abstraction-rights/go/client"
)

// FirstUseWhy is the reason a rule written from a first-use answer records.
const FirstUseWhy = "asked at first use"

// QuestionOperator is the asks operator surface a first-use answer goes
// through. The answer is conditional on the question still being pending
// (ASK-O8): an answer that landed first, a delegated one included, reads
// conflict and writes no rule, so every rule-writing consumer is conditional.
type QuestionOperator interface {
	AnswerQuestionIfPendingContext(ctx context.Context, id, option string) (askclient.OperatorDecision, error)
}

// QuestionReader is the asks operator surface a rule retry reads the recorded
// answer through (ASK-O7).
type QuestionReader interface {
	ReadAttributedQuestionContext(ctx context.Context, id string) (askclient.AttributedQuestion, error)
}

// RuleOperator is the rights operator surface a first-use answer writes through.
type RuleOperator interface {
	ListPolicyContext(ctx context.Context, cursor string, limit int64) (rights.PolicyPage, error)
	SetRuleForContext(ctx context.Context, expected string, rule rights.PolicyRule, ttl time.Duration, why string) (rights.PolicyEdit, error)
	SetRulesForContext(ctx context.Context, expected string, rules []rights.PolicyRule, ttl time.Duration, why string) (rights.PolicyEdit, error)
}

// firstUseAllowOperator is the additive completion operation. Legacy custom
// RuleOperator implementations keep their ordinary setter and deny behavior.
type firstUseAllowOperator interface {
	ApplyFirstUseAllowContext(ctx context.Context, expected, id string) (rights.PolicyEdit, error)
}

// RuleReader is the rights operator surface a first-use rule is checked through.
type RuleReader interface {
	ReadRuleContext(ctx context.Context, subject rights.Subject, action, resource string) (rights.RuleRead, error)
}

// The content rights of a request input profile (storage STO-W12, inference
// INF-V4). One first-use answer on an input profile's write writes both.
const (
	ContentWriteAction = "abstraction.storage/content.write"
	ContentReadAction  = "abstraction.storage/content.read"
)

// InputProfileResources are the request input profiles a paired first-use
// question may name.
var InputProfileResources = []string{"input:image", "input:audio"}

// PairedInput reports whether action and resource name a request input
// profile's first-use question: content.write on input:image or input:audio.
// Its answer writes the same answer on content.read for that resource.
func PairedInput(action, resource string) bool {
	if action != ContentWriteAction {
		return false
	}
	for _, input := range InputProfileResources {
		if resource == input {
			return true
		}
	}
	return false
}

// OutputProfileResources are the output profiles a paired first-use question
// may name: images from an image@1 call or an image batch, speech from a
// speech@1 call, and a video job's clip (inference INF-S7, INF-V4).
var OutputProfileResources = []string{"output:image", "output:speech", "output:video"}

// PairedOutput reports whether action and resource name an output profile's
// first-use question: content.write on output:image, output:speech or
// output:video. Its answer writes the same answer on content.read for that
// resource. The read it grants covers only outputs the program's own work
// produced: the runtime reads a generated output back only for the account
// and program its provenance names (storage STO-W12, inference INF-S7).
func PairedOutput(action, resource string) bool {
	return action == ContentWriteAction && slices.Contains(OutputProfileResources, resource)
}

// Paired reports whether action and resource name a paired first-use
// question, an input profile's (PairedInput) or an output profile's
// (PairedOutput).
func Paired(action, resource string) bool {
	return asks.PairedPermission(action, resource)
}

// FirstUseRule is the explicit legacy projection of the rule an answer writes.
// Current services use FirstUsePermissionRules after ReadQuestionAsker.
// for account: the exact permit for allow, the exact deny for never. ok is
// false for another question, a pending one, or another option. A paired
// input-profile answer writes one more rule, FirstUseRules' second.
func FirstUseRule(account string, record askclient.RecordMetadata) (rights.PolicyRule, bool) {
	rules := FirstUseRules(account, record)
	if len(rules) == 0 {
		return rights.PolicyRule{}, false
	}
	return rules[0], true
}

// FirstUseRules is the explicit legacy projection of every rule an answer
// writes for account, in order: the rule the question names, then, for a
// paired input- or output-profile question (Paired), the same answer on
// content.read for the same program and resource (INF-V4). Nil for another
// question, a pending one, or another option. It is retained for native legacy
// integration; operator consumers select the legacy reader only after a service
// explicitly refuses ReadQuestionAsker with unknown_method.
func FirstUseRules(account string, record askclient.RecordMetadata) []rights.PolicyRule {
	permission, ok := asks.LegacyPermission(account, record.Key, record.About, record.Text)
	if !ok {
		return nil
	}
	return FirstUsePermissionRules(account, record, permission)
}

// FirstUsePermissionRules derives the exact complete effect from structured
// trusted occurrence data. Presentation wording supplies no policy target.
func FirstUsePermissionRules(account string, record askclient.RecordMetadata, permission asks.PermissionRequest) []rights.PolicyRule {
	if record.Key != asks.FirstUseKey || !asks.ValidPermissionRequest(permission) || permission.Targets[0].Account != account || (record.Option != "allow" && record.Option != asks.Never.Name) {
		return nil
	}
	permit := record.Option == "allow"
	var rules []rights.PolicyRule
	for _, target := range permission.Targets {
		if strings.HasPrefix(target.Action, applicationCommandPrefix) {
			return nil // app effects require the complete retained typed occurrence
		}
		rules = append(rules, rights.PolicyRule{Subject: rights.Subject{Account: target.Account, Program: target.Program}, Action: target.Action, Resource: target.Resource, Permit: permit})
	}
	return rules
}

// Rule states of an answered first-use question.
const (
	// RuleWritten: the rule on record permits or denies as the answer did.
	RuleWritten = "written"
	// RuleNotWritten: no unexpired rule on record matches the answer.
	// RetryFirstUseRule writes it from the recorded answer.
	RuleNotWritten = "not_written"
	// RuleDelegated: a delegated responder recorded the answer under a bounded
	// permit (ASK-R4). RetryFirstUseRule refuses to make it permanent.
	RuleDelegated = "delegated"
	// RuleCompleted is the occurrence receipt confirmed at the freshly listed
	// revision. Current permits never establish this proof.
	RuleCompleted = "completed"
	// RuleChanged: another edit set or removed a target's rule while the answer
	// was being written. That newer rule stays and the answer wrote nothing.
	RuleChanged = "changed"
)

// FirstUseRuleState reads the rule an answered first-use question names and
// reports RuleWritten, RuleNotWritten, RuleChanged for an opposite rule set
// after the answer, or the rights service's read outcome
// when it could not tell (forbidden, unavailable, invalid). A transport error
// reads unavailable. A record FirstUseRule refuses reads invalid.
func FirstUseRuleState(ctx context.Context, policy RuleReader, account string, record askclient.RecordMetadata) string {
	rules := FirstUseRules(account, record)
	return firstUseRulesState(ctx, policy, rules, record.Answered)
}

// setAfter reports whether a rule's set_at is later than an answer's time.
func setAfter(setAt, answered string) bool {
	set, setErr := time.Parse(time.RFC3339Nano, setAt)
	at, atErr := time.Parse(time.RFC3339Nano, answered)
	return setErr == nil && atErr == nil && set.After(at)
}

func firstUseRulesState(ctx context.Context, policy RuleReader, rules []rights.PolicyRule, answered string) string {
	if len(rules) == 0 {
		return "invalid"
	}
	// Every rule the answer writes must be on record; the first that is not
	// decides the state.
	for _, rule := range rules {
		read, err := policy.ReadRuleContext(ctx, rule.Subject, rule.Action, rule.Resource)
		switch {
		case err != nil:
			return "unavailable"
		case read.Outcome == rights.RuleReadOutcomeFound && read.Record != nil && read.Record.Rule.Permit == rule.Permit:
			continue
		case read.Outcome == rights.RuleReadOutcomeFound && read.Record != nil && setAfter(read.Record.SetAt, answered):
			return RuleChanged
		case read.Outcome == rights.RuleReadOutcomeFound || read.Outcome == rights.RuleReadOutcomeExpired || read.Outcome == rights.RuleReadOutcomeUnknown:
			return RuleNotWritten
		default:
			return read.Outcome.String()
		}
	}
	return RuleWritten
}

// ListedFirstUseRuleState reads the structured target and who answered (ASK-O7).
// A rule not on record for a
// responder's answer reads RuleDelegated, which RetryFirstUseRule refuses, in
// place of RuleNotWritten. A failed details read reports unavailable; retry
// independently reads the pinned target again before writing.
func ListedFirstUseRuleState(ctx context.Context, questions QuestionReader, policy RuleReader, account string, record askclient.RecordMetadata) string {
	detailsReader, ok := questions.(typedpermission.DetailsReader)
	if !ok {
		return "unavailable"
	}
	details, err := readQuestionDetails(ctx, detailsReader, account, record.ID)
	if err != nil {
		return "unavailable"
	}
	read := details.Question.Question
	if read.Outcome != askclient.OperatorQuestionOutcomeFound || read.Record == nil || details.Permission == nil {
		return "invalid"
	}
	state := firstUseRulesState(ctx, policy, FirstUsePermissionRules(account, *read.Record, *details.Permission), read.Record.Answered)
	if state != RuleNotWritten && state != RuleChanged {
		return state
	}
	if read.AnsweredBy != nil && *read.AnsweredBy == askclient.AnswererResponder {
		return RuleDelegated
	}
	return state
}

// Answered is a person's answer to a question and, for a first-use question,
// the rule the answer wrote. Rule is nil when the answer writes none: another
// question, a refusal, or an answer the question service did not record.
// RuleOutcome is the rights service's word when no edit was sent: the listing
// outcome, or empty.
type Answered struct {
	Decision askclient.OperatorDecision `json:"decision"`
	Rule     *rights.PolicyRule         `json:"rule,omitempty"`
	Edit     *rights.PolicyEdit         `json:"edit,omitempty"`
	// Paired is the content.read rule written in the same edit as Rule.
	// PairedEdit reports that shared atomic outcome without claiming the
	// primary rule's Current as the paired rule's current state (INF-V4).
	Paired      *rights.PolicyRule `json:"paired,omitempty"`
	PairedEdit  *rights.PolicyEdit `json:"paired_edit,omitempty"`
	RuleOutcome string             `json:"rule_outcome,omitempty"`
	// NotSaved is an Allow whose rule its owner could not save. The owner
	// released the answer: the app's next first use asks afresh.
	NotSaved bool `json:"not_saved,omitempty"`
}

// AnswerQuestion records the person's option, then, when the question is a
// runtime's first-use question, writes the rule the option names for account:
// allow writes the exact permit, never writes the exact deny, and refuse writes
// nothing (research/rights-defaults/DECISION.md §2). The rule is written at the
// revision listed just before, with FirstUseWhy. Another rights edit
// between the list and the write moves the revision, and the write lists again
// within ruleRevisionAttempts. A target whose rule another edit set or removed
// meanwhile reads RuleChanged and stays as it is. An answer whose rule did not land is logged
// with its cause. The answer is recorded only while the question is pending
// (ASK-O8): an answered question reads conflict, the same option included,
// and no rule is written. RetryFirstUseRule writes a rule that did not land.
// The question service grants nothing.
func AnswerQuestion(ctx context.Context, questions QuestionOperator, policy RuleOperator, account, id, option string) (Answered, error) {
	before := rulesBeforeAnswer(ctx, questions, policy, account, id, option)
	decision, err := questions.AnswerQuestionIfPendingContext(ctx, id, option)
	result := Answered{Decision: decision}
	if err != nil || decision.Outcome != askclient.OperatorDecisionOutcomeAnswered || decision.Record == nil {
		return result, err
	}
	if result.Decision.Record.Key != asks.FirstUseKey {
		return result, nil
	}
	detailsReader, ok := questions.(typedpermission.DetailsReader)
	if !ok {
		return result, errors.New("asks: structured question reader unavailable")
	}
	details, err := readQuestionDetails(ctx, detailsReader, account, id)
	if err != nil {
		return result, err
	}
	read := details.Question.Question
	if read.Outcome != askclient.OperatorQuestionOutcomeFound || read.Record == nil || read.Record.ID != id || read.Record.Option != option || details.Permission == nil {
		return result, errors.New("asks: the answered permission occurrence is unavailable")
	}
	answered, write := result, firstUseWrite{policy: policy, account: account, permission: *details.Permission, before: before}
	for attempt := 1; ; attempt++ {
		result, err = write.run(ctx, answered)
		if err == nil || ctx.Err() != nil || attempt == firstUseWriteAttempts {
			break
		}
		// A failed exchange leaves the rights connection unusable; the
		// next attempt opens a fresh one within the caller's lifetime.
		slog.Warn("asks: the answer's rule write failed; retrying on a fresh rights connection", "question_id", id, "attempt", attempt, "error", PermissionErrorClass(err))
		if fresh, ok := policy.(RuleReconnector); ok {
			fresh.Reconnect()
		}
	}
	if err != nil {
		slog.Error("asks: the answer was recorded and its rule was not written", "question_id", id, "option", option, "error", PermissionErrorClass(err))
	} else if cause := unwrittenCause(result); cause != "" {
		slog.Error("asks: the answer was recorded and its rule was not written", "question_id", id, "option", option, "outcome", cause)
	}
	result.NotSaved = firstUseAllowReleased(ctx, detailsReader, account, id, result, err)
	return result, err
}

// rulesBeforeAnswer reads the rules an Allow or Never is about to replace, so
// a rule set as the answer is recorded reads as newer. The read takes at most
// releaseReadBudget and half of what is left of ctx. Without a full read it
// returns nil, and the rule write reads them after the answer.
func rulesBeforeAnswer(ctx context.Context, questions QuestionOperator, policy RuleOperator, account, id, option string) []rights.RuleRead {
	details, ok := questions.(typedpermission.DetailsReader)
	reader, checked := policy.(RuleReader)
	if !ok || !checked || option != "allow" && option != "never" {
		return nil
	}
	budget := releaseReadBudget
	if deadline, ok := ctx.Deadline(); ok {
		budget = min(budget, time.Until(deadline)/2)
	}
	bounded, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	question, err := readQuestionDetails(bounded, details, account, id)
	if err != nil || question.Permission == nil || question.Question.Question.Record == nil {
		return nil
	}
	record := *question.Question.Question.Record
	if record.Key != asks.FirstUseKey || record.Option != "" {
		return nil
	}
	record.Option = option
	reads, _, err := readTargetRules(bounded, reader, FirstUsePermissionRules(account, record, *question.Permission))
	if err != nil {
		if fresh, ok := policy.(RuleReconnector); ok {
			fresh.Reconnect()
		}
		return nil
	}
	return reads
}

// firstUseWriteAttempts bounds the rule writes AnswerQuestion makes for one
// answer when the rights connection fails.
const firstUseWriteAttempts = 3

// ruleRevisionAttempts bounds the writes of one answer's rule while other
// rights edits keep moving the policy revision.
const ruleRevisionAttempts = 8

// unwrittenCause is the rights service's word for an answer's rule that is
// not on record, or empty when the answer writes none or its rule landed.
func unwrittenCause(result Answered) string {
	switch {
	case result.Rule == nil || result.RuleOutcome == RuleCompleted:
		return ""
	case result.RuleOutcome != "":
		return result.RuleOutcome
	case result.Edit != nil && result.Edit.Outcome != rights.PolicyEditOutcomeApplied:
		return result.Edit.Outcome.String()
	}
	return ""
}

// RuleReconnector is a RuleOperator that drops its rights connection, so the
// next call opens a fresh one.
type RuleReconnector interface {
	Reconnect()
}

// firstUseAllowReleased reads, after an Allow's rule did not save, whether
// its owner released the answer.
func firstUseAllowReleased(ctx context.Context, questions typedpermission.DetailsReader, account, id string, result Answered, err error) bool {
	if result.Decision.Record == nil || result.Decision.Record.Option != "allow" || result.Rule == nil || result.RuleOutcome == RuleCompleted ||
		err == nil && result.Edit != nil && result.Edit.Outcome == rights.PolicyEditOutcomeApplied {
		return false
	}
	return questionReleased(ctx, func(ctx context.Context) (askclient.OperatorQuestionOutcome, error) {
		reread, err := readQuestionDetails(ctx, questions, account, id)
		return reread.Question.Question.Outcome, err
	})
}

// RetryFirstUseRule reads the question's recorded answer (ASK-O7) and writes
// the rule a first-use answer names, as AnswerQuestion would have. It never
// answers. A pending question reads conflict; the read's unknown, invalid,
// forbidden and unavailable keep their words. Decision carries the recorded
// record when the read found an answer. An Allow reconciles its native receipt:
// conflict at the freshly listed revision is RuleCompleted. Other conflicts
// relist within ruleRevisionAttempts, without recording another answer. A
// retried Never replaces the targets' rules as they stand when it starts,
// and a rule set or removed after that stays and reads RuleChanged. A
// retried Allow is saved by its owner against the answer's own audit
// position: a rule set or removed after the answer stays.
func RetryFirstUseRule(ctx context.Context, questions QuestionReader, policy RuleOperator, account, id string) (Answered, error) {
	detailsReader, ok := questions.(typedpermission.DetailsReader)
	if !ok {
		return Answered{}, errors.New("asks: structured question reader unavailable")
	}
	details, err := readQuestionDetails(ctx, detailsReader, account, id)
	if err != nil {
		return Answered{}, err
	}
	read := details.Question.Question
	switch {
	case read.Outcome != askclient.OperatorQuestionOutcomeFound || read.Record == nil:
		outcome := askclient.OperatorDecisionOutcomeUnavailable
		switch read.Outcome {
		case askclient.OperatorQuestionOutcomeUnknown:
			outcome = askclient.OperatorDecisionOutcomeUnknown
		case askclient.OperatorQuestionOutcomeInvalid:
			outcome = askclient.OperatorDecisionOutcomeInvalid
		case askclient.OperatorQuestionOutcomeForbidden:
			outcome = askclient.OperatorDecisionOutcomeForbidden
		}
		return Answered{Decision: askclient.OperatorDecision{Outcome: outcome}}, nil
	case read.Record.Option == "":
		return Answered{Decision: askclient.OperatorDecision{Outcome: askclient.OperatorDecisionOutcomeConflict}}, nil
	case read.AnsweredBy != nil && *read.AnsweredBy == askclient.AnswererResponder:
		// A delegated answer came with a bounded permit (ASK-R4); a retry never
		// turns it into a permanent rule.
		return Answered{Decision: askclient.OperatorDecision{Outcome: askclient.OperatorDecisionOutcomeAnswered, Record: read.Record}, RuleOutcome: RuleDelegated}, nil
	}
	result := Answered{Decision: askclient.OperatorDecision{Outcome: askclient.OperatorDecisionOutcomeAnswered, Record: read.Record}}
	if details.Permission == nil {
		return result, nil
	}
	write := firstUseWrite{policy: policy, account: account, permission: *details.Permission}
	result, err = write.run(ctx, result)
	result.NotSaved = firstUseAllowReleased(ctx, detailsReader, account, id, result, err)
	return result, err
}

// firstUseWrite is one answer's rule write. before holds each target's rule as
// it was before the write first listed the policy; it stays the same across
// conflicts and fresh connections.
type firstUseWrite struct {
	policy     RuleOperator
	account    string
	permission asks.PermissionRequest
	before     []rights.RuleRead
}

// run writes the answer's rules. A conflict from another rights edit lists
// the policy again. Every write is conditional on a revision at which each
// target still held its rule from before, or already held the answer's own; a
// target that another edit set or removed reads RuleChanged and is left as it
// is. A RuleOperator without RuleReader has no such check and writes once.
func (w *firstUseWrite) run(ctx context.Context, answered Answered) (Answered, error) {
	rules := FirstUsePermissionRules(w.account, *answered.Decision.Record, w.permission)
	if len(rules) == 0 {
		return answered, nil
	}
	answered.Rule = &rules[0]
	if len(rules) == 2 {
		answered.Paired = &rules[1]
	}
	reader, checked := w.policy.(RuleReader)
	if checked && w.before == nil {
		before, outcome, err := readTargetRules(ctx, reader, rules)
		if err != nil || outcome != "" {
			answered.RuleOutcome = outcome
			return answered, err
		}
		w.before = before
	}
	for attempt := 1; ; attempt++ {
		result, moved, err := w.once(ctx, reader, answered, rules)
		if err != nil || !moved || !checked || attempt == ruleRevisionAttempts || ctx.Err() != nil {
			return result, err
		}
	}
}

// readTargetRules reads the rule on every target. outcome is the rights
// service's word when one could not be read.
func readTargetRules(ctx context.Context, reader RuleReader, rules []rights.PolicyRule) (reads []rights.RuleRead, outcome string, err error) {
	for _, rule := range rules {
		read, err := reader.ReadRuleContext(ctx, rule.Subject, rule.Action, rule.Resource)
		if err != nil {
			return nil, "", err
		}
		switch read.Outcome {
		case rights.RuleReadOutcomeFound, rights.RuleReadOutcomeExpired, rights.RuleReadOutcomeUnknown:
			reads = append(reads, read)
		default:
			return nil, read.Outcome.String(), nil
		}
	}
	return reads, "", nil
}

// sameTargetRule reports whether a target still holds its rule from before,
// or already holds the lasting rule the answer writes. An expired rule decides
// nothing and any later edit removes it, so it reads as no rule.
func sameTargetRule(before, now rights.RuleRead, answer rights.PolicyRule) bool {
	for _, read := range []*rights.RuleRead{&before, &now} {
		if read.Outcome == rights.RuleReadOutcomeExpired {
			*read = rights.RuleRead{Outcome: rights.RuleReadOutcomeUnknown}
		}
	}
	if now.Outcome == rights.RuleReadOutcomeFound && now.Record != nil && now.Record.Rule.Permit == answer.Permit && now.Record.Expires == "" {
		return true
	}
	if before.Outcome != now.Outcome || before.Record == nil || now.Record == nil {
		return before.Outcome == now.Outcome && before.Record == nil && now.Record == nil
	}
	return *before.Record == *now.Record
}

// once writes the answer's one or two exact rules in one rights edit. A paired
// answer cannot leave only its write grant behind. moved reports that another
// edit moved the policy revision and nothing was written.
func (w *firstUseWrite) once(ctx context.Context, reader RuleReader, result Answered, rules []rights.PolicyRule) (_ Answered, moved bool, _ error) {
	policy, rule := w.policy, rules[0]
	page, err := policy.ListPolicyContext(ctx, "", 1)
	if err != nil {
		return result, false, err
	}
	if page.Outcome != rights.PolicyPageOutcomePage {
		result.RuleOutcome = page.Outcome.String()
		return result, false, nil
	}
	if page.Revision == "" {
		result.RuleOutcome = rights.PolicyEditOutcomeUnavailable.String()
		return result, false, nil
	}
	if slices.ContainsFunc(w.before, func(read rights.RuleRead) bool { return read.Revision != page.Revision }) {
		now, outcome, err := readTargetRules(ctx, reader, rules)
		if err != nil || outcome != "" {
			result.RuleOutcome = outcome
			return result, false, err
		}
		for i, read := range now {
			if !sameTargetRule(w.before[i], read, rules[i]) {
				result.RuleOutcome = RuleChanged
				return result, false, nil
			}
		}
		if slices.ContainsFunc(now, func(read rights.RuleRead) bool { return read.Revision != page.Revision }) {
			result.Edit = &rights.PolicyEdit{Outcome: rights.PolicyEditOutcomeConflict, Revision: now[0].Revision}
			return result, true, nil
		}
	}
	var edit rights.PolicyEdit
	if result.Decision.Record.Option == "allow" {
		apply, supported := policy.(firstUseAllowOperator)
		if !supported {
			result.RuleOutcome = rights.PolicyEditOutcomeUnavailable.String()
			return result, false, errors.New("rights: first-use Allow completion is unavailable")
		}
		edit, err = apply.ApplyFirstUseAllowContext(ctx, page.Revision, result.Decision.Record.ID)
	} else if len(rules) == 2 {
		edit, err = policy.SetRulesForContext(ctx, page.Revision, rules, 0, FirstUseWhy)
	} else {
		edit, err = policy.SetRuleForContext(ctx, page.Revision, rule, 0, FirstUseWhy)
	}
	if err != nil {
		return result, false, err
	}
	result.Edit = &edit
	if result.Decision.Record.Option == "allow" && edit.Outcome == rights.PolicyEditOutcomeConflict && edit.Revision == page.Revision {
		result.RuleOutcome = RuleCompleted
	}
	if len(rules) == 2 {
		pairedEdit := edit
		pairedEdit.Current = nil
		result.PairedEdit = &pairedEdit
	}
	return result, edit.Outcome == rights.PolicyEditOutcomeConflict && result.RuleOutcome != RuleCompleted, nil
}
