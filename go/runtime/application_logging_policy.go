package runtime

import (
	"context"
	"errors"
	identity "github.com/openabstractions/abstraction-identity"
	"github.com/openabstractions/abstraction-identity/go/budget"
	logwire "github.com/openabstractions/abstraction-logging/go/abstraction/logging"
	logservice "github.com/openabstractions/abstraction-logging/go/service"
	logstore "github.com/openabstractions/abstraction-logging/go/service/store"
	rights "github.com/openabstractions/abstraction-rights/go"
	rwire "github.com/openabstractions/abstraction-rights/go/abstraction/rights/api"
	"github.com/openabstractions/abstraction-rights/go/service/enforce"
)

// The local policy and a designated external enforcer have equivalent shared
// snapshot semantics. Receiving adapters never replace a missing @2 boundary.
type localSelectorDecider interface {
	CheckBatchContext(context.Context, rwire.Subject, rwire.CheckBatchRequest) rwire.BatchDecision
	CheckLegacyOperationContext(context.Context, rwire.Subject, rwire.LegacyOperationRequest) rwire.Decision
}
type externalSelectorDecider interface {
	CheckBatchForContext(context.Context, rwire.Subject, rwire.CheckBatchRequest) (rwire.BatchDecision, error)
	CheckLegacyOperationForContext(context.Context, rwire.Subject, rwire.LegacyOperationRequest) (rwire.Decision, error)
}
type batchFrameCounter struct{ size int }

var errCountedFrame = errors.New("rights: counted frame")

func (c *batchFrameCounter) ExchangeFrame(frame []byte) ([]byte, error) {
	c.size = len(frame)
	return nil, errCountedFrame
}

func applicationLogBatch(q logservice.ApplicationHistoryQuery) (rwire.CheckBatchRequest, error) {
	key := rwire.PermissionKey{Action: logstore.ApplicationLogReadAction, ResourceProfile: logstore.ApplicationLogResourceProfile}
	request := rwire.CheckBatchRequest{Resources: []rwire.ConcreteResource{}}
	if q.AboutCaller {
		// caller-log@1 has one target, the rule subject itself; no emitter is
		// checked because rows are chosen by the runtime's subject stamp.
		if q.Selection != 0 || q.Target != (logwire.ApplicationLogResource{}) || len(q.Emitters) != 0 {
			return request, errors.New("logging: caller-log query names no target")
		}
		request.Resources = append(request.Resources, rwire.ConcreteResource{Permission: rwire.PermissionKey{Action: logstore.ApplicationLogReadAction, ResourceProfile: logstore.CallerLogResourceProfile}, Target: logstore.CallerLogTarget()})
		return request, nil
	}
	switch q.Selection {
	case logwire.ApplicationLogSelectionOneApp:
		target := logstore.EncodeApplicationResource(q.Target)
		if target == nil {
			return request, errors.New("logging: invalid selected target")
		}
		request.Resources = append(request.Resources, rwire.ConcreteResource{Permission: key, Target: target})
	case logwire.ApplicationLogSelectionAllApps:
		if q.Target.Program != "" || q.Target.CapturedFileKey != "" {
			return request, errors.New("logging: all-app target has no program")
		}
		request.CollectionAdmission = &key
	default:
		return request, errors.New("logging: invalid selection")
	}
	for _, emitter := range q.Emitters {
		target := logstore.EncodeApplicationResource(emitter)
		if target == nil {
			return request, errors.New("logging: invalid emitter")
		}
		request.Resources = append(request.Resources, rwire.ConcreteResource{Permission: key, Target: target})
	}
	if len(request.Resources) > rights.MaxBatchResources {
		return request, errors.New("logging: batch exceeds shared resource limit")
	}
	return request, nil
}

func applicationLogFrameFits(subject rwire.Subject, request rwire.CheckBatchRequest) bool {
	counter := &batchFrameCounter{}
	_, err := rwire.NewSelectorAuthorizationClient(counter).CheckBatchFor(subject, request)
	return errors.Is(err, errCountedFrame) && counter.size > 0 && counter.size <= rights.MaxSelectorFrameBytes
}

func checkedApplicationLogBatch(result rwire.BatchDecision, q logservice.ApplicationHistoryQuery) ([]bool, error) {
	prefix := 0
	if q.Selection == logwire.ApplicationLogSelectionOneApp || q.AboutCaller {
		prefix = 1
	}
	if result.Outcome != rwire.BatchCheckOutcomeChecked || result.Revision == "" || len(result.Outcomes) != prefix+len(q.Emitters) {
		if result.Outcome == rwire.BatchCheckOutcomeForbidden {
			return nil, &enforce.DecisionError{Outcome: rwire.DecisionOutcomeForbidden.String()}
		}
		return nil, logservice.ErrHistoryPolicyUnavailable
	}
	admission := rwire.DecisionOutcomeUnavailable
	if prefix == 1 {
		if result.CollectionOutcome != nil {
			return nil, logservice.ErrHistoryPolicyUnavailable
		}
		admission = result.Outcomes[0]
	} else if result.CollectionOutcome != nil {
		admission = *result.CollectionOutcome
	}
	if admission != rwire.DecisionOutcomePermitted {
		return nil, classifyDecision(&enforce.DecisionError{Outcome: admission.String(), PolicyRevision: result.Revision}, logservice.ErrHistoryPolicyUnavailable)
	}
	allowed := make([]bool, len(q.Emitters))
	for i, outcome := range result.Outcomes[prefix:] {
		switch {
		case outcome == rwire.DecisionOutcomePermitted:
			allowed[i] = true
		case enforce.Evaluated(outcome) && outcome != rwire.DecisionOutcomeUnknownAction:
		default:
			// The emitter batch requires a known operation for every row;
			// an unknown action cannot establish a partial history projection.
			return nil, logservice.ErrHistoryPolicyUnavailable
		}
	}
	return allowed, nil
}

// ApplicationHistoryPolicyFromRights uses one final shared CheckBatch snapshot
// for collection admission, selection and every distinct persisted emitter.
// The exact generated request/frame also owns outgoing scanner batch budgets.
func ApplicationHistoryPolicyFromRights(decisions Decider) logservice.ApplicationHistoryPolicy {
	return logservice.ApplicationHistoryPolicy{
		Fits: func(peer *identity.Peer, q logservice.ApplicationHistoryQuery) bool {
			subject, err := enforce.SubjectFromPeer(peer)
			if err != nil {
				return false
			}
			request, err := applicationLogBatch(q)
			return err == nil && applicationLogFrameFits(subject, request)
		},
		Check: func(ctx context.Context, peer *identity.Peer, q logservice.ApplicationHistoryQuery) ([]bool, error) {
			if absentDecider(decisions) {
				return nil, logservice.ErrHistoryPolicyUnavailable
			}
			ctx, cancel := budget.Within(ctx, rights.DecisionReadBudget, rights.DecisionReadBudget)
			defer cancel()
			subject, err := enforce.SubjectFromPeer(peer)
			if err != nil || ctx.Err() != nil {
				return nil, errors.Join(logservice.ErrHistoryPolicyUnavailable, err)
			}
			request, err := applicationLogBatch(q)
			if err != nil || !applicationLogFrameFits(subject, request) {
				return nil, logservice.ErrHistoryPolicyUnavailable
			}
			var result rwire.BatchDecision
			switch d := decisions.(type) {
			case localSelectorDecider:
				result = d.CheckBatchContext(ctx, subject, request)
			case externalSelectorDecider:
				result, err = d.CheckBatchForContext(ctx, subject, request)
			default:
				return nil, logservice.ErrHistoryPolicyUnavailable
			}
			if err != nil || ctx.Err() != nil {
				return nil, errors.Join(logservice.ErrHistoryPolicyUnavailable, err, ctx.Err())
			}
			return checkedApplicationLogBatch(result, q)
		},
	}
}

func requireLegacyLogHistory(ctx context.Context, decisions Decider, peer *identity.Peer) error {
	if absentDecider(decisions) {
		return logservice.ErrHistoryPolicyUnavailable
	}
	ctx, cancel := budget.Within(ctx, rights.DecisionReadBudget, rights.DecisionReadBudget)
	defer cancel()
	subject, err := enforce.SubjectFromPeer(peer)
	if err != nil || ctx.Err() != nil {
		return errors.Join(logservice.ErrHistoryPolicyUnavailable, err)
	}
	request := rwire.LegacyOperationRequest{LegacyAction: LogHistoryAction, LegacyResource: LogHistoryResource}
	var decision rwire.Decision
	switch d := decisions.(type) {
	case localSelectorDecider:
		decision = d.CheckLegacyOperationContext(ctx, subject, request)
	case externalSelectorDecider:
		decision, err = d.CheckLegacyOperationForContext(ctx, subject, request)
	default:
		return logservice.ErrHistoryPolicyUnavailable
	}
	if err != nil || ctx.Err() != nil {
		return errors.Join(logservice.ErrHistoryPolicyUnavailable, err, ctx.Err())
	}
	if decision.Outcome == rwire.DecisionOutcomePermitted && decision.PolicyRevision != "" {
		return nil
	}
	return classifyDecision(&enforce.DecisionError{Outcome: decision.Outcome.String(), PolicyRevision: decision.PolicyRevision}, logservice.ErrHistoryPolicyUnavailable)
}

// RuntimeLogReadFromRights decides LogHistoryAction on RuntimeLogResource,
// the runtime's own records, for subject. The person's block on
// RuntimeLogResource or on the whole LogHistoryResource answers
// logservice.ErrRuntimeLogBlocked; an absent rule answers the decision error;
// an unobtainable decision answers logservice.ErrHistoryPolicyUnavailable.
func RuntimeLogReadFromRights(decisions Decider) func(context.Context, rwire.Subject) error {
	return func(ctx context.Context, subject rwire.Subject) error {
		if absentDecider(decisions) {
			return logservice.ErrHistoryPolicyUnavailable
		}
		ctx, cancel := budget.Within(ctx, rights.DecisionReadBudget, rights.DecisionReadBudget)
		defer cancel()
		var decision rwire.Decision
		for _, resource := range []string{LogHistoryResource, RuntimeLogResource} {
			request := rwire.LegacyOperationRequest{LegacyAction: LogHistoryAction, LegacyResource: resource}
			var err error
			switch d := decisions.(type) {
			case localSelectorDecider:
				decision = d.CheckLegacyOperationContext(ctx, subject, request)
			case externalSelectorDecider:
				decision, err = d.CheckLegacyOperationForContext(ctx, subject, request)
			default:
				return logservice.ErrHistoryPolicyUnavailable
			}
			if err != nil || ctx.Err() != nil {
				return errors.Join(logservice.ErrHistoryPolicyUnavailable, err, ctx.Err())
			}
			if decision.Outcome == rwire.DecisionOutcomeDenied {
				return logservice.ErrRuntimeLogBlocked
			}
		}
		if decision.Outcome == rwire.DecisionOutcomePermitted && decision.PolicyRevision != "" {
			return nil
		}
		return classifyDecision(&enforce.DecisionError{Outcome: decision.Outcome.String(), PolicyRevision: decision.PolicyRevision}, logservice.ErrHistoryPolicyUnavailable)
	}
}
