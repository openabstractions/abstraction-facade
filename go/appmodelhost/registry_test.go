package appmodelhost

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/openabstractions/abstraction-facade/go/abstraction/facade/appmodel"
)

// session drives one served registry through its stdio, one request at a time.
type session struct {
	t      *testing.T
	in     *io.PipeWriter
	out    *bufio.Reader
	id     int
	served chan error
}

func serveRegistry(t *testing.T, r *Registry) *session {
	t.Helper()
	inRead, inWrite := io.Pipe()
	outRead, outWrite := io.Pipe()
	s := &session{t: t, in: inWrite, out: bufio.NewReader(outRead), served: make(chan error, 1)}
	go func() { s.served <- r.Serve(context.Background(), "fixture", "0", inRead, outWrite) }()
	return s
}

// call sends one tools/call and decodes the answer's record into answer.
func (s *session) call(tool string, arguments any, answer any) {
	s.t.Helper()
	s.id++
	raw, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": s.id, "method": "tools/call", "params": map[string]any{"name": tool, "arguments": arguments}})
	if err != nil {
		s.t.Fatal(err)
	}
	s.frame(raw, answer)
}

func (s *session) frame(raw []byte, answer any) {
	s.t.Helper()
	if _, err := s.in.Write(append(raw, '\n')); err != nil {
		s.t.Fatal(err)
	}
	lines := make(chan []byte, 1)
	go func() {
		line, _ := s.out.ReadBytes('\n')
		lines <- line
	}()
	var line []byte
	select {
	case line = <-lines:
	case <-time.After(10 * time.Second):
		s.t.Fatalf("no answer to %s", raw)
	}
	var reply struct {
		ID     int
		Error  any
		Result struct {
			Content []struct{ Text string }
		}
	}
	if err := json.Unmarshal(line, &reply); err != nil || reply.Error != nil || reply.ID != s.id {
		s.t.Fatalf("answer %s to %s: %v", line, raw, err)
	}
	if answer == nil {
		return
	}
	if len(reply.Result.Content) == 0 {
		s.t.Fatalf("answer %s carries no record", line)
	}
	if err := appmodel.FromJSON([]byte(reply.Result.Content[0].Text), answer); err != nil {
		s.t.Fatalf("record %s: %v", reply.Result.Content[0].Text, err)
	}
}

// record encodes one generated record as a tool's arguments.
func record(t *testing.T, v any) json.RawMessage {
	t.Helper()
	raw, err := appmodel.ToJSON(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func (s *session) close() {
	s.t.Helper()
	s.in.Close()
	go io.Copy(io.Discard, s.out)
	select {
	case err := <-s.served:
		if err != nil {
			s.t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		s.t.Fatal("Serve did not return at EOF")
	}
}

// One kind, one command applied, proposed and refused, a context read and a
// Reveal, through the generated binding and the built ABI3 library (rulings
// 2026-11-24 appmodel-abi, 4).
func TestRegistryDeclaresAndAnswers(t *testing.T) {
	lib := library(t)
	r, err := Open(lib, "registry-fixture", []string{"proposal"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Kind(appmodel.Kind{Name: "item", Title: "Item", Schema: `{"type":"object","properties":{"value":{"type":"integer"}}}`}); err != nil {
		t.Fatal(err)
	}
	if err := r.Kind(appmodel.Kind{Name: "Bad", Title: "Bad", Schema: `{"type":"object"}`}); err == nil {
		t.Fatal("an invalid kind name was declared")
	}
	var mu sync.Mutex
	value := 0
	read := func() ([]appmodel.Entity, []appmodel.Collection) {
		mu.Lock()
		defer mu.Unlock()
		return []appmodel.Entity{{ID: "one", Kind: "item", Properties: `{"value":` + strconv.Itoa(value) + `}`}}, nil
	}
	var calls []string
	set := func(call *Call) (json.RawMessage, error) {
		var arguments struct{ Value int }
		if err := json.Unmarshal([]byte(call.Invocation.Arguments), &arguments); err != nil {
			return nil, err
		}
		calls = append(calls, call.Command+":"+call.Invocation.Mode.String())
		if arguments.Value < 0 {
			return nil, Refuse("invalid", "negative")
		}
		if call.Invocation.Mode == appmodel.InvokeModePropose {
			return json.RawMessage(strconv.Quote(fmt.Sprintf("set value to %d", arguments.Value))), nil
		}
		mu.Lock()
		value = arguments.Value
		mu.Unlock()
		if _, err := call.Context.Commit(); err != nil {
			return nil, err
		}
		return json.RawMessage(fmt.Sprintf(`{"value":%d}`, arguments.Value)), nil
	}
	schema := `{"type":"object","properties":{"value":{"type":"integer"}}}`
	if err := r.Command(appmodel.CommandSpec{Name: "item.set", Title: "Set", Class: appmodel.CommandClassEdit, InputSchema: schema, OutputSchema: schema, Proposable: true}, set); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Context("document", "Document", read); err != nil {
		t.Fatal(err)
	}
	s := serveRegistry(t, r)
	s.id = 1
	s.frame([]byte(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`), nil)
	var page appmodel.ContextPage
	s.call("app_contexts", map[string]any{}, &page)
	if len(page.Contexts) != 1 {
		t.Fatalf("contexts %+v", page)
	}
	entry := page.Contexts[0]
	invoke := func(mode string, v int, key string) appmodel.CommandResult {
		var answer appmodel.CommandResult
		m, _ := appmodel.ParseInvokeMode(mode)
		s.call("item.set", record(t, appmodel.Invocation{Context: entry.Context, Arguments: fmt.Sprintf(`{"value":%d}`, v), Mode: m, ExpectedRevision: entry.Revision, IdempotencyKey: key}), &answer)
		return answer
	}
	if answer := invoke("apply", 7, "k1"); answer.Outcome != appmodel.CommandOutcomeApplied || answer.Effects != `{"value":7}` {
		t.Fatalf("apply %+v", answer)
	}
	s.call("app_contexts", map[string]any{}, &page)
	entry = page.Contexts[0]
	if answer := invoke("propose", 9, ""); answer.Outcome != appmodel.CommandOutcomeProposed || answer.Summary != "set value to 9" || answer.Proposal == "" {
		t.Fatalf("propose %+v", answer)
	}
	if answer := invoke("apply", -1, "k2"); answer.Outcome != appmodel.CommandOutcomeInvalid || answer.Reason != "negative" {
		t.Fatalf("refusal %+v", answer)
	}
	var snapshot appmodel.ContextSnapshot
	s.call("app_read", record(t, appmodel.ReadRequest{Context: entry.Context, Entities: []string{}, Limit: 16}), &snapshot)
	if snapshot.Outcome != appmodel.ReadingOutcomePage || len(snapshot.Entities) != 1 || snapshot.Entities[0].Properties != `{"value":7}` {
		t.Fatalf("read %+v", snapshot)
	}
	var revealed appmodel.CommandResult
	s.call("app_reveal", record(t, appmodel.Reveal{Context: entry.Context, Entities: []string{"one"}, Style: appmodel.RevealStyleHighlight}), &revealed)
	if revealed.Outcome != appmodel.CommandOutcomeApplied {
		t.Fatalf("reveal %+v", revealed)
	}
	// ABI3: a quiet app_changes wait is answered at its deadline through the
	// core's wait handle, with no other frame or call to wake Serve.
	s.call("app_contexts", map[string]any{}, &page)
	started := time.Now()
	var quiet appmodel.ChangeBatch
	s.call("app_changes", record(t, appmodel.ChangesRequest{Context: page.Contexts[0].Context, AfterRevision: page.Contexts[0].Revision, WaitMs: 150}), &quiet)
	if waited := time.Since(started); quiet.Outcome != appmodel.ReadingOutcomePage || len(quiet.Changes) != 0 || waited < 140*time.Millisecond {
		t.Fatalf("quiet wait %+v after %v", quiet, waited)
	}
	s.close()
	if fmt.Sprint(calls) != "[item.set:apply item.set:propose item.set:apply]" {
		t.Fatalf("handler calls %v", calls)
	}
}
