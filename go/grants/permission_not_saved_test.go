package grants

import (
	"context"
	"path/filepath"
	"testing"

	asks "github.com/openabstractions/abstraction-asks/go"
	askclient "github.com/openabstractions/abstraction-asks/go/client"
	rights "github.com/openabstractions/abstraction-rights/go/client"
)

// releasingPolicy fails the Allow's save; release models the runtime
// releasing that Allow. The failed call's context ends with it.
type releasingPolicy struct {
	*receiptRetryPolicy
	q       *answering
	release bool
	cancel  context.CancelFunc
}

func (p *releasingPolicy) ApplyFirstUseAllowContext(context.Context, string, string) (rights.PolicyEdit, error) {
	if p.release {
		p.q.record = askclient.RecordMetadata{}
	}
	p.cancel()
	return rights.PolicyEdit{Outcome: rights.PolicyEditOutcomeUnavailable}, nil
}

// ctxAnswering reads nothing on an ended context.
type ctxAnswering struct{ *answering }

func (a ctxAnswering) ReadAttributedQuestionContext(ctx context.Context, id string) (askclient.AttributedQuestion, error) {
	if err := ctx.Err(); err != nil {
		return askclient.AttributedQuestion{}, err
	}
	return a.answering.ReadAttributedQuestionContext(ctx, id)
}

// Owner 2026-11-09: a retried Allow whose save fails, and which the runtime
// released, reads NotSaved. The re-read runs on a fresh context.
func TestRetryFirstUseRuleReadsAReleasedAllowAsNotSaved(t *testing.T) {
	for _, release := range []bool{true, false} {
		program := filepath.Join(t.TempDir(), "app.exe")
		q := &answering{record: askclient.RecordMetadata{Key: asks.FirstUseKey, About: program, Text: program + " wants to abstraction.model/lookup on hf", Option: "allow"}}
		ctx, cancel := context.WithCancel(t.Context())
		p := &releasingPolicy{receiptRetryPolicy: &receiptRetryPolicy{policy: &policy{}}, q: q, release: release, cancel: cancel}
		result, err := RetryFirstUseRule(ctx, ctxAnswering{q}, p, "account", "question")
		cancel()
		if err != nil || result.Edit == nil || result.Edit.Outcome != rights.PolicyEditOutcomeUnavailable {
			t.Fatal(result, err)
		}
		if result.NotSaved != release {
			t.Fatalf("released=%v NotSaved=%v", release, result.NotSaved)
		}
	}
}
