// Package appmodelcall builds the Invocation the gateway sends for one
// oa_applications_command_call of a declared command (FAC-M32). The caller
// passes the command's input_schema object and, optionally, the mode, the
// context, the expected revision, the idempotency key and a proposal; the
// gateway supplies the rest from the instance's own app_contexts answer. The
// application's side is unchanged: it receives the Invocation it always took
// (FAC-M9, FAC-M10).
package appmodelcall

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"

	"github.com/openabstractions/abstraction-facade/go/abstraction/facade/appmodel"
	"github.com/openabstractions/abstraction-facade/go/internal/applicationschema"
)

// MaxArguments is the largest arguments value an Invocation carries, in bytes
// of its original JSON span (Invocation doc).
const MaxArguments = 65536

// Mode is the mode a command call runs in: propose when the caller asks for
// it or the command's class is propose, and apply otherwise.
func Mode(call *appmodel.GatewayCall, class appmodel.CommandClass) appmodel.InvokeMode {
	if class == appmodel.CommandClassPropose || (call.Mode != nil && *call.Mode == appmodel.InvokeModePropose) {
		return appmodel.InvokeModePropose
	}
	return appmodel.InvokeModeApply
}

// BindingMember names the first command-only member a call of a binding tool
// carries, or is empty. A binding tool's own record holds its key, context and
// revision.
func BindingMember(call *appmodel.GatewayCall) string {
	switch {
	case call.Mode != nil:
		return "mode"
	case call.ExpectedRevision != "":
		return "expected_revision"
	case call.IdempotencyKey != "":
		return "idempotency_key"
	case call.Context != "":
		return "context"
	case call.Proposal != "":
		return "proposal"
	}
	return ""
}

// Arguments checks that a command call's arguments is a JSON object within
// MaxArguments, and the empty object when the call applies a proposal. It
// answers the refusal reason, or empty.
func Arguments(call *appmodel.GatewayCall) string {
	if len(call.Arguments) > MaxArguments {
		return Reason("", "bound")
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal([]byte(call.Arguments), &fields) != nil || fields == nil {
		return Reason("", "type")
	}
	if call.Proposal != "" && len(fields) != 0 {
		return Reason("", "bound")
	}
	return ""
}

// Check validates a command call's arguments against the command's
// input_schema. It answers the refusal reason field:<path>:<kind>, or empty
// when the arguments conform or the call applies a proposal, whose arguments
// are the proposal's own. A schema the gateway cannot read answers
// field:$:type; a served description's schemas were checked when it was kept.
func Check(inputSchema string, call *appmodel.GatewayCall) string {
	if reason := Arguments(call); reason != "" || call.Proposal != "" {
		return reason
	}
	schema, err := applicationschema.Parse(inputSchema)
	if err != nil {
		return Reason("", "type")
	}
	value, err := applicationschema.JSON(string(call.Arguments))
	if err != nil {
		return Reason("", "type")
	}
	if path, kind := applicationschema.Mismatch(schema, value); kind != "" {
		return Reason(path, kind)
	}
	return ""
}

// Reason spells one field refusal: field:<path>:<kind>, the path of the value
// itself being $.
func Reason(path, kind string) string {
	if path == "" {
		path = "$"
	}
	return "field:" + path + ":" + kind
}

// Context selects the context a call names from an app_contexts page, or the
// instance's current context, the first the page lists, when the call names
// none.
func Context(entries []appmodel.ContextEntry, name string) (appmodel.ContextEntry, bool) {
	for _, entry := range entries {
		if name == "" || entry.Context.Context == name {
			return entry, true
		}
	}
	return appmodel.ContextEntry{}, false
}

// NewKey generates an idempotency key for a call that supplied none: 32
// lowercase hex digits of fresh randomness. A key never derives from the
// arguments, so two identical calls are two calls.
func NewKey() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// Build returns the Invocation for a command call in the selected context. The
// expected revision is the caller's, or the context's current revision; key is
// the caller's or one NewKey generated.
func Build(call *appmodel.GatewayCall, mode appmodel.InvokeMode, entry appmodel.ContextEntry, key string) appmodel.Invocation {
	revision := call.ExpectedRevision
	if revision == "" {
		revision = entry.Revision
	}
	return appmodel.Invocation{Context: entry.Context, Arguments: call.Arguments, Mode: mode, ExpectedRevision: revision, IdempotencyKey: key, Proposal: call.Proposal}
}

// Encode returns the GatewayCall the gateway sends to the application's own
// tool: the same application, instance and tool with the Invocation as its
// arguments and no command-only members.
func Encode(call *appmodel.GatewayCall, invocation appmodel.Invocation) (appmodel.GatewayCall, error) {
	raw, err := appmodel.ToJSON(&invocation)
	if err != nil {
		return appmodel.GatewayCall{}, err
	}
	return appmodel.GatewayCall{Application: call.Application, Instance: call.Instance, Tool: call.Tool, Arguments: appmodel.Raw(raw)}, nil
}
