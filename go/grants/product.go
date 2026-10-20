package grants

import (
	"context"
	"fmt"
	"time"

	identity "github.com/openabstractions/abstraction-identity"
	rights "github.com/openabstractions/abstraction-rights/go/client"
)

// A product grant is a rule a product writes for an app on the person's
// behalf, after the person approved it elsewhere, such as Setup's one
// answered question. It never replaces a rule the person holds: Allow,
// Don't allow, a first-use answer or a rule set in Saved permissions stays
// exactly as set, with its reason and setter. Write is the person's own
// exact edit (rights grant --for, the Panel's Allow) and replaces the rule
// on purpose; WriteProduct is the one writer for product grants.

// ProductOperator is the rights operator surface a product grant reads and
// writes, one exact rule at a time.
type ProductOperator interface {
	RuleReader
	Operator
}

// ProductRemover is a ProductOperator that also removes one exact rule.
type ProductRemover interface {
	ProductOperator
	RevokeRuleContext(ctx context.Context, expected string, subject rights.Subject, action, resource string) (rights.PolicyEdit, error)
}

// ProductResult is what one product grant did. Written lists the rules it
// wrote; Held lists the rules an existing rule already decides, left as set.
type ProductResult struct {
	Written []Rule `json:"written"`
	Held    []Rule `json:"held"`
}

// productAttempts bounds the reads again after another edit moved the
// policy revision between a read and its conditional write.
const productAttempts = 3

// WriteProduct writes each rule as a permit for subject with why, only
// where the rights service holds no rule for that subject, action and
// resource. An existing rule, permit or deny, stays exactly as set and is
// reported Held. An expired rule decides nothing and is written over.
//
// Each write is conditional on the policy revision its read returned (the
// operator's compare-and-set, expected revision), so an edit that lands
// between the read and the write makes it a conflict, and WriteProduct
// reads again, at most productAttempts times. A refusal or a policy that
// kept changing is an error, with the rules written before it.
func WriteProduct(ctx context.Context, operator ProductOperator, subject rights.Subject, rules []Rule, ttl time.Duration, why string) (ProductResult, error) {
	result := ProductResult{Written: []Rule{}, Held: []Rule{}}
	for _, rule := range rules {
		held, err := writeProductRule(ctx, operator, subject, rule, ttl, why)
		if err != nil {
			return result, err
		}
		if held {
			result.Held = append(result.Held, rule)
		} else {
			result.Written = append(result.Written, rule)
		}
	}
	return result, nil
}

func writeProductRule(ctx context.Context, operator ProductOperator, subject rights.Subject, rule Rule, ttl time.Duration, why string) (held bool, err error) {
	for attempt := 0; attempt < productAttempts; attempt++ {
		read, err := operator.ReadRuleContext(ctx, subject, rule.Action, rule.Resource)
		if err != nil {
			return false, err
		}
		switch read.Outcome {
		case rights.RuleReadOutcomeFound:
			return true, nil
		case rights.RuleReadOutcomeUnknown, rights.RuleReadOutcomeExpired:
		default:
			return false, fmt.Errorf("grants: %s on %s: read %s", rule.Action, rule.Resource, read.Outcome.String())
		}
		edit, err := operator.SetRuleForContext(ctx, read.Revision, rights.PolicyRule{Subject: subject, Action: rule.Action, Resource: rule.Resource, Permit: true}, ttl, why)
		if err != nil {
			return false, err
		}
		switch edit.Outcome {
		case rights.PolicyEditOutcomeApplied:
			return false, nil
		case rights.PolicyEditOutcomeConflict:
			continue
		}
		return false, fmt.Errorf("grants: %s on %s: %s", rule.Action, rule.Resource, edit.Outcome.String())
	}
	return false, fmt.Errorf("grants: %s on %s: the permissions kept changing", rule.Action, rule.Resource)
}

// ProductWrote reports a standing permit that setter wrote with why: the
// only rule a product may count as its own grant, show with Undo or remove.
func ProductWrote(record *rights.RuleRecord, setter rights.Subject, why string) bool {
	return record != nil && record.Rule.Permit && record.Why == why &&
		record.SetBy.Account == setter.Account && identity.SameSubjectProgram(record.SetBy.Program, setter.Program)
}

// RemoveProduct removes each rule for subject that is still the product's
// own grant (ProductWrote with setter and why); a rule the person set or
// changed since stays. Each removal is conditional on the revision its read
// returned, read again after a conflict as WriteProduct does.
func RemoveProduct(ctx context.Context, operator ProductRemover, setter, subject rights.Subject, rules []Rule, why string) error {
	for _, rule := range rules {
		removed := false
		for attempt := 0; attempt < productAttempts && !removed; attempt++ {
			read, err := operator.ReadRuleContext(ctx, subject, rule.Action, rule.Resource)
			if err != nil {
				return err
			}
			if read.Outcome != rights.RuleReadOutcomeFound || !ProductWrote(read.Record, setter, why) {
				removed = true
				break
			}
			edit, err := operator.RevokeRuleContext(ctx, read.Revision, subject, rule.Action, rule.Resource)
			if err != nil {
				return err
			}
			switch edit.Outcome {
			case rights.PolicyEditOutcomeApplied:
				removed = true
			case rights.PolicyEditOutcomeConflict:
			default:
				return fmt.Errorf("grants: removing %s on %s: %s", rule.Action, rule.Resource, edit.Outcome.String())
			}
		}
		if !removed {
			return fmt.Errorf("grants: removing %s on %s: the permissions kept changing", rule.Action, rule.Resource)
		}
	}
	return nil
}
