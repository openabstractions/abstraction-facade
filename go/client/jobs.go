package client

import (
	"context"
	"errors"
	"io"
	"slices"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/openabstractions/abstraction-facade/go-core/resolution"
	wire "github.com/openabstractions/abstraction-facade/go/abstraction/facade"
	"github.com/openabstractions/abstraction-identity/listen"
	api "github.com/openabstractions/abstraction-job/go/abstraction/job/acceptance"
)

// JobsOptions preserves binding guarantees and the acceptance logical owner.
// ExpectedOwner is the persisted logical owner, not the resolver provider ID.
// Zero Timeout supplies a fresh five-second maximum for each call.
type JobsOptions struct {
	RequiredGuarantees []string
	ExpectedOwner      string
	Timeout            time.Duration
}
type jobExchanger interface {
	ExchangeFrameContext(context.Context, []byte) ([]byte, error)
}

// JobsClient calls one fixed service. Each method accepts a fresh waiting context.
// Transport failure leaves acceptance unresolved; reconcile explicitly using the
// original identity and owner. A canceled wait never cancels accepted work.
// JobsClient supports concurrent calls and must not be copied after use.
type JobsClient struct {
	endpoint  string
	provider  string
	contract  string
	transport jobExchanger
	required  []string
	mu        sync.Mutex
	owner     string
	// resultRetentionMs is the last history window's declared result retention.
	resultRetentionMs int64
}

// JobsBinding is the persistable selection of a resolved job binding. Save it
// with the request identity before Submit, and restore it with RestoreJobs.
type JobsBinding struct {
	Provider           string   `json:"provider"`
	Contract           string   `json:"contract"`
	Endpoint           string   `json:"endpoint"`
	LogicalOwner       string   `json:"logical_owner"`
	RequiredGuarantees []string `json:"required_guarantees,omitempty"`
	// ResultRetentionMs is the provider's declared result retention from its
	// last history window [JOB-A11]; zero declares none. RestoreJobs reads it again.
	ResultRetentionMs int64 `json:"result_retention_ms,omitempty"`
}

// Binding returns this client's selection and pinned logical owner. The owner
// is empty until a history window or valid receipt pins it; Contract is empty
// for clients built with NewJobs rather than resolution or restoration.
func (c *JobsClient) Binding() JobsBinding {
	c.mu.Lock()
	defer c.mu.Unlock()
	return JobsBinding{Provider: c.provider, Contract: c.contract, Endpoint: c.endpoint, LogicalOwner: c.owner, RequiredGuarantees: slices.Clone(c.required), ResultRetentionMs: c.resultRetentionMs}
}

// RestoreJobs rebinds a saved job selection without asking the resolver again
// and without resubmitting. The saved endpoint is authenticated as resolved
// discovery would authenticate it: the Machine's installation expectation
// (Discover or NewVerified), or its WithProviderTrust policy, applies to the
// saved reference. A NewUnverified Machine restores endpoint-only compatibility
// by explicit choice. RestoreJobs obtains one history window, which proves the
// server identity at connection and refuses a different logical owner.
func (m *Machine) RestoreJobs(ctx context.Context, saved JobsBinding) (*JobsClient, error) {
	if saved.Endpoint == "" || saved.LogicalOwner == "" || (saved.Contract != JobAcceptanceContract && saved.Contract != JobOperationsContract) {
		return nil, jobError("invalid_binding", "saved endpoint, logical owner and job contract required")
	}
	ref := wire.ServiceReference{Provider: saved.Provider, Capability: "abstraction.job", Contract: saved.Contract, Guarantees: slices.Clone(saved.RequiredGuarantees), Scope: wire.ScopeLocal, Transport: resolution.LocalTransport, Endpoint: saved.Endpoint}
	binding, err := m.core().RestoreBinding(ctx, ref)
	if err != nil {
		return nil, err
	}
	transport := binding.Transport()
	c, err := NewJobsWithTransport(transport, JobsOptions{RequiredGuarantees: saved.RequiredGuarantees, ExpectedOwner: saved.LogicalOwner})
	if err != nil {
		return nil, err
	}
	c.provider, c.contract = saved.Provider, saved.Contract
	if _, err := c.GetHistoryWindow(ctx); err != nil {
		return nil, err
	}
	return c, nil
}

// resolvedJobs is the client ResolveJobAcceptance and ResolveJobOperations
// return (idl/sdk_names.tsv): every receipt must carry the guarantees the
// caller resolved with, and the binding keeps its provider for restart.
func resolvedJobs(b Binding, need Requirements) (*JobsClient, error) {
	c, err := NewJobsWithTransport(b.Transport(), JobsOptions{RequiredGuarantees: need.Guarantees})
	if err != nil {
		return nil, err
	}
	c.provider, c.contract = b.Reference().Provider, b.Reference().Contract
	return c, nil
}

// NewJobs restores endpoint-only compatibility and a persisted logical owner.
// Use NewJobsWithTransport to retain independent server trust on restoration.
// Persist endpoint, identity, owner and requirements before Submit. An empty
// ExpectedOwner is pinned by history or the first valid acceptance receipt.
func NewJobs(endpoint string, options JobsOptions) (*JobsClient, error) {
	return NewJobsWithTransport(listen.FrameClient{Endpoint: endpoint}, options)
}

// NewJobsWithTransport retains independently configured server trust and limits.
func NewJobsWithTransport(transport listen.FrameClient, options JobsOptions) (*JobsClient, error) {
	if transport.Endpoint == "" || options.Timeout < 0 || transport.Timeout < 0 {
		return nil, jobError("invalid_submission", "endpoint and nonnegative timeout required")
	}
	for i, g := range options.RequiredGuarantees {
		if g == "" || slices.Contains(options.RequiredGuarantees[:i], g) {
			return nil, jobError("invalid_submission", "empty or duplicate required guarantee")
		}
	}
	if transport.Timeout == 0 {
		transport.Timeout = options.Timeout
	}
	return &JobsClient{endpoint: transport.Endpoint, transport: transport.WithDefaults(0, 2<<20), required: slices.Clone(options.RequiredGuarantees), owner: options.ExpectedOwner}, nil
}

// Endpoint returns this binding's fixed endpoint for explicit restart recovery.
// Persist it with the owner, identity and complete operation requirements.
func (c *JobsClient) Endpoint() string { return c.endpoint }

type jobCall struct {
	ctx       context.Context
	transport jobExchanger
}

func (c jobCall) ExchangeFrame(frame []byte) ([]byte, error) {
	if err := c.ctx.Err(); err != nil {
		return nil, err
	}
	return c.transport.ExchangeFrameContext(c.ctx, frame)
}

// ExchangeFrameTimed carries the caller's remaining time to a server
// that reads timeout_ms, when the transport can.
func (c jobCall) ExchangeFrameTimed(frame []byte, timed func(int64) ([]byte, error)) ([]byte, error) {
	ctx := c.ctx
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if t, ok := c.transport.(interface {
		ExchangeFrameTimedContext(context.Context, []byte, func(int64) ([]byte, error)) ([]byte, error)
	}); ok {
		return t.ExchangeFrameTimedContext(ctx, frame, timed)
	}
	return c.transport.ExchangeFrameContext(ctx, frame)
}

func (c *JobsClient) wire(ctx context.Context) *api.RecoverableAcceptanceClient {
	return api.NewRecoverableAcceptanceClient(jobCall{ctx, c.resultTransport()})
}
func jobError(code api.ServiceErrorCode, message string) error {
	return &api.ServiceError{Code: code, Message: message}
}

// unknownMethod reports a provider that does not serve a method, as one older
// than SubmitWithExtensions does (abstraction-job JOB-A20).
func unknownMethod(err error) bool {
	var service *api.ServiceError
	return errors.As(err, &service) && service.Code == api.ServiceErrorCodeUnknownMethod
}
func jobIdentity(id api.RequestIdentity) error {
	if id.Key == "" || id.HistoryEpoch == "" || id.Attempt < 0 {
		return jobError("invalid_submission", "explicit key, history epoch and nonnegative attempt required")
	}
	return nil
}
func (c *JobsClient) bindOwner(owner string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if owner == "" || c.owner != "" && c.owner != owner {
		return jobError("invalid_acceptance", "logical owner changed or absent")
	}
	c.owner = owner
	return nil
}
func (c *JobsClient) GetHistoryWindow(ctx context.Context) (api.HistoryWindow, error) {
	result, err := c.wire(ctx).GetHistoryWindow()
	if err != nil {
		return api.HistoryWindow{}, err
	}
	if result.HistoryEpoch == "" || result.MinimumRetentionMs <= 0 || result.ResultRetentionMs < 0 {
		return api.HistoryWindow{}, jobError("invalid_acceptance", "invalid history window")
	}
	if err := c.bindOwner(result.LogicalOwner); err != nil {
		return api.HistoryWindow{}, err
	}
	c.mu.Lock()
	c.resultRetentionMs = result.ResultRetentionMs
	c.mu.Unlock()
	return result, nil
}
func (c *JobsClient) validateResult(result api.AcceptanceResult, id api.RequestIdentity, required []string) error {
	// Nonaccepted responses carry no owner to pin. ValidateResult requires a
	// nonempty owner argument, whose value matters only for accepted receipts.
	owner := "unbound"
	if result.Receipt != nil {
		owner = result.Receipt.LogicalOwner
	}
	if err := api.ValidateResult(result, id, owner); err != nil {
		return jobError("invalid_acceptance", err.Error())
	}
	if result.Outcome != api.AcceptanceOutcomeAccepted {
		return nil
	}
	for _, g := range required {
		if !slices.Contains(result.Receipt.AcceptedGuarantees, g) {
			return jobError("invalid_acceptance", "receipt weakens required guarantees")
		}
	}
	return c.bindOwner(owner)
}
func (c *JobsClient) Submit(ctx context.Context, submission api.Submission) (api.AcceptanceResult, error) {
	outgoing := submission
	outgoing.RequiredGuarantees = slices.Clone(submission.RequiredGuarantees)
	for _, g := range c.required {
		if !slices.Contains(outgoing.RequiredGuarantees, g) {
			outgoing.RequiredGuarantees = append(outgoing.RequiredGuarantees, g)
		}
	}
	result, err := c.wire(ctx).Submit(outgoing)
	if err != nil {
		return api.AcceptanceResult{}, err
	}
	if err := c.validateResult(result, submission.Identity, outgoing.RequiredGuarantees); err != nil {
		return api.AcceptanceResult{}, err
	}
	return result, nil
}

// SubmitWithExtensions submits with the record extensions the kind declares
// settable at submission, such as DownloadClass (abstraction-job JOB-A20). A
// request without extensions is a Submit. A provider that predates the method
// answers unknown_method and journals nothing; the same submission then goes
// once to Submit under the same identity, and the kind reads its defaults.
func (c *JobsClient) SubmitWithExtensions(ctx context.Context, request api.SubmissionWithExtensions) (api.AcceptanceResult, error) {
	if len(request.Extensions) == 0 {
		return c.Submit(ctx, request.Submission)
	}
	outgoing := request
	outgoing.Submission.RequiredGuarantees = slices.Clone(request.Submission.RequiredGuarantees)
	for _, g := range c.required {
		if !slices.Contains(outgoing.Submission.RequiredGuarantees, g) {
			outgoing.Submission.RequiredGuarantees = append(outgoing.Submission.RequiredGuarantees, g)
		}
	}
	result, err := c.wire(ctx).SubmitWithExtensions(outgoing)
	if err != nil && unknownMethod(err) {
		result, err = c.wire(ctx).Submit(outgoing.Submission)
	}
	if err != nil {
		return api.AcceptanceResult{}, err
	}
	if err := c.validateResult(result, request.Submission.Identity, outgoing.Submission.RequiredGuarantees); err != nil {
		return api.AcceptanceResult{}, err
	}
	return result, nil
}

// Reconcile validates the binding requirements. When a submission adds further
// guarantees, restore NewJobs with that complete persisted set before recovery.
func (c *JobsClient) Reconcile(ctx context.Context, id api.RequestIdentity) (api.AcceptanceResult, error) {
	if err := jobIdentity(id); err != nil {
		return api.AcceptanceResult{}, err
	}
	result, err := c.wire(ctx).Reconcile(id)
	if err != nil {
		return api.AcceptanceResult{}, err
	}
	if err := c.validateResult(result, id, c.required); err != nil {
		return api.AcceptanceResult{}, err
	}
	return result, nil
}

// CancelWork explicitly requests cancellation. Requested acknowledges intent;
// it does not establish that execution effects have stopped.
func (c *JobsClient) CancelWork(ctx context.Context, id api.RequestIdentity) (api.CancellationResult, error) {
	if err := jobIdentity(id); err != nil {
		return api.CancellationResult{}, err
	}
	return c.wire(ctx).CancelWork(id)
}

// ObserveWork reads the current state from this binding without changing work intent.
func (c *JobsClient) ObserveWork(ctx context.Context, id api.RequestIdentity) (api.ObservationResult, error) {
	if err := jobIdentity(id); err != nil {
		return api.ObservationResult{}, err
	}
	result, err := api.NewOperationControlClient(jobCall{ctx, c.transport}).ObserveWork(id)
	if err != nil {
		return api.ObservationResult{}, err
	}
	if err = c.validateObservation(result, id); err != nil {
		return api.ObservationResult{}, err
	}
	return result, nil
}

// FollowWork receives one bounded change observation. Cancellation ends this
// read only; accepted work and explicit CancelWork retain their ownership.
func (c *JobsClient) FollowWork(ctx context.Context, id api.RequestIdentity, after string, waitMS int64) (api.WorkObservation, error) {
	var result api.WorkObservation
	var err error
	c.FollowWorkPages(ctx, id, after, waitMS)(func(page api.WorkObservation, e error) bool { result, err = page, e; return false })
	return result, err
}

// FollowWorkPages validates the generated sequence against the fixed binding.
// Refusals and errors end it; watch.Follow owns fresh-snapshot restart on gap.
func (c *JobsClient) FollowWorkPages(ctx context.Context, id api.RequestIdentity, after string, waitMS int64) func(func(api.WorkObservation, error) bool) {
	return c.followPages(ctx, id, after, waitMS, (*api.OperationControlClient).FollowWorkPages)
}

// FollowJob receives one bounded observation of the job's own state, lease
// owner and error (JOB-N3). Progress alone does not end the wait. An earlier
// operations@1 provider reads unsupported. Cancellation ends this read only.
func (c *JobsClient) FollowJob(ctx context.Context, id api.RequestIdentity, after string, waitMS int64) (api.WorkObservation, error) {
	var result api.WorkObservation
	var err error
	c.followPages(ctx, id, after, waitMS, (*api.OperationControlClient).FollowJobPages)(func(page api.WorkObservation, e error) bool { result, err = page, e; return false })
	return result, err
}

// followPages validates one generated follow sequence, FollowWork's or
// FollowJob's, against the fixed binding.
func (c *JobsClient) followPages(ctx context.Context, id api.RequestIdentity, after string, waitMS int64,
	pages func(*api.OperationControlClient, api.RequestIdentity, string, int64) func(func(api.WorkObservation, error) bool)) func(func(api.WorkObservation, error) bool) {
	return func(yield func(api.WorkObservation, error) bool) {
		if err := jobIdentity(id); err != nil {
			yield(api.WorkObservation{}, err)
			return
		}
		if waitMS < 0 || waitMS > 30000 || !workCursor(after) {
			yield(api.WorkObservation{}, jobError("invalid_observation", "invalid work observation bounds"))
			return
		}
		pages(api.NewOperationControlClient(jobCall{ctx, c.followTransport(waitMS)}), id, after, waitMS)(func(page api.WorkObservation, err error) bool {
			if err != nil {
				var service *api.ServiceError
				if errors.As(err, &service) && service.Code == "unknown_method" {
					yield(api.WorkObservation{Outcome: api.WorkObservationOutcomeUnsupported, Mechanism: api.WorkObservationMechanismPolled}, nil)
				} else {
					yield(api.WorkObservation{}, err)
				}
				return false
			}
			valid := page.Mechanism.Known() && page.Outcome.Known() && workCursor(page.Next)
			switch page.Outcome {
			case api.WorkObservationOutcomeChanged:
				valid = valid && page.Next != "" && page.Next != after && page.Snapshot != nil
				if valid {
					valid = c.validateObservation(api.ObservationResult{Outcome: api.ObservationOutcomeObserved, Snapshot: page.Snapshot}, id) == nil
				}
			case api.WorkObservationOutcomeUnchanged:
				valid = valid && after != "" && page.Next == after && page.Snapshot == nil
			case api.WorkObservationOutcomeGap:
				valid = valid && after != "" && page.Next == after && page.Snapshot == nil
			default:
				valid = valid && page.Next == "" && page.Snapshot == nil
			}
			if !valid {
				yield(api.WorkObservation{}, jobError("invalid_observation", "inconsistent work observation"))
				return false
			}
			live := page.Outcome == api.WorkObservationOutcomeChanged || page.Outcome == api.WorkObservationOutcomeUnchanged
			if live {
				after = page.Next
			}
			return yield(page, nil) && live
		})
	}
}

// followTransport is the binding's transport with a time limit the caller
// configured widened by the declared wait, so a follow that waits waitMS is
// not cut off by the budget of a call that answers at once. An undated
// binding stays undated (IPC-D1); the caller's context still bounds it.
func (c *JobsClient) followTransport(waitMS int64) jobExchanger {
	frames, ok := c.transport.(listen.FrameClient)
	if !ok {
		return c.transport
	}
	return frames.WithWait(time.Duration(waitMS) * time.Millisecond)
}

func workCursor(cursor string) bool {
	if len(cursor) > 256 || !utf8.ValidString(cursor) {
		return false
	}
	for _, r := range cursor {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}
func (c *JobsClient) validateObservation(result api.ObservationResult, id api.RequestIdentity) error {
	invalid := func() error { return jobError("invalid_observation", "inconsistent operation observation") }
	if result.Outcome != api.ObservationOutcomeObserved {
		if !result.Outcome.Known() || result.Snapshot != nil {
			return invalid()
		}
		return nil
	}
	s := result.Snapshot
	if s == nil || !s.State.Known() || s.Progress.Done < 0 || s.Progress.Total < 0 {
		return invalid()
	}
	if s.Failure != nil && !s.Failure.Classification.Known() {
		return invalid()
	}
	// A permanent failure belongs to failed work [JOB-A8]. Causes are a grant
	// vocabulary, so an unrecognized cause is accepted and read as other.
	if s.Failure != nil && s.Failure.Classification == api.FailureClassPermanent && s.State != api.WorkStateFailed {
		return invalid()
	}
	return c.validateResult(api.AcceptanceResult{Outcome: api.AcceptanceOutcomeAccepted, Receipt: &s.Receipt}, id, c.required)
}

// ReadResult reads at most maxBytes (1..65536) from a completed service-owned
// result. Callers retain the original operation ID and total while assembling
// chunks and reject any change across calls; this endpoint client keeps no
// per-operation cache. Waiting cancellation never cancels the work.
func (c *JobsClient) ReadResult(ctx context.Context, id api.RequestIdentity, offset, maxBytes int64) (api.ResultRead, error) {
	return c.readResult(ctx, c.transport, id, offset, maxBytes)
}

func (c *JobsClient) readResult(ctx context.Context, transport jobExchanger, id api.RequestIdentity, offset, maxBytes int64) (api.ResultRead, error) {
	if err := jobIdentity(id); err != nil {
		return api.ResultRead{}, err
	}
	if offset < 0 || maxBytes < 1 || maxBytes > resultChunk {
		return api.ResultRead{}, jobError("invalid_request", "offset and result chunk limit out of range")
	}
	result, err := api.NewOperationControlClient(jobCall{ctx, transport}).ReadResult(id, offset, maxBytes)
	if err != nil {
		return api.ResultRead{}, err
	}
	if err = c.validateRead(result, id, offset, maxBytes); err != nil {
		return api.ResultRead{}, err
	}
	return result, nil
}
func (c *JobsClient) validateRead(result api.ResultRead, id api.RequestIdentity, offset, maxBytes int64) error {
	invalid := func() error { return jobError("invalid_result", "inconsistent result chunk") }
	if result.Outcome != api.ResultOutcomeData {
		if !result.Outcome.Known() || result.Chunk != nil {
			return invalid()
		}
		return nil
	}
	chunk := result.Chunk
	if chunk == nil || chunk.Offset != offset || chunk.Total < 0 || offset > chunk.Total {
		return invalid()
	}
	n := int64(len(chunk.Data))
	if n > maxBytes || n > resultChunk || n > chunk.Total-offset || chunk.EOF != (n == chunk.Total-offset) || n == 0 && !chunk.EOF {
		return invalid()
	}
	return c.validateResult(api.AcceptanceResult{Outcome: api.AcceptanceOutcomeAccepted, Receipt: &chunk.Receipt}, id, c.required)
}

// LinkResult asks the job service to hard-link a completed result to
// destination, an absolute path on this machine that does not exist yet
// (JOB-A17). The service never copies: another volume, a file system without
// hard links or a remote binding is a typed refusal, and the caller then
// reads with ReadResult or CopyResult. A linked reply carries the original
// receipt and the result's size.
func (c *JobsClient) LinkResult(ctx context.Context, id api.RequestIdentity, destination string) (api.ResultLink, error) {
	if err := jobIdentity(id); err != nil {
		return api.ResultLink{}, err
	}
	if destination == "" || len(destination) > 4096 {
		return api.ResultLink{}, jobError("invalid_request", "destination must be 1..4096 bytes")
	}
	result, err := api.NewOperationControlClient(jobCall{ctx, c.transport}).LinkResult(id, destination)
	if err != nil {
		return api.ResultLink{}, err
	}
	invalid := func() error { return jobError("invalid_result", "inconsistent result link") }
	if result.Outcome != api.LinkOutcomeLinked {
		if !result.Outcome.Known() || result.Receipt != nil || result.Size != 0 {
			return api.ResultLink{}, invalid()
		}
		return result, nil
	}
	if result.Receipt == nil || result.Size < 0 {
		return api.ResultLink{}, invalid()
	}
	if err := c.validateResult(api.AcceptanceResult{Outcome: api.AcceptanceOutcomeAccepted, Receipt: result.Receipt}, id, c.required); err != nil {
		return api.ResultLink{}, err
	}
	return result, nil
}

// resultChunk is ReadResult's largest chunk (job CONTRACT.md, operations@1).
const resultChunk = 65536

// resultWindow is how many ReadResult calls CopyResult keeps in flight after
// the first chunk. The service spends about 10 ms on each chunk: one call at
// a time copied a 144 MB result in 23 s, and 16 in flight in 5 s
// (2026-11-11). Sixteen use a quarter of the job service's call slots.
const resultWindow = 16

type resultReply struct {
	read api.ResultRead
	err  error
}

type resultCall struct {
	offset int64
	reply  chan resultReply
}

// resultTransport is the transport CopyResult reads chunks over: a resolved
// or restored binding keeps verified connections for its many calls
// (FRAMING.md "Sessions"), since the runtime that resolved it serves them.
func (c *JobsClient) resultTransport() jobExchanger {
	c.mu.Lock()
	resolved := c.contract != ""
	c.mu.Unlock()
	if frames, ok := c.transport.(listen.FrameClient); ok && resolved && frames.Dialer == nil {
		frames.Sessions = true
		return frames
	}
	return c.transport
}

// CopyResult copies a complete result in order, holding at most resultWindow
// bounded chunks in memory. The first chunk is read alone and pins operation
// ID and total for this call; later chunks are read up to resultWindow at a
// time. Errors return bytes actually written; partial output belongs to the
// caller. Cancellation never cancels accepted work.
func (c *JobsClient) CopyResult(ctx context.Context, id api.RequestIdentity, dst io.Writer) (written int64, err error) {
	if dst == nil {
		return 0, jobError("invalid_request", "result writer required")
	}
	transport := c.resultTransport()
	var operation string
	var total int64
	// accept validates one reply against the pinned identity and writes it.
	accept := func(result api.ResultRead, err error) (bool, error) {
		if err != nil {
			return false, err
		}
		if result.Outcome != api.ResultOutcomeData {
			return false, jobError(api.ServiceErrorCode(result.Outcome.String()), "result copy unavailable")
		}
		chunk := result.Chunk
		if operation == "" {
			operation = chunk.Receipt.OperationID
			total = chunk.Total
		} else if operation != chunk.Receipt.OperationID || total != chunk.Total {
			return false, jobError("invalid_result", "result identity or total changed during copy")
		}
		if err := ctx.Err(); err != nil {
			return false, err
		}
		if len(chunk.Data) > 0 {
			n, err := dst.Write(chunk.Data)
			if n < 0 || n > len(chunk.Data) {
				return false, jobError("invalid_writer", "writer returned impossible byte count")
			}
			written += int64(n)
			if err != nil {
				return false, err
			}
			if n != len(chunk.Data) {
				return false, io.ErrShortWrite
			}
		}
		return chunk.EOF, nil
	}
	if eof, err := accept(c.readResult(ctx, transport, id, 0, resultChunk)); err != nil || eof {
		return written, err
	}
	reads, stop := context.WithCancel(ctx)
	var flight []resultCall
	next := written
	defer func() {
		stop()
		for _, call := range flight {
			<-call.reply
		}
	}()
	for {
		if err := ctx.Err(); err != nil {
			return written, err
		}
		for len(flight) < resultWindow && next < total {
			call := resultCall{offset: next, reply: make(chan resultReply, 1)}
			go func() {
				read, err := c.readResult(reads, transport, id, call.offset, resultChunk)
				call.reply <- resultReply{read, err}
			}()
			flight = append(flight, call)
			next += resultChunk
		}
		if len(flight) == 0 {
			// The pinned total is reached without an EOF chunk.
			return written, jobError("invalid_result", "result ended before its total")
		}
		call := flight[0]
		flight = flight[1:]
		reply := <-call.reply
		if call.offset != written {
			return written, jobError("invalid_result", "result chunk out of order")
		}
		eof, err := accept(reply.read, reply.err)
		if err != nil || eof {
			return written, err
		}
		if written != call.offset+resultChunk {
			// A short chunk moves every later offset: the reads in flight
			// are dropped and the copy continues from what was written.
			for _, dropped := range flight {
				<-dropped.reply
			}
			flight = nil
			next = written
		}
	}
}
