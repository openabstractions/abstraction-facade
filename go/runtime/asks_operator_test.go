package runtime

import (
	asksapi "github.com/openabstractions/abstraction-asks/go/abstraction/asks/api"
	askswait "github.com/openabstractions/abstraction-asks/go/abstraction/asks/responderwait"

	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	asks "github.com/openabstractions/abstraction-asks/go"
	asksservice "github.com/openabstractions/abstraction-asks/go/application"
	cas "github.com/openabstractions/abstraction-cas/go"
	"github.com/openabstractions/abstraction-facade/go/client"
	identity "github.com/openabstractions/abstraction-identity"
	"github.com/openabstractions/abstraction-identity/listen"
	rights "github.com/openabstractions/abstraction-rights/go"
	rwire "github.com/openabstractions/abstraction-rights/go/abstraction/rights/api"
)

func TestExistingRightsPolicyPreparesResponderBeforeBook(t *testing.T) {
	bookPath := filepath.Join(t.TempDir(), "questions.json")
	if programProofUnavailable() {
		t.Skip("native Program fixture; no XPC proof")
	}
	book, err := asks.LoadApplicationBook(bookPath)
	if err != nil {
		t.Fatal(err)
	}
	record, _, err := book.AskApplication("runtime-only", "runtime", "prepare", asks.FirstUseKey, map[string]string{"program": filepath.Join(t.TempDir(), "target.exe"), "action": "abstraction.model/lookup", "resource": "hf"}, listen.Seen{})
	if err != nil {
		t.Fatal(err)
	}
	policy, err := rights.LoadDecisionPolicy(filepath.Join(t.TempDir(), "rights.json"), []string{rights.MetaAnswerAction})
	if err != nil {
		t.Fatal(err)
	}
	var refreshes atomic.Int64
	policy.RefreshMetaHolder = func(ctx context.Context) error {
		refreshes.Add(1)
		bounded, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		_, err := cas.ReadLimitContext(bounded, bookPath, 16<<20)
		return err
	}
	o := jobOptions(t)
	o.RightsPolicy, o.RightsEndpoint = policy, fixtureSibling(t, o.JobEndpoint, "-rights")
	o.QuestionBook, o.QuestionEndpoint = book, fixtureSibling(t, o.JobEndpoint, "-asks")
	target := rwire.Subject{Account: "test-account", Program: filepath.Join(t.TempDir(), "answerer.exe")}
	o.QuestionResponder = func(ctx context.Context, _ *identity.Peer, _ asks.Record, _, _ string) (asksservice.ResponderEffect, error) {
		decision := policy.ExplainForContext(ctx, target, rights.MetaAnswerAction, rights.MetaScopeApps)
		if decision.Outcome != rwire.DecisionOutcomeNotGranted {
			return nil, errors.New("outer preparation lost before Book authorization")
		}
		return nil, nil
	}
	o.QuestionResponderWait = func(context.Context, *identity.Peer) (bool, error) { return true, nil }
	var admissions atomic.Int64
	o.QuestionResponderAdmission = func(ctx context.Context, peer *identity.Peer) error {
		admissions.Add(1)
		decision := policy.ExplainForContext(ctx, target, rights.MetaAnswerAction, rights.MetaScopeApps)
		if peer == nil || decision.Outcome != rwire.DecisionOutcomeNotGranted {
			return errors.New("responder admission lost its peer or prepared context")
		}
		return ctx.Err()
	}
	withoutResponder := o
	withoutResponder.QuestionResponder = nil
	withoutResponder.QuestionResponderWait = nil
	if unexpected, err := Listen(withoutResponder); err == nil {
		_ = unexpected.Close()
		t.Fatal("responder admission configured without a responder authority")
	}
	_, stop := runJobRuntime(t, o)
	defer stop()
	m := fixtureMachine(t, o.Endpoint)
	binding, err := m.ResolveService(t.Context(), client.AsksResponderWaitContract, client.Requirements{Scope: client.ScopeLocal})
	if err != nil {
		t.Fatal(err)
	}
	_, release := book.ObserveQuestionWait(record.ID)
	defer release()
	page, err := askswait.NewResponderWaitClient(binding.Transport().WithContext(t.Context())).ListWaiting("", 64)
	if err != nil || page.Outcome.String() != "page" || len(page.IDs) != 1 || page.IDs[0] != record.ID || refreshes.Load() != 1 || admissions.Load() != 0 {
		t.Fatal(page, err, refreshes.Load(), admissions.Load())
	}
	refreshes.Store(0)
	got, err := asksapi.NewQuestionResponderClient(listen.FrameClient{Endpoint: o.QuestionEndpoint, Server: fixtureServer(o.QuestionEndpoint)}.WithContext(t.Context())).Answer(record.ID, "allow")
	if err != nil || got.Outcome.String() != "answered" || refreshes.Load() != 1 || admissions.Load() != 1 {
		t.Fatal(got, err, refreshes.Load(), admissions.Load())
	}
}

func TestResolvedQuestionOperatorAuthorityAndRestart(t *testing.T) {
	if programProofUnavailable() {
		t.Skip("current Program proof limitation")
	}
	path := filepath.Join(t.TempDir(), "questions.json")
	book, err := asks.LoadApplicationBook(path)
	if err != nil {
		t.Fatal(err)
	}
	o := jobOptions(t)
	o.QuestionBook, o.QuestionEndpoint = book, fixtureSibling(t, o.JobEndpoint, "-asks")
	var allow atomic.Bool
	o.QuestionOperator = func(ctx context.Context, peer *identity.Peer) error {
		process, err := peer.Process.AtLeast(listen.Program.Process)
		if err != nil || process.PID != os.Getpid() || !allow.Load() {
			return asksservice.ErrOperatorForbidden
		}
		return ctx.Err()
	}
	question := asksapi.ApplicationQuestion{RequestKey: "operator-question", Key: "download.reach", Slots: map[string]string{"host": "example.com"}}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var id, cursor string
	func() {
		h, stop := runJobRuntime(t, o)
		defer stop()
		m := fixtureMachine(t, o.Endpoint)
		app, err := m.ResolveAsksApplication(ctx, client.Requirements{})
		if err != nil {
			t.Fatal(err)
		}
		admitted, err := app.AskContext(ctx, question)
		if err != nil || admitted.Answer == nil {
			t.Fatalf("admission: %+v %v", admitted, err)
		}
		id = admitted.Answer.ID
		operator, err := m.ResolveAsksOperator(ctx, client.Requirements{})
		if err != nil {
			t.Fatal(err)
		}
		refused, err := operator.AnswerQuestionContext(ctx, id, "once")
		if err != nil || refused.Outcome.String() != "forbidden" || refused.Record != nil {
			t.Fatalf("unprivileged answer: %+v %v", refused, err)
		}
		hidden, err := operator.ListQuestionsContext(ctx, "", 1)
		if err != nil || hidden.Outcome.String() != "forbidden" || len(hidden.Records) != 0 {
			t.Fatalf("unprivileged history: %+v %v", hidden, err)
		}
		pending, err := app.ObserveContext(ctx, question.RequestKey, 0)
		if err != nil || pending.Outcome.String() != "pending" {
			t.Fatalf("refusal changed answer: %+v %v", pending, err)
		}
		allow.Store(true)
		second := question
		second.RequestKey = "second-question"
		second.Slots = map[string]string{"host": "second.example"}
		if _, err := app.AskContext(ctx, second); err != nil {
			t.Fatal(err)
		}
		page, err := operator.ListQuestionsContext(ctx, "", 1)
		if err != nil || page.Outcome.String() != "page" || len(page.Records) != 1 || page.Next == "" || page.Complete {
			t.Fatalf("bounded history: %+v %v", page, err)
		}
		cursor = page.Next
		decision, err := operator.AnswerQuestionContext(ctx, id, "once")
		if err != nil || decision.Outcome.String() != "answered" || decision.Record == nil {
			t.Fatalf("answer: %+v %v", decision, err)
		}
		changed, err := operator.ListQuestionsContext(ctx, cursor, 1)
		if err != nil || changed.Outcome.String() != "gap" {
			t.Fatalf("changed history: %+v %v", changed, err)
		}
		answered, err := app.ObserveContext(ctx, question.RequestKey, 0)
		if err != nil || answered.Outcome.String() != "answered" || answered.Answer == nil || answered.Answer.Option != "once" {
			t.Fatalf("application answer: %+v %v", answered, err)
		}
		replay, err := operator.AnswerQuestionContext(ctx, id, "once")
		if err != nil || replay.Record == nil || replay.Record.Answered != decision.Record.Answered {
			t.Fatalf("replay: %+v %v", replay, err)
		}
		conflict, err := operator.AnswerQuestionContext(ctx, id, "refuse")
		if err != nil || conflict.Outcome.String() != "conflict" {
			t.Fatalf("conflicting answer: %+v %v", conflict, err)
		}
		allow.Store(false)
		denied, err := operator.ListQuestionsContext(ctx, cursor, 1)
		if err != nil || denied.Outcome.String() != "forbidden" {
			t.Fatalf("revoked history: %+v %v", denied, err)
		}
		h.questions.Close()
		for {
			_, err = m.ResolveAsksOperator(ctx, client.Requirements{})
			if err != nil {
				break
			}
			select {
			case <-ctx.Done():
				t.Fatal("operator readiness retained")
			case <-time.After(time.Millisecond):
			}
		}
		var refusal *client.ResolutionError
		if !errors.As(err, &refusal) || refusal.Status != "not_ready" {
			t.Fatalf("stopped operator: %v", err)
		}
		if _, err = m.ResolveConfigReader(ctx, client.Requirements{}); err != nil {
			t.Fatal("questions disabled config", err)
		}
	}()
	allow.Store(true)
	book, err = asks.LoadApplicationBook(path)
	if err != nil {
		t.Fatal(err)
	}
	o.QuestionBook = book
	_, stop := runJobRuntime(t, o)
	defer stop()
	m := fixtureMachine(t, o.Endpoint)
	operator, err := m.ResolveAsksOperator(ctx, client.Requirements{})
	if err != nil {
		t.Fatal(err)
	}
	gap, err := operator.ListQuestionsContext(ctx, cursor, 1)
	if err != nil || gap.Outcome.String() != "gap" {
		t.Fatalf("restart history: %+v %v", gap, err)
	}
	replay, err := operator.AnswerQuestionContext(ctx, id, "once")
	if err != nil || replay.Outcome.String() != "answered" {
		t.Fatalf("restart answer: %+v %v", replay, err)
	}
}
