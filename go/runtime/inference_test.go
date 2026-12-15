package runtime

import (
	"context"
	"errors"
	"testing"

	wire "github.com/openabstractions/abstraction-facade/go/abstraction/facade"
	inferencewire "github.com/openabstractions/abstraction-inference/go/abstraction/inference/api"
	"github.com/openabstractions/abstraction-job/go/acceptanceprovider"
)

type discoveryInference struct{ transcription, speech, image, chatV2, selection bool }

func (d *discoveryInference) Serve(context.Context) error        { return nil }
func (d *discoveryInference) Close() error                       { return nil }
func (d *discoveryInference) TranscriptionAvailable() bool       { return d.transcription }
func (d *discoveryInference) SpeechAvailable() bool              { return d.speech }
func (d *discoveryInference) ImageAvailable() bool               { return d.image }
func (d *discoveryInference) ChatV2Available() bool              { return d.chatV2 }
func (d *discoveryInference) SelectionOperatorV2Available() bool { return d.selection }

type boundDiscoveryInference struct {
	discoveryInference
	bind func(string) error
}

func (d *boundDiscoveryInference) BindChatV3LogicalOwner(owner string) error { return d.bind(owner) }

// chat@3 is advertised once its logical owner is bound: one candidate on the
// ordinary endpoint and one on the hosted endpoint.
func TestChat3DiscoveryBindsBeforeOneCandidatePerEndpoint(t *testing.T) {
	contract := new(inferencewire.ChatV3Dispatcher).ServiceContract()
	v4 := new(inferencewire.ChatV4Dispatcher).ServiceContract()
	for _, mode := range []string{"unimplemented", "empty-owner", "bind-error", "ready"} {
		t.Run(mode, func(t *testing.T) {
			h := &Host{}
			if mode != "empty-owner" {
				p, err := acceptanceprovider.OpenManaged(t.TempDir(), nil)
				if err != nil {
					t.Fatal(err)
				}
				h.jobs = &jobHost{provider: p}
			}
			calls := 0
			failure := errors.New("binding refused")
			provider := &boundDiscoveryInference{discoveryInference: discoveryInference{chatV2: true}}
			provider.bind = func(owner string) error {
				calls++
				if owner == "" || owner != h.JobLogicalOwner() {
					t.Fatal("wrong owner", owner)
				}
				for _, c := range h.candidates {
					if c.Reference.Contract == contract {
						t.Fatal("advertised before binding")
					}
				}
				if mode == "bind-error" {
					return failure
				}
				return nil
			}
			options := Options{Inference: provider, InferenceEndpoint: "local", InferenceRemoteEndpoint: "remote"}
			if mode == "unimplemented" {
				options.Inference = &provider.discoveryInference
			}
			h.addInferenceCandidate(options)
			found, hosted, legacy := 0, 0, 0
			for _, c := range h.candidates {
				r := c.Reference
				switch {
				case r.Contract == v4:
				case r.Contract != contract:
					legacy++
				case r.Scope == wire.ScopeRemote:
					hosted++
					if !c.Ready || r.Provider != "openabstractions.user-runtime.remote" || r.Capability != "abstraction.inference" || r.Endpoint != "remote" || len(r.Guarantees) != 1 || r.Guarantees[0] != InferenceHostedGuarantee {
						t.Fatal(c)
					}
				default:
					found++
					if !c.Ready || r.Provider != "openabstractions.user-runtime" || r.Capability != "abstraction.inference" || r.Scope != wire.ScopeLocal || r.Endpoint != "local" || len(r.Guarantees) != 1 || r.Guarantees[0] != InferenceLocalGuarantee {
						t.Fatal(c)
					}
				}
			}
			want, wantCalls := 0, 1
			if mode == "ready" {
				want = 1
			}
			if hosted != want {
				t.Fatal("hosted chat@3 candidates", hosted, "want", want)
			}
			if mode == "empty-owner" || mode == "unimplemented" {
				wantCalls = 0
			}
			if found != want || calls != wantCalls || legacy != 4 {
				t.Fatal(found, calls, legacy)
			}
			if mode == "bind-error" {
				if len(h.startupErrors) != 1 || !errors.Is(h.startupErrors[0], failure) {
					t.Fatal(h.startupErrors)
				}
			} else if len(h.startupErrors) != 0 {
				t.Fatal(h.startupErrors)
			}
		})
	}
}

func TestChat3BindFailureSurvivesListenAndOnError(t *testing.T) {
	o := jobOptions(t)
	o.InferenceEndpoint = fixtureSibling(t, o.Endpoint, "-inference")
	o.Sink = nil
	failure := errors.New("binding refused")
	calls := 0
	o.Inference = &boundDiscoveryInference{bind: func(owner string) error {
		calls++
		if owner == "" {
			t.Fatal("empty owner reached bind")
		}
		return failure
	}}
	var reported []error
	o.OnError = func(err error) { reported = append(reported, err) }
	h, err := Listen(o)
	if afUnixOnDarwin(o.Endpoint) {
		// A Unix fixture on macOS cannot satisfy the resolver's Program
		// requirement (ruling 11). The discovery fixture above exercises the
		// failing bind with a real local Job provider.
		if h != nil {
			h.Close()
			t.Fatal("an AF_UNIX runtime started on macOS")
		}
		assertPIDRefusal(t, err)
		if calls != 0 || len(reported) != 0 {
			t.Fatal(calls, reported)
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	startup := h.StartupErrors()
	if calls != 1 || len(startup) != 2 || len(reported) != 2 || !errors.Is(startup[0], ErrNoLogSink) || !errors.Is(startup[1], failure) || !errors.Is(reported[0], ErrNoLogSink) || !errors.Is(reported[1], failure) {
		t.Fatal(calls, startup, reported)
	}
	for _, c := range h.candidates {
		if c.Reference.Contract == new(inferencewire.ChatV3Dispatcher).ServiceContract() {
			t.Fatal("failed bind advertised", c)
		}
	}
}

func TestInferenceSelectionDiscoveryRequiresReadyProvider(t *testing.T) {
	for _, ready := range []bool{false, true} {
		h := &Host{}
		h.addInferenceCandidate(Options{Inference: &discoveryInference{chatV2: ready, selection: ready}, InferenceEndpoint: "inference-endpoint"})
		foundChat, foundSelection := false, false
		for _, candidate := range h.candidates {
			foundChat = foundChat || candidate.Reference.Contract == InferenceChatV2Contract
			foundSelection = foundSelection || candidate.Reference.Contract == InferenceSelectionOperatorV2Contract
			if candidate.Reference.Contract == "abstraction.inference/selection-operator@1" {
				t.Fatal("retired unpublished selection-operator@1 remains discoverable")
			}
		}
		if foundChat != ready || foundSelection != ready {
			t.Fatalf("ready %v, chat@2 %v, selection-operator@2 %v", ready, foundChat, foundSelection)
		}
	}
}

func TestTranscriptionDiscoveryRequiresReadyProvider(t *testing.T) {
	for _, ready := range []bool{false, true} {
		h := &Host{}
		h.addInferenceCandidate(Options{Inference: &discoveryInference{transcription: ready}, InferenceEndpoint: "inference-endpoint"})
		found := false
		for _, candidate := range h.candidates {
			if candidate.Reference.Contract == InferenceTranscriptionContract {
				found = true
			}
		}
		if found != ready {
			t.Fatalf("ready %v, transcription candidate %v", ready, found)
		}
	}
}

func TestInferencePlacementCandidatesUseDistinctProvidersAndEndpoints(t *testing.T) {
	h := &Host{}
	h.addInferenceCandidate(Options{Inference: &discoveryInference{}, InferenceEndpoint: "inference-local", InferenceRemoteEndpoint: "inference-remote"})
	if len(h.candidates) != 2 {
		t.Fatalf("candidates %+v", h.candidates)
	}
	local, remote := h.candidates[0].Reference, h.candidates[1].Reference
	if local.Scope != wire.ScopeLocal || local.Endpoint != "inference-local" || len(local.Guarantees) != 1 || local.Guarantees[0] != InferenceLocalGuarantee {
		t.Fatalf("local candidate %+v", local)
	}
	if remote.Scope != wire.ScopeRemote || remote.Endpoint != "inference-remote" || remote.Provider == local.Provider || len(remote.Guarantees) != 1 || remote.Guarantees[0] != InferenceHostedGuarantee {
		t.Fatalf("remote candidate %+v", remote)
	}
}

func TestSpeechDiscoveryRequiresReadyProvider(t *testing.T) {
	for _, ready := range []bool{false, true} {
		h := &Host{}
		h.addInferenceCandidate(Options{Inference: &discoveryInference{speech: ready}, InferenceEndpoint: "inference-endpoint"})
		found := false
		for _, candidate := range h.candidates {
			if candidate.Reference.Contract == InferenceSpeechContract {
				found = true
			}
		}
		if found != ready {
			t.Fatalf("ready %v, speech candidate %v", ready, found)
		}
	}
}

func TestImageDiscoveryRequiresReadyProvider(t *testing.T) {
	for _, ready := range []bool{false, true} {
		h := &Host{}
		h.addInferenceCandidate(Options{Inference: &discoveryInference{image: ready}, InferenceEndpoint: "inference-endpoint"})
		found := false
		for _, candidate := range h.candidates {
			if candidate.Reference.Contract == InferenceImageContract {
				found = true
			}
		}
		if found != ready {
			t.Fatalf("ready %v, image candidate %v", ready, found)
		}
	}
}
