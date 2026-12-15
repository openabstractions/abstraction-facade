package runtime

import (
	"context"
	"errors"
	"fmt"

	"github.com/openabstractions/abstraction-facade/go-core/resolution"
	"github.com/openabstractions/abstraction-facade/go-core/resolverhost"
	wire "github.com/openabstractions/abstraction-facade/go/abstraction/facade"
	inferencewire "github.com/openabstractions/abstraction-inference/go/abstraction/inference/api"
	"github.com/openabstractions/abstraction-inference/go/abstraction/inference/speeds"
)

// InferenceContract is the wire contract an inference service publishes.
const InferenceContract = "abstraction.inference/chat@1"

var InferenceChatV2Contract = new(inferencewire.ChatV2Dispatcher).ServiceContract()
var InferenceSelectionOperatorV2Contract = new(inferencewire.SelectionOperatorV2Dispatcher).ServiceContract()

const (
	InferenceLocalGuarantee  = "abstraction.inference/local-only@1"
	InferenceHostedGuarantee = "abstraction.inference/hosted-allowed@1"
)

// InferenceOperatorContract is the operator profile an inference service
// publishes beside chat@1 when it reports OperatorAvailable.
const InferenceOperatorContract = "abstraction.inference/operator@1"

// InferenceEmbedContract is the embeddings profile an inference service
// publishes beside chat@1 when it reports EmbedAvailable.
const InferenceEmbedContract = "abstraction.inference/embed@1"

// InferenceTranscriptionContract is read from the generated dispatcher so
// discovery cannot drift from the service's schema contract.
var InferenceTranscriptionContract = new(inferencewire.TranscriptionDispatcher).ServiceContract()

// InferenceSpeechContract is read from the generated dispatcher.
var InferenceSpeechContract = new(inferencewire.SpeechDispatcher).ServiceContract()

// InferenceImageContract is read from the generated dispatcher.
var InferenceImageContract = new(inferencewire.ImageDispatcher).ServiceContract()
var InferenceImageV2Contract = new(inferencewire.ImageV2Dispatcher).ServiceContract()

// InferenceService is a separately composed inference host, for example
// abstraction-inference/go/service.Host with its provider, already listening
// on Options.InferenceEndpoint. The runtime serves it, publishes
// abstraction.inference/chat@1 and closes it with the runtime. Its router,
// decision function, credentials applier and ceilings belong to the
// composition; its rights actions go in Options.RightsActions.
type InferenceService interface {
	Serve(context.Context) error
	Close() error
}

func validateInference(options Options) error {
	if (options.Inference == nil) != (options.InferenceEndpoint == "") {
		return errors.New("runtime: inference requires an explicit service and its endpoint")
	}
	if options.Inference == nil && options.InferenceRemoteEndpoint != "" {
		return errors.New("runtime: remote inference endpoint requires an inference service")
	}
	return nil
}

func (h *Host) addInferenceCandidate(options Options) {
	h.inferenceIndex = -1
	if options.Inference == nil {
		return
	}
	h.inference = options.Inference
	h.inferenceIndex = len(h.candidates)
	add := func(contract string) {
		h.candidates = append(h.candidates, resolverhost.Candidate{Ready: true, Reference: wire.ServiceReference{
			Provider: "openabstractions.user-runtime", Capability: "abstraction.inference", Contract: contract,
			Scope: wire.ScopeLocal, Transport: resolution.LocalTransport, Endpoint: options.InferenceEndpoint, Guarantees: []string{InferenceLocalGuarantee},
		}})
		if options.InferenceRemoteEndpoint != "" {
			h.candidates = append(h.candidates, resolverhost.Candidate{Ready: true, Reference: wire.ServiceReference{
				Provider: "openabstractions.user-runtime.remote", Capability: "abstraction.inference", Contract: contract,
				Scope: wire.ScopeRemote, Transport: resolution.LocalTransport, Endpoint: options.InferenceRemoteEndpoint, Guarantees: []string{InferenceHostedGuarantee},
			}})
		}
	}
	add(InferenceContract)
	if v2, ok := options.Inference.(interface{ ChatV2Available() bool }); ok && v2.ChatV2Available() {
		add(InferenceChatV2Contract)
	}
	if v3, ok := options.Inference.(interface{ BindChatV3LogicalOwner(string) error }); ok {
		if owner := h.JobLogicalOwner(); owner != "" {
			if err := v3.BindChatV3LogicalOwner(owner); err != nil {
				h.startupErrors = append(h.startupErrors, fmt.Errorf("runtime inference chat@3 startup: %w", err))
			} else {
				// chat@4 runs on the same operations as chat@3. The hosted
				// endpoint serves both beside chat@1.
				for _, contract := range []string{new(inferencewire.ChatV3Dispatcher).ServiceContract(), new(inferencewire.ChatV4Dispatcher).ServiceContract()} {
					h.candidates = append(h.candidates, resolverhost.Candidate{Ready: true, Reference: wire.ServiceReference{
						Provider: "openabstractions.user-runtime", Capability: "abstraction.inference", Contract: contract,
						Scope: wire.ScopeLocal, Transport: resolution.LocalTransport, Endpoint: options.InferenceEndpoint, Guarantees: []string{InferenceLocalGuarantee},
					}})
					if options.InferenceRemoteEndpoint != "" {
						h.candidates = append(h.candidates, resolverhost.Candidate{Ready: true, Reference: wire.ServiceReference{
							Provider: "openabstractions.user-runtime.remote", Capability: "abstraction.inference", Contract: contract,
							Scope: wire.ScopeRemote, Transport: resolution.LocalTransport, Endpoint: options.InferenceRemoteEndpoint, Guarantees: []string{InferenceHostedGuarantee},
						}})
					}
				}
			}
		}
	}
	// A service that also serves embeddings on its endpoint says so.
	if embed, ok := options.Inference.(interface{ EmbedAvailable() bool }); ok && embed.EmbedAvailable() {
		add(InferenceEmbedContract)
	}
	// A service that evaluates chat prefixes ahead of a request says so.
	if preload, ok := options.Inference.(interface{ PreloadAvailable() bool }); ok && preload.PreloadAvailable() {
		add(new(inferencewire.PreloaderDispatcher).ServiceContract())
	}
	// A service that has a ready transcription provider on this endpoint says so.
	if transcription, ok := options.Inference.(interface{ TranscriptionAvailable() bool }); ok && transcription.TranscriptionAvailable() {
		add(InferenceTranscriptionContract)
	}
	if speech, ok := options.Inference.(interface{ SpeechAvailable() bool }); ok && speech.SpeechAvailable() {
		add(InferenceSpeechContract)
	}
	if images, ok := options.Inference.(interface{ ImageAvailable() bool }); ok && images.ImageAvailable() {
		add(InferenceImageContract)
	}
	if images, ok := options.Inference.(interface{ ImageV2Available() bool }); ok && images.ImageV2Available() {
		add(InferenceImageV2Contract)
	}
	if live, ok := options.Inference.(interface{ LiveAvailable() bool }); ok && live.LiveAvailable() {
		add(new(inferencewire.LiveDispatcher).ServiceContract())
	}
	// A service that also serves the operator profile on its endpoint says so.
	if operator, ok := options.Inference.(interface{ OperatorAvailable() bool }); ok && operator.OperatorAvailable() {
		h.candidates = append(h.candidates, resolverhost.Candidate{Ready: true, Reference: wire.ServiceReference{
			Provider: "openabstractions.user-runtime", Capability: "abstraction.inference", Contract: InferenceOperatorContract,
			Scope: wire.ScopeLocal, Transport: resolution.LocalTransport, Endpoint: options.InferenceEndpoint, Guarantees: []string{},
		}})
	}
	// A service that serves the model speeds it measured on its endpoint says so.
	if measured, ok := options.Inference.(interface{ SpeedsAvailable() bool }); ok && measured.SpeedsAvailable() {
		h.candidates = append(h.candidates, resolverhost.Candidate{Ready: true, Reference: wire.ServiceReference{
			Provider: "openabstractions.user-runtime", Capability: "abstraction.inference", Contract: new(speeds.SpeedsDispatcher).ServiceContract(),
			Scope: wire.ScopeLocal, Transport: resolution.LocalTransport, Endpoint: options.InferenceEndpoint, Guarantees: []string{},
		}})
	}
	if selection, ok := options.Inference.(interface{ SelectionOperatorV2Available() bool }); ok && selection.SelectionOperatorV2Available() {
		h.candidates = append(h.candidates, resolverhost.Candidate{Ready: true, Reference: wire.ServiceReference{
			Provider: "openabstractions.user-runtime", Capability: "abstraction.inference", Contract: InferenceSelectionOperatorV2Contract,
			Scope: wire.ScopeLocal, Transport: resolution.LocalTransport, Endpoint: options.InferenceEndpoint, Guarantees: []string{},
		}})
	}
}
