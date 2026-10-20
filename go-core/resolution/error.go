package resolution

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/openabstractions/abstraction-facade/go-core/bootstrap"
	wire "github.com/openabstractions/abstraction-facade/go-core/go/abstraction/facade"
)

// ErrorStatus says why a resolve call produced no usable service: one of the
// client-side statuses below, or the resolver's own refusal word.
type ErrorStatus string

const (
	// RuntimeUnavailable: no runtime could be selected or reached. The
	// selection or transport failure is the Error's cause. On a platform the
	// runtime declares unsupported, Platform names it.
	RuntimeUnavailable ErrorStatus = "runtime_unavailable"
	// InvalidResolution: the resolver answered, and its answer failed validation.
	InvalidResolution ErrorStatus = "invalid_resolution"
	// UnsupportedTransport: the resolver selected a reference whose scope or
	// transport this binding cannot use. Scope and Transport name it.
	UnsupportedTransport ErrorStatus = "unsupported_transport"
)

// Error is a resolve call that produced no usable service. It is distinct from
// the resolver's unavailable refusal, which means a reachable runtime serves
// no matching registration. The caller's own cancellation, and a context
// already done when resolution starts, are returned as the context error
// instead.
type Error struct {
	Status     ErrorStatus
	Capability string
	Contract   string
	// LookedFor names what resolution tried: "the installed runtime", "the
	// installed runtime at <endpoint>" or "the explicit endpoint <endpoint>".
	LookedFor string
	// Scope and Transport are the selected reference's, for UnsupportedTransport.
	Scope     wire.Scope
	Transport string
	// Platform names a platform the runtime declares unsupported, for
	// RuntimeUnavailable: "android" or "macos". Empty otherwise.
	Platform string
	// Err is the selection or transport failure for RuntimeUnavailable, and
	// the validation failure for InvalidResolution.
	Err error
}

func (e *Error) Error() string {
	message := "service resolution: " + string(e.Status)
	if e.Contract != "" {
		message += fmt.Sprintf(": %s (capability %s) at %s", e.Contract, e.Capability, e.LookedFor)
	}
	if e.Status == UnsupportedTransport {
		message += fmt.Sprintf(": %s reference over %s", e.Scope, e.Transport)
	}
	if e.Platform != "" {
		return message + ": no supported OpenAbstractions runtime exists for " + e.Platform
	}
	if e.Err != nil {
		message += ": " + e.Err.Error()
	}
	if remedy := e.Remedy(); remedy != "" {
		message += ". " + remedy
	}
	return message
}

// Remedy says in plain words what failed and what the developer or the person
// can do about it. Error appends it. It is empty when nothing can be done, as on
// a platform with no runtime. The resolver's refusal carries only its status,
// so the text names what the client knows: the capability, the contract the
// app asked for and where resolution looked.
func (e *Error) Remedy() string {
	capability := e.Capability
	if capability == "" {
		capability = "this capability"
	}
	contract := e.Contract
	if contract == "" {
		contract = "the requested contract"
	}
	switch e.Status {
	case RuntimeUnavailable:
		if e.Platform != "" {
			return ""
		}
		switch {
		case errors.Is(e.Err, bootstrap.ErrNoTrustedInstallation):
			return "OpenAbstractions is not installed for this user. Install it, then retry."
		case errors.Is(e.Err, bootstrap.ErrAmbiguousInstallation):
			return "OpenAbstractions is installed more than once on this computer. Remove one copy, or set ABSTRACTION_RUNTIME_ENDPOINT to the runtime to use."
		case errors.Is(e.Err, bootstrap.ErrNoDevelopmentRuntime):
			return "Pass the runtime's endpoint, or set ABSTRACTION_RUNTIME_ENDPOINT."
		case strings.HasPrefix(e.LookedFor, "the explicit endpoint "):
			return "No runtime answered at that endpoint. Start the runtime that serves it, or resolve through the installed runtime."
		}
		return "The OpenAbstractions runtime did not answer. Start it with `openabstractions start`, or install it if it is missing, then retry."
	case UpgradeInProgress:
		return "An OpenAbstractions upgrade is replacing the runtime. Retry when the upgrade finishes."
	case InvalidResolution:
		return "The runtime's answer does not fit this SDK. Update the app's OpenAbstractions SDK and the runtime to the same release."
	case UnsupportedTransport:
		return fmt.Sprintf("This SDK reaches local services only. Ask for local scope for %s, or use an SDK that reaches %s services.", capability, e.Scope)
	}
	status, ok := e.Refusal()
	if !ok {
		return ""
	}
	switch status {
	case wire.ResolutionStatusUnavailable:
		return fmt.Sprintf("The runtime has no provider registered for %s. Install or enable the app or engine that provides it; `openabstractions provider list` shows what is registered.", capability)
	case wire.ResolutionStatusForbidden:
		return fmt.Sprintf("The runtime serves %s only to programs of the user account it runs for, and this program is not one of them. Run the app under that account.", capability)
	case wire.ResolutionStatusIncompatible:
		return fmt.Sprintf("The runtime serves %s in another version than %s. `openabstractions provider list` shows the versions it serves; update the app or OpenAbstractions so they share one.", capability, contract)
	case wire.ResolutionStatusUnmetRequirements:
		return fmt.Sprintf("No provider of %s meets the guarantees or scope the app required. Relax the requirements, or install a provider that meets them.", contract)
	case wire.ResolutionStatusNotReady:
		return fmt.Sprintf("The provider of %s is starting or stopped. Retry in a moment; `openabstractions provider list` shows why it is not ready.", contract)
	case wire.ResolutionStatusInvalidRequest:
		return "The resolve request was malformed. Name one capability, distinct contracts and guarantees, and a scope of any, local or remote."
	}
	return ""
}

func (e *Error) Unwrap() error { return e.Err }

// Refusal returns the resolver's refusal when Status is one.
func (e *Error) Refusal() (wire.ResolutionStatus, bool) {
	status, ok := wire.ParseResolutionStatus(string(e.Status))
	return status, ok && status != wire.ResolutionStatusResolved
}

// Unreachable reports a failure of selection or of the resolver exchange as
// RuntimeUnavailable. The caller's cancellation stays the context error, and a
// resolver that answered with ServiceError, DispatchError or Refusal keeps that
// error; an invalid_resolution ServiceError becomes InvalidResolution.
func Unreachable(caller context.Context, err error, capability, contract, lookedFor string) error {
	if err == nil {
		return nil
	}
	if errors.Is(caller.Err(), context.Canceled) {
		return err
	}
	var service *wire.ServiceError
	if errors.As(err, &service) {
		if service.Code == "invalid_resolution" {
			return &Error{Status: InvalidResolution, Capability: capability, Contract: contract, LookedFor: lookedFor, Err: err}
		}
		return err
	}
	var dispatch wire.DispatchError
	var refusal *wire.Refusal
	if errors.As(err, &dispatch) || errors.As(err, &refusal) {
		return err
	}
	failure := &Error{Status: RuntimeUnavailable, Capability: capability, Contract: contract, LookedFor: lookedFor, Err: err}
	var platform *bootstrap.UnsupportedPlatformError
	if errors.As(err, &platform) {
		failure.Platform = platform.Platform
	}
	return failure
}
