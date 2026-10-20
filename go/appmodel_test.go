package abstraction_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/openabstractions/abstraction-facade/go/abstraction/facade/appmodel"
	"github.com/openabstractions/abstraction-facade/go/appmodelcall"
)

// [FAC-M15] No tool name OA defines contains "model": the binding's tools and
// the gateway's tools sit beside oa_models_list in one agent's tool list.
func TestAppModelToolNamesAvoidModel(t *testing.T) {
	names := append(append([]string{}, appmodel.BindingTools...), appmodel.GatewayTools...)
	if len(appmodel.BindingTools) != 7 || len(appmodel.GatewayTools) != 4 {
		t.Fatalf("binding tools %v, gateway tools %v", appmodel.BindingTools, appmodel.GatewayTools)
	}
	for _, name := range names {
		if strings.Contains(strings.ToLower(name), "model") {
			t.Errorf("tool %q contains model", name)
		}
	}
}

// [FAC-M19] One rights action per command class, in the class order, each
// abstraction.facade/command.<class>.
func TestAppModelClassActions(t *testing.T) {
	classes := appmodel.CommandClassValues()
	if len(classes) != 8 || len(appmodel.CommandActions) != len(classes) {
		t.Fatalf("classes %v, actions %v", classes, appmodel.CommandActions)
	}
	for i, class := range classes {
		if want := "abstraction.facade/command." + class.String(); appmodel.CommandActions[i] != want {
			t.Errorf("action %d = %q, want %q", i, appmodel.CommandActions[i], want)
		}
	}
}

// [FAC-M29] A decoded invocation holds its arguments' original bytes, an
// encode writes them back byte for byte under appmodel.thrift's
// opaque="verbatim" (idl/LANGUAGE.md DEF-E6), and a duplicate member inside
// them is refused. The byte identity is U-2's nested opaque encoder meeting
// U-1's records; a reflowing encoder fails the first check.
func TestAppModelArgumentsAreOpaque(t *testing.T) {
	const arguments = `{"steps" : 30,  "node":"5", "x":1.50}`
	doc := `{
  "invocation": {
    "context": {
      "instance": "i1",
      "context": "w1",
      "epoch": "e1"
    },
    "arguments": ` + arguments + `,
    "mode": "apply",
    "expected_revision": "r7",
    "idempotency_key": "k1"
  }
}
`
	env, err := appmodel.Decode([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	if env.Invocation == nil || env.Invocation.Arguments != arguments {
		t.Fatalf("arguments not kept: %+v", env.Invocation)
	}
	encoded := string(appmodel.Encode(env))
	if !strings.Contains(encoded, `"arguments": `+arguments+",\n") {
		t.Fatalf("encoded arguments are not the decoded bytes:\n%s", encoded)
	}
	again, err := appmodel.Decode([]byte(encoded))
	if err != nil || again.Invocation == nil || again.Invocation.Arguments != arguments {
		t.Fatalf("re-decoded arguments changed: %+v, %v", again, err)
	}
	duplicate := strings.Replace(doc, arguments, `{"steps": 20, "steps": 30}`, 1)
	_, err = appmodel.Decode([]byte(duplicate))
	var refusal *appmodel.Refusal
	if !errors.As(err, &refusal) || refusal.Word != "duplicate_key" {
		t.Fatalf("duplicate member: got %v, want duplicate_key", err)
	}
}

// [FAC-M33] An envelope holds exactly one member. The definition language has
// no union; members = "one" has the generated document decoders (Decode and
// DecodeEnvelope) refuse an empty document and a document with two members
// with member_count at byte 0. DecodeEnvelopeAt, which reads an envelope
// inside another record, leaves the count to its caller.
func TestAppModelEnvelopeHoldsOneMember(t *testing.T) {
	const job = `"job": {"instance": "i1", "job": "j1"}`
	const reveal = `"reveal": {"context": {"instance": "i1", "context": "w1", "epoch": "e1"}, "entities": ["9"], "style": "frame"}`
	for name, doc := range map[string]string{
		"no member":   "{}\n",
		"two members": "{" + reveal + ", " + job + "}\n",
	} {
		for decoder, decode := range map[string]func([]byte) (*appmodel.Envelope, error){"Decode": appmodel.Decode, "DecodeEnvelope": appmodel.DecodeEnvelope} {
			_, err := decode([]byte(doc))
			var refusal *appmodel.Refusal
			if !errors.As(err, &refusal) || refusal.Word != "member_count" || refusal.Offset != 0 {
				t.Errorf("%s %s: got %v, want %s at byte 0", decoder, name, err, "member_count")
			}
		}
		var fromJSON appmodel.Envelope
		err := appmodel.FromJSON([]byte(doc), &fromJSON)
		var refusal *appmodel.Refusal
		if !errors.As(err, &refusal) || refusal.Word != "member_count" || refusal.Offset != 0 {
			t.Errorf("FromJSON %s: got %v, want %s at byte 0", name, err, "member_count")
		}
		if _, _, err := appmodel.DecodeEnvelopeAt([]byte(doc), 0, 1000); err != nil {
			t.Errorf("DecodeEnvelopeAt %s: %v", name, err)
		}
	}
	if env, err := appmodel.DecodeEnvelope([]byte("{" + job + "}")); err != nil || env.Job == nil {
		t.Fatalf("DecodeEnvelope one member: %+v, %v", env, err)
	}
	var one appmodel.Envelope
	if err := appmodel.FromJSON([]byte("{"+job+"}"), &one); err != nil || one.Job == nil {
		t.Fatalf("FromJSON one member: %+v, %v", one, err)
	}
	env, err := appmodel.Decode([]byte("{" + job + "}\n"))
	if err != nil || env.Job == nil || env.Job.Instance != "i1" {
		t.Fatalf("one member: %+v, %v", env, err)
	}
}

// [FAC-M24] with [FAC-M17]: a call naming a command the kept manifest does not
// declare leaves a record with no class, and a call naming no context (here
// app_describe) leaves one with no context. Both encode and read back.
func TestAppModelCallRecordForAnUndeclaredCommand(t *testing.T) {
	read := appmodel.CommandClassRead
	records := map[string]*appmodel.CallRecord{
		"undeclared command": {
			Subject: "gateway", ClientLabel: "OpenCode 1.0", Application: "comfyui", Instance: "i1",
			Context: &appmodel.ContextRef{Instance: "i1", Context: "w1", Epoch: "e1"},
			Command: "node.purge", Outcome: "forbidden", IdempotencyKey: "k1",
			ArgumentsDigest: "sha256:00", ResultDigest: "sha256:01",
		},
		"no context": {
			Subject: "gateway", ClientLabel: "OpenCode 1.0", Application: "comfyui", Instance: "i1",
			Command: "app_describe", Class: &read, Outcome: "page",
			ArgumentsDigest: "sha256:02", ResultDigest: "sha256:03",
		},
	}
	for name, record := range records {
		encoded := appmodel.Encode(&appmodel.Envelope{Record: record})
		back, err := appmodel.Decode(encoded)
		if err != nil {
			t.Fatalf("%s: %v\n%s", name, err, encoded)
		}
		if (record.Class == nil) != (back.Record.Class == nil) || (record.Context == nil) != (back.Record.Context == nil) {
			t.Errorf("%s: read back %+v", name, back.Record)
		}
	}
	if encoded := string(appmodel.Encode(&appmodel.Envelope{Record: records["undeclared command"]})); strings.Contains(encoded, `"class"`) {
		t.Errorf("an undeclared command's record names a class:\n%s", encoded)
	}
}

// refusalOf returns the codec refusal err carries, or fails.
func refusalOf(t *testing.T, name string, err error) *appmodel.Refusal {
	t.Helper()
	var refusal *appmodel.Refusal
	if !errors.As(err, &refusal) {
		t.Fatalf("%s: got %v, want a codec refusal", name, err)
	}
	return refusal
}

// [FAC-M32] with [FAC-M29]: a command call's arguments is the command's
// input_schema object, kept as its original bytes, and the gateway builds the
// Invocation the application's tool takes from it, the context it read and the
// key. The scenario's call carries only the command's inputs.
func TestAppModelGatewayCallArgumentsAreTheCommandsInputs(t *testing.T) {
	const inner = `{"node": "5", "value": 30}`
	call, err := appmodel.DecodeGatewayCall([]byte(`{"application": "comfyui", "instance": "i1", "tool": "node.set_widget", "arguments": ` + inner + `, "idempotency_key": "k1"}`))
	if err != nil {
		t.Fatal(err)
	}
	if call.Arguments != inner || call.Mode != nil || call.IdempotencyKey != "k1" || call.Context != "" {
		t.Fatalf("GatewayCall: %+v", call)
	}
	entry, ok := appmodelcall.Context([]appmodel.ContextEntry{{Context: appmodel.ContextRef{Instance: "i1", Context: "w1", Epoch: "e1"}, Revision: "r7"}}, call.Context)
	if !ok {
		t.Fatal("no current context")
	}
	built := appmodelcall.Build(call, appmodelcall.Mode(call, appmodel.CommandClassEdit), entry, call.IdempotencyKey)
	sent, err := appmodelcall.Encode(call, built)
	if err != nil {
		t.Fatal(err)
	}
	invocation, err := appmodel.DecodeInvocation([]byte(sent.Arguments))
	if err != nil {
		t.Fatal(err)
	}
	if invocation.Context.Instance != call.Instance || invocation.Mode != appmodel.InvokeModeApply ||
		invocation.ExpectedRevision != "r7" || invocation.IdempotencyKey != "k1" || invocation.Arguments != inner {
		t.Fatalf("built invocation %+v", invocation)
	}
	if sent.Tool != call.Tool || sent.Mode != nil || sent.IdempotencyKey != "" {
		t.Fatalf("sent call carries command-only members: %+v", sent)
	}
	const arguments = `{"context": {"instance": "i1", "context": "w1", "epoch": "e1"},
"arguments": ` + inner + `, "mode": "apply",
"expected_revision": "r7", "idempotency_key": "k1"}`

	// The command is the tool's name: an Invocation that also names one is
	// refused with unknown_field, the word the gateway answers as reason. The
	// codec places the offset at the member's value.
	named := strings.Replace(arguments, `"arguments":`, `"command": "node.set_widget", "arguments":`, 1)
	_, err = appmodel.DecodeInvocation([]byte(named))
	want := strings.Index(named, `"node.set_widget"`)
	if refusal := refusalOf(t, "command member", err); refusal.Word != "unknown_field" || refusal.Offset != want {
		t.Errorf("command member: got %s at %d, want unknown_field at %d", refusal.Word, refusal.Offset, want)
	}
}

// [FAC-M29] The refusal word and offset are the codec's (idl/LANGUAGE.md "The
// refusal vocabulary", pinned by idl/test/corpus). A repeated JSON member
// inside an opaque value is duplicate_key, offset after the second key; a
// repeated member of a record is duplicate_field, offset at its value; the
// gateway's first decode counts in GatewayCall's bytes; a missing member
// (structure) is reported after the record's closing brace and before trailing
// bytes (document); and an empty idempotency_key passes the codec, the
// application judging it.
func TestAppModelRefusalWordsAndOffsets(t *testing.T) {
	const ref = `{"context": {"instance": "i1", "context": "w1", "epoch": "e1"}, `
	gateway := `{"application": "comfyui", "instance": "i1", "tool": "node.set_widget", "arguments": {"arguments": {"steps": 20, "steps": 30}}}`
	cases := []struct {
		name, doc, word string
		offset          int
		gateway         bool
	}{
		{"repeated opaque member in a GatewayCall", gateway, "duplicate_key", strings.LastIndex(gateway, `"steps"`) + len(`"steps"`), true},
		{"repeated record member", ref + `"arguments": {}, "mode": "apply", "mode": "propose", "expected_revision": "r7", "idempotency_key": "k1"}`,
			"duplicate_field", len(ref + `"arguments": {}, "mode": "apply", "mode": `), false},
		{"missing member before trailing bytes", ref + `"arguments": {}, "mode": "apply", "expected_revision": "r7"} x`,
			"missing_field", len(ref + `"arguments": {}, "mode": "apply", "expected_revision": "r7"}`), false},
	}
	for _, c := range cases {
		var err error
		if c.gateway {
			_, err = appmodel.DecodeGatewayCall([]byte(c.doc))
		} else {
			_, err = appmodel.DecodeInvocation([]byte(c.doc))
		}
		if refusal := refusalOf(t, c.name, err); refusal.Word != c.word || refusal.Offset != c.offset {
			t.Errorf("%s: got %s at %d, want %s at %d", c.name, refusal.Word, refusal.Offset, c.word, c.offset)
		}
	}
	empty, err := appmodel.DecodeInvocation([]byte(ref + `"arguments": {}, "mode": "apply", "expected_revision": "", "idempotency_key": ""}`))
	if err != nil || empty.IdempotencyKey != "" {
		t.Fatalf("empty key: %+v, %v", empty, err)
	}
}

// [FAC-M1] with [FAC-M22]: the version is an instance's, so one application
// lists an instance serving appmodel@1 beside one serving a foreign version.
func TestAppModelListingCarriesTheVersionPerInstance(t *testing.T) {
	listing := &appmodel.ApplicationListing{Outcome: appmodel.ReadingOutcomePage, Applications: []appmodel.ListedApplication{{
		Application: "comfyui", Title: "ComfyUI", Instances: []appmodel.ListedInstance{
			{Instance: "i1", Interface: "abstraction.facade/appmodel@1", Contexts: []appmodel.ContextEntry{{
				Context: appmodel.ContextRef{Instance: "i1", Context: "w1", Epoch: "e1"}, Title: "w1", Revision: "r7"}}},
			{Instance: "i2", Contexts: []appmodel.ContextEntry{}, Reason: "version:appmodel@2"},
		},
	}}}
	back, err := appmodel.Decode(appmodel.Encode(&appmodel.Envelope{Applications: listing}))
	if err != nil {
		t.Fatal(err)
	}
	instances := back.Applications.Applications[0].Instances
	if len(instances) != 2 || instances[0].Interface == "" || instances[1].Interface != "" || instances[1].Reason != "version:appmodel@2" {
		t.Fatalf("instances read back as %+v", instances)
	}
}

// [FAC-M11] A read answers refused for a person's no, and the gateway's
// boundary refusals travel as CommandOutcome forbidden only.
func TestAppModelReadingOutcomes(t *testing.T) {
	words := map[string]bool{}
	for _, outcome := range appmodel.ReadingOutcomeValues() {
		words[outcome.String()] = true
	}
	if !words["refused"] || words["forbidden"] || words["unknown"] || len(words) != 11 {
		t.Fatalf("reading outcomes %v", words)
	}
}
