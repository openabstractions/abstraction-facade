package runtime

import (
	asksapi "github.com/openabstractions/abstraction-asks/go/abstraction/asks/api"

	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	asks "github.com/openabstractions/abstraction-asks/go"

	"github.com/openabstractions/abstraction-facade/go/client"
)

func TestResolvedQuestionsKeepAdmissionAndAnswer(t *testing.T) {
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
	question := asksapi.ApplicationQuestion{RequestKey: "permission-request", Key: "download.reach", Slots: map[string]string{"host": "example.com"}}
	var original string
	func() {
		_, stop := runJobRuntime(t, o)
		defer stop()
		ctx, cancel := testContext(t)
		defer cancel()
		c, err := fixtureMachine(t, o.Endpoint).ResolveAsksApplication(ctx, client.Requirements{})
		if err != nil {
			t.Fatal(err)
		}
		first, err := c.AskContext(ctx, question)
		if err != nil || first.Outcome.String() != "pending" || first.Answer == nil || first.Answer.Yes {
			t.Fatalf("admission %+v %v", first, err)
		}
		original = first.Answer.ID
		short, cancelWait := context.WithTimeout(ctx, 20*time.Millisecond)
		_, err = c.ObserveContext(short, question.RequestKey, 1000)
		cancelWait()
		if err == nil {
			t.Fatal("waiting budget ignored")
		}
		replay, err := c.AskContext(ctx, question)
		if err != nil || replay.Answer == nil || replay.Answer.ID != original || replay.Outcome.String() != "pending" {
			t.Fatalf("replay %+v %v", replay, err)
		}
		conflicting := question
		conflicting.Slots = map[string]string{"host": "different.example"}
		conflict, err := c.AskContext(ctx, conflicting)
		if err != nil || conflict.Outcome.String() != "conflict" {
			t.Fatalf("conflict %+v %v", conflict, err)
		}
		// The trusted native operator supplies consent independently of the client.
		if _, err := book.Answer(original, "once"); err != nil {
			t.Fatal(err)
		}
	}()
	book, err = asks.LoadApplicationBook(path)
	if err != nil {
		t.Fatal(err)
	}
	o.QuestionBook = book
	h, stop := runJobRuntime(t, o)
	defer stop()
	ctx, cancel := testContext(t)
	defer cancel()
	m := fixtureMachine(t, o.Endpoint)
	c, err := m.ResolveAsksApplication(ctx, client.Requirements{})
	if err != nil {
		t.Fatal(err)
	}
	answer, err := c.AskContext(ctx, question)
	if err != nil || answer.Outcome.String() != "answered" || answer.Answer == nil || answer.Answer.ID != original || answer.Answer.Option != "once" {
		t.Fatalf("retained answer %+v %v", answer, err)
	}
	if err := book.Forget(original); err != nil {
		t.Fatal(err)
	}
	forgotten, err := c.AskContext(ctx, question)
	if err != nil || forgotten.Outcome.String() != "gone" {
		t.Fatalf("forgotten request %+v %v", forgotten, err)
	}
	h.questions.Close()
	for {
		_, err = m.ResolveAsksApplication(ctx, client.Requirements{})
		if err != nil {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("question readiness remained green")
		case <-time.After(time.Millisecond):
		}
	}
	var refusal *client.ResolutionError
	if !errors.As(err, &refusal) || refusal.Status != "not_ready" {
		t.Fatalf("stopped questions %v", err)
	}
	if _, err := m.ResolveConfigReader(ctx, client.Requirements{}); err != nil {
		t.Fatal("questions disabled configuration", err)
	}
}
