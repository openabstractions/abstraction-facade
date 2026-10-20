package appmodelcall

import (
	"strings"
	"testing"

	"github.com/openabstractions/abstraction-facade/go/abstraction/facade/appmodel"
)

// [FAC-M32] The scenario: workflow.list {"search":"z image"} passes its
// input_schema, and {} for workflow.run names its missing field.
func TestCheckNamesTheField(t *testing.T) {
	const list = `{"type":"object","properties":{"search":{"type":"string"},"source":{"type":"string","enum":["saved","template"]}},"additionalProperties":false}`
	const run = `{"type":"object","properties":{"workflow":{"type":"string"},"inputs":{"type":"object","properties":{"steps":{"type":"integer","minimum":1}},"additionalProperties":{"type":"string"}},"tags":{"type":"array","items":{"type":"string"},"maxItems":2}},"required":["workflow"],"additionalProperties":false}`
	for _, c := range []struct{ schema, arguments, want string }{
		{list, `{"search":"z image"}`, ""},
		{list, `{}`, ""},
		{run, `{}`, "field:workflow:missing"},
		{run, `{"workflow":"w","extra":1}`, "field:extra:unknown"},
		{run, `{"workflow":1}`, "field:workflow:type"},
		{list, `{"source":"web"}`, "field:source:bound"},
		{run, `{"workflow":"w","inputs":{"steps":0}}`, "field:inputs.steps:bound"},
		{run, `{"workflow":"w","inputs":{"seed":3}}`, "field:inputs.seed:type"},
		{run, `{"workflow":"w","tags":["a",2]}`, "field:tags[1]:type"},
		{run, `{"workflow":"w","tags":["a","b","c"]}`, "field:tags:bound"},
		// Required members are named before the members present.
		{run, `{"extra":1}`, "field:workflow:missing"},
		// Members are judged in code-point order.
		{run, `{"workflow":"w","b":1,"a":1}`, "field:a:unknown"},
		{list, `[]`, "field:$:type"},
		{list, `{"search":"` + strings.Repeat("x", MaxArguments) + `"}`, "field:$:bound"},
	} {
		call := &appmodel.GatewayCall{Tool: "workflow.run", Arguments: appmodel.Raw(c.arguments)}
		if got := Check(c.schema, call); got != c.want {
			t.Errorf("%.60s: got %q, want %q", c.arguments, got, c.want)
		}
	}
	// Applying a proposal carries the empty object and is checked as the
	// proposal's own arguments.
	if got := Check(run, &appmodel.GatewayCall{Arguments: `{}`, Proposal: "p1"}); got != "" {
		t.Errorf("proposal: %q", got)
	}
	if got := Check(run, &appmodel.GatewayCall{Arguments: `{"workflow":"w"}`, Proposal: "p1"}); got != "field:$:bound" {
		t.Errorf("proposal with arguments: %q", got)
	}
}

// [FAC-M32] The defaults: the first context when none is named, its revision
// unless the caller passed one, the caller's key, and propose for a propose
// class or when asked.
func TestBuildDefaults(t *testing.T) {
	entries := []appmodel.ContextEntry{
		{Context: appmodel.ContextRef{Instance: "i", Context: "current", Epoch: "e1"}, Revision: "r1"},
		{Context: appmodel.ContextRef{Instance: "i", Context: "other", Epoch: "e2"}, Revision: "r2"},
	}
	if e, ok := Context(entries, ""); !ok || e.Context.Context != "current" {
		t.Fatalf("default context %+v", e)
	}
	if e, ok := Context(entries, "other"); !ok || e.Context.Epoch != "e2" {
		t.Fatalf("named context %+v", e)
	}
	if _, ok := Context(entries, "gone"); ok {
		t.Fatal("unknown context selected")
	}
	if _, ok := Context(nil, ""); ok {
		t.Fatal("context selected from an empty page")
	}
	call := &appmodel.GatewayCall{Tool: "node.set", Arguments: `{"a":1}`}
	inv := Build(call, Mode(call, appmodel.CommandClassEdit), entries[0], "k")
	if inv.Mode != appmodel.InvokeModeApply || inv.ExpectedRevision != "r1" || inv.IdempotencyKey != "k" || inv.Arguments != `{"a":1}` || inv.Context != entries[0].Context {
		t.Fatalf("built %+v", inv)
	}
	call.ExpectedRevision = "r0"
	if inv = Build(call, appmodel.InvokeModeApply, entries[0], "k"); inv.ExpectedRevision != "r0" {
		t.Fatalf("caller's revision replaced: %+v", inv)
	}
	apply, propose := appmodel.InvokeModeApply, appmodel.InvokeModePropose
	for _, c := range []struct {
		mode  *appmodel.InvokeMode
		class appmodel.CommandClass
		want  appmodel.InvokeMode
	}{
		{nil, appmodel.CommandClassCommit, apply},
		{nil, appmodel.CommandClassPropose, propose},
		{&apply, appmodel.CommandClassPropose, propose},
		{&propose, appmodel.CommandClassEdit, propose},
	} {
		if got := Mode(&appmodel.GatewayCall{Mode: c.mode}, c.class); got != c.want {
			t.Errorf("mode %v class %s: got %s", c.mode, c.class, got)
		}
	}
}

// [FAC-M32] Generated keys are fresh: two identical calls are two calls.
func TestNewKeyIsFresh(t *testing.T) {
	a, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	b, err := NewKey()
	if err != nil || a == b || len(a) != 32 {
		t.Fatalf("%q %q %v", a, b, err)
	}
}

// [FAC-M32] A binding tool's call carries no command-only member.
func TestBindingMember(t *testing.T) {
	mode := appmodel.InvokeModeApply
	for want, call := range map[string]appmodel.GatewayCall{
		"":                  {},
		"mode":              {Mode: &mode},
		"expected_revision": {ExpectedRevision: "r"},
		"idempotency_key":   {IdempotencyKey: "k"},
		"context":           {Context: "c"},
		"proposal":          {Proposal: "p"},
	} {
		if got := BindingMember(&call); got != want {
			t.Errorf("got %q want %q", got, want)
		}
	}
}
