package client

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"time"

	askswire "github.com/openabstractions/abstraction-asks/go/abstraction/asks/api"
	"github.com/openabstractions/abstraction-inference/go/inputprofile"
	rwire "github.com/openabstractions/abstraction-rights/go/abstraction/rights/api"
	rightsclient "github.com/openabstractions/abstraction-rights/go/client"
	storage "github.com/openabstractions/abstraction-storage/go/client"
)

// Ask before writing input (storage contract, architect ruling 2026-11-22
// (2)). content-writer@1 refuses a writer without an input profile as
// forbidden and names no question, and Begin cannot know the profile before
// the bytes. A native uploader therefore asks first: permission@1 Request
// for content.write on the exact profile it will write raises or joins the
// paired first-use question (content.write and content.read), the caller
// follows it with ObserveQuestion within its own budget, and only then
// begins the upload.

// The input profiles UploadInput writes under.
const (
	InputImageProfile = "input:image"
	InputAudioProfile = "input:audio"
)

const uploadInputWriteAction = "abstraction.storage/content.write"

// uploadInputHeadBytes is how many leading bytes name an input profile, the
// writer's own bound (storage service.HeadBytes).
const uploadInputHeadBytes = int64(inputprofile.HeadBytes)

// UploadInputReserve is the part of the caller's deadline UploadInput keeps
// for the upload itself after waiting for the person's answer.
const UploadInputReserve = 5 * time.Second

// InputPermission is the permission@1 client UploadInput asks through;
// *asks client.PermissionClient implements it.
type InputPermission interface {
	RequestContext(ctx context.Context, intent askswire.PermissionIntent) (askswire.PermissionObservation, error)
	ObserveQuestionContext(ctx context.Context, id string, waitMS int64) (askswire.PendingQuestion, error)
}

// InputWriter is the content-writer@1 client UploadInput writes through;
// *storage client.Writer implements it.
type InputWriter interface {
	Write(ctx context.Context, request, digest string, content io.ReaderAt, size int64) (storage.Stored, error)
}

// InputPermissionError reports an UploadInput that stopped before Begin.
// Outcome is pending (the person has not answered within the caller's
// budget; QuestionID names the question to follow), invalid (the bytes
// fit another input profile or none), refused (the person
// chose not to allow it for now), blocked (the person blocked it) or the
// permission@1 outcome that ended the request (invalid, forbidden,
// unavailable, unknown, gone, conflict).
type InputPermissionError struct {
	Outcome    string
	QuestionID string
}

func (e *InputPermissionError) Error() string {
	if e.QuestionID != "" {
		return "storage: input permission " + e.Outcome + " (question " + e.QuestionID + ")"
	}
	return "storage: input permission " + e.Outcome
}

// UploadInput asks for the input profile, waits within ctx for the person's
// answer, then uploads size bytes from content under the caller-retained
// request identity. profile is InputImageProfile or InputAudioProfile. A
// grant the caller already holds asks nothing. Nothing is begun until the
// runtime reports the profile permitted; a refusal, a block or a question
// still pending at the deadline returns *InputPermissionError and stages no
// byte. A forbidden Begin after an Allow reads as the writer's own
// *storage.OutcomeError.
func UploadInput(ctx context.Context, permission InputPermission, writer InputWriter, profile, request, digest string, content io.ReaderAt, size int64) (storage.Stored, error) {
	if profile != InputImageProfile && profile != InputAudioProfile {
		return storage.Stored{}, errors.New("storage: input profile must be input:image or input:audio")
	}
	if permission == nil || writer == nil || content == nil {
		return storage.Stored{}, errors.New("storage: UploadInput needs a permission client, a writer and content")
	}
	// The bytes name the one profile publication requires (STO-W12). A
	// question about another profile would grant nothing this upload can
	// use, so bytes that fit another profile or none ask nothing.
	head := make([]byte, min(size, uploadInputHeadBytes))
	if n, err := content.ReadAt(head, 0); n != len(head) {
		if err == nil {
			err = io.ErrUnexpectedEOF
		}
		return storage.Stored{}, err
	}
	if inputprofile.Resource(inputprofile.Of(head)) != profile {
		return storage.Stored{}, &InputPermissionError{Outcome: "invalid"}
	}
	key := sha256.Sum256([]byte(profile + "\x00" + request))
	selection := rwire.PermissionSelection{
		Permission: rwire.PermissionKey{Action: uploadInputWriteAction, ResourceProfile: rightsclient.LegacyExactResourceProfile},
		Selector:   rwire.ResourceSelector{Kind: rwire.ResourceSelectorKindOne, Target: []byte(profile)},
	}
	out, err := permission.RequestContext(ctx, askswire.PermissionIntent{RequestKey: "upload-input-" + hex.EncodeToString(key[:20]), Selection: &selection})
	if err != nil {
		return storage.Stored{}, err
	}
	id := ""
	if out.Answer != nil {
		id = out.Answer.ID
	}
	if inputVerdict(out) == "waiting" && id != "" {
		wait := ctx
		if deadline, ok := ctx.Deadline(); ok {
			var cancel context.CancelFunc
			wait, cancel = context.WithDeadline(ctx, deadline.Add(-UploadInputReserve))
			defer cancel()
		}
		if out, err = observeInputQuestion(wait, permission, id); err != nil {
			return storage.Stored{}, err
		}
	}
	switch verdict := inputVerdict(out); verdict {
	case "permitted":
	case "waiting":
		if id == "" {
			return storage.Stored{}, &InputPermissionError{Outcome: out.Outcome.String()}
		}
		return storage.Stored{}, &InputPermissionError{Outcome: "pending", QuestionID: id}
	default:
		return storage.Stored{}, &InputPermissionError{Outcome: verdict, QuestionID: id}
	}
	if err := ctx.Err(); err != nil {
		return storage.Stored{}, err
	}
	return writer.Write(ctx, request, digest, content, size)
}

// inputVerdict reads an observation: permitted only for the runtime's
// current policy result, refused or blocked for the person's answer, the
// refusal word for a permission@1 refusal, and waiting otherwise. An Allow
// answer is no proof of a committed rule, so it waits for the permitted
// result ObserveQuestion reports once the rule stands.
func inputVerdict(out askswire.PermissionObservation) string {
	switch {
	case out.Outcome == askswire.PermissionOutcomePermitted && out.PolicyRevision != "":
		return "permitted"
	case out.Outcome == askswire.PermissionOutcomeDenied:
		return "blocked"
	case out.Outcome == askswire.PermissionOutcomeAnswered && out.Answer != nil && !out.Answer.Pending && out.Answer.Option == "never":
		return "blocked"
	case out.Outcome == askswire.PermissionOutcomeAnswered && out.Answer != nil && !out.Answer.Pending && out.Answer.Option == "refuse":
		return "refused"
	case out.Outcome == askswire.PermissionOutcomePending, out.Outcome == askswire.PermissionOutcomeAnswered:
		return "waiting"
	default:
		return out.Outcome.String()
	}
}

// inputObserveChunk bounds one ObserveQuestion wait. The runtime records the
// person's Allow before it writes the rule, and an ObserveQuestion already
// waiting wakes on question changes only, so a wait spanning the rule's
// write ends at its own deadline. Short waits read the permitted result
// within a second of the rule.
const inputObserveChunk = int64(1000)

// observeInputQuestion follows one question until the runtime reports a
// settled result or ctx ends; at the deadline it returns the last pending
// observation and no error.
func observeInputQuestion(ctx context.Context, permission InputPermission, id string) (askswire.PermissionObservation, error) {
	out := askswire.PermissionObservation{Outcome: askswire.PermissionOutcomePending}
	for inputVerdict(out) == "waiting" {
		wait := inputObserveChunk
		if deadline, ok := ctx.Deadline(); ok {
			wait = min(wait, time.Until(deadline).Milliseconds())
		}
		if ctx.Err() != nil || wait <= 0 {
			return out, nil
		}
		question, err := permission.ObserveQuestionContext(ctx, id, wait)
		if err != nil {
			if ctx.Err() != nil {
				return out, nil
			}
			return askswire.PermissionObservation{}, err
		}
		if question.Observation.Outcome == askswire.PermissionOutcomeUnknown {
			return question.Observation, nil
		}
		out = question.Observation
	}
	return out, nil
}

// UploadInput resolves this machine's permission@1 and content-writer@1 and
// runs UploadInput through them.
func (m *Machine) UploadInput(ctx context.Context, profile, request, digest string, content io.ReaderAt, size int64) (storage.Stored, error) {
	permission, err := m.ResolveAsksPermission(ctx, Requirements{Scope: ScopeLocal})
	if err != nil {
		return storage.Stored{}, err
	}
	writer, err := m.ResolveStorageWriter(ctx, Requirements{Scope: ScopeLocal})
	if err != nil {
		return storage.Stored{}, err
	}
	return UploadInput(ctx, permission, writer, profile, request, digest, content, size)
}
