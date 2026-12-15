package grants

import (
	"context"
	"errors"
	"time"
	"unicode"
	"unicode/utf8"

	askswire "github.com/openabstractions/abstraction-asks/go/abstraction/asks/api"
	rights "github.com/openabstractions/abstraction-rights/go"
)

// PermissionNotSaved is the one notice after an Allow whose permission
// could not be saved. app is the asking app's title.
func PermissionNotSaved(app string) string {
	return "OpenAbstractions couldn't save that permission. " + PermissionNotSavedBody(app)
}

// PermissionNotSavedTitle and PermissionNotSavedBody are the same notice as
// one OS notification's title and body (architect popup ruling 2026-11-10,
// row 32).
const PermissionNotSavedTitle = "Couldn't save that permission"

func PermissionNotSavedBody(app string) string { return app + " will ask again." }

// classedSentinels are the Rights errors a permission save returns, each a
// fixed sentence without data.
var classedSentinels = []error{
	rights.ErrMetaHolderUnavailable, rights.ErrNoMetaRule, rights.ErrMetaTarget, rights.ErrMetaHolder,
	rights.ErrPermissionUnavailable, rights.ErrDecisionStateMissing, rights.ErrNoService, rights.ErrRuleDeadline,
	rights.ErrNotGranted, rights.ErrExclusiveHeld,
	rights.ErrHostDecisionsNotAdopted, rights.ErrHostViewNotReady, rights.ErrHostNotServing, rights.ErrHostBindingChanged,
	rights.ErrHostBindingUnavailable, rights.ErrAskerPathUnread, rights.ErrAskerImageMissing, rights.ErrAllowPinUnsaved,
}

// PermissionErrorClass names why a permission save failed, for diagnostics:
// a context class, the class an error names with ErrorClass, a known Rights
// sentinel, or "other". It carries no path or personal data.
func PermissionErrorClass(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, context.DeadlineExceeded):
		return "deadline"
	case errors.Is(err, context.Canceled):
		return "cancelled"
	}
	var named interface{ ErrorClass() string }
	if errors.As(err, &named) {
		if class := named.ErrorClass(); boundedClass(class) {
			return class
		}
	}
	for _, sentinel := range classedSentinels {
		if errors.Is(err, sentinel) {
			return sentinel.Error()
		}
	}
	return "other"
}

func boundedClass(class string) bool {
	return class != "" && len(class) <= 120 && utf8.ValidString(class) && !containsControl(class)
}

func containsControl(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}

// releaseReadBudget bounds the re-read after a failed save. It runs on a
// fresh context: the failed call's own deadline may have passed.
const releaseReadBudget = 2 * time.Second

// questionReleased reads whether the effect owner released an Allow it could
// not save. A question still answered Allow stays unconfirmed: its save may
// have landed, or be retried.
func questionReleased(ctx context.Context, read func(context.Context) (askswire.OperatorQuestionOutcome, error)) bool {
	fresh, cancel := context.WithTimeout(context.WithoutCancel(ctx), releaseReadBudget)
	defer cancel()
	outcome, err := read(fresh)
	return err == nil && outcome == askswire.OperatorQuestionOutcomeUnknown
}
