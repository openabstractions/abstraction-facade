package resolution

import (
	"context"
	"slices"
	"strings"
	"time"

	wire "github.com/openabstractions/abstraction-facade/go-core/go/abstraction/facade"
	"github.com/openabstractions/abstraction-identity/listen"
)

// Client resolves through the shared transport. An endpoint is supplied by the
// runtime bootstrap; this constructor neither invents a registry nor authenticates
// a remote server. Returned references still require service-boundary checks.
type Client struct{ transport listen.FrameClient }

// NewClient preserves the original endpoint-only, unverified transport.
// Deprecated: use NewVerifiedClient, or name compatibility with NewUnverifiedClient.
func NewClient(endpoint string, timeout time.Duration) *Client {
	return NewUnverifiedClient(endpoint, timeout)
}

// NewUnverifiedClient explicitly selects endpoint-only compatibility.
func NewUnverifiedClient(endpoint string, timeout time.Duration) *Client {
	return &Client{transport: listen.FrameClient{Endpoint: endpoint, Timeout: timeout, MaxFrame: 1 << 20, Sessions: true}}
}

// NewVerifiedClient requires independent server trust evidence. It validates
// that evidence at the shared connection boundary before any resolver bytes.
// This authenticates the resolver only; returned providers need their own checks.
func NewVerifiedClient(endpoint string, timeout time.Duration, server listen.ServerExpectation) *Client {
	if server.Process != nil {
		process := *server.Process
		server.Process = &process
	}
	return &Client{transport: listen.FrameClient{Endpoint: endpoint, Timeout: timeout, MaxFrame: 1 << 20, Server: &server, Sessions: true}}
}

type contextTransport struct {
	ctx       context.Context
	transport listen.FrameClient
}

func (t contextTransport) ExchangeFrame(frame []byte) ([]byte, error) {
	return t.transport.ExchangeFrameContext(t.ctx, frame)
}

// ExchangeFrameTimed carries the caller's remaining time to a server that
// reads timeout_ms.
func (t contextTransport) ExchangeFrameTimed(frame []byte, timed func(int64) ([]byte, error)) ([]byte, error) {
	return t.transport.ExchangeFrameTimedContext(t.ctx, frame, timed)
}

func (c *Client) Resolve(ctx context.Context, request wire.ResolveRequest) (wire.ResolveResult, error) {
	result, err := wire.NewResolverClient(contextTransport{ctx, c.transport}).Resolve(request)
	if err != nil {
		return result, err
	}
	if err := ValidateResult(request, result); err != nil {
		return wire.ResolveResult{}, err
	}
	return result, nil
}

func (c *Client) ResolveOnMachine(ctx context.Context, request wire.ResolveRequest, bindingName string) (wire.ResolveResult, error) {
	result, err := wire.NewResolverClient(contextTransport{ctx, c.transport}).ResolveOnMachine(request, bindingName)
	if err != nil {
		return result, err
	}
	if err := ValidateResult(request, result); err != nil {
		return wire.ResolveResult{}, err
	}
	if bindingName != "" && result.Reference != nil && (result.Reference.Scope != wire.ScopeRemote || result.Reference.Provider != bindingName) {
		return wire.ResolveResult{}, invalidResult("named machine reference does not match selection")
	}
	return result, nil
}

// ValidateResult checks cross-field meaning as well as generated wire shape.
// A resolver cannot send a weaker reference disguised as a successful selection.
func ValidateResult(request wire.ResolveRequest, result wire.ResolveResult) error {
	if !result.Status.Known() {
		return invalidResult("unknown result status")
	}
	if result.Status != wire.ResolutionStatusResolved {
		if result.Reference != nil {
			return invalidResult("refusal contains a service reference")
		}
		return nil
	}
	ref := result.Reference
	if ref == nil {
		return invalidResult("resolved result lacks a service reference")
	}
	if !validReference(*ref) {
		return invalidResult("invalid service reference")
	}
	if ref.Capability != request.Capability || !slices.Contains(request.Contracts, ref.Contract) ||
		(request.Scope != wire.ScopeAny && ref.Scope != request.Scope) || !containsAll(ref.Guarantees, request.Guarantees) {
		return invalidResult("service reference does not satisfy the request")
	}
	return nil
}

// validReference holds the shape every registration has: named provider,
// capability, contract, transport and endpoint, local or remote scope, and
// distinct guarantees.
func validReference(r wire.ServiceReference) bool {
	return r.Provider != "" && r.Capability != "" && r.Contract != "" && r.Transport != "" && r.Endpoint != "" &&
		!strings.ContainsRune(r.Endpoint, 0) && (r.Scope == wire.ScopeLocal || r.Scope == wire.ScopeRemote) && distinct(r.Guarantees)
}

func distinct(values []string) bool {
	seen := map[string]bool{}
	for _, value := range values {
		if value == "" || seen[value] {
			return false
		}
		seen[value] = true
	}
	return true
}

func containsAll(available, required []string) bool {
	for _, value := range required {
		if !slices.Contains(available, value) {
			return false
		}
	}
	return true
}

func invalidResult(message string) error {
	return &wire.ServiceError{Code: wire.ServiceErrorCode("invalid_resolution"), Message: message}
}
