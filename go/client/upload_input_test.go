package client

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"
	"time"

	askswire "github.com/openabstractions/abstraction-asks/go/abstraction/asks/api"
	rwire "github.com/openabstractions/abstraction-rights/go/abstraction/rights/api"
	storage "github.com/openabstractions/abstraction-storage/go/client"
)

// fakeInputPermission is permission@1 as UploadInput reaches it: through the
// generated client and dispatcher (client).
type fakeInputPermission struct {
	askswire.PermissionApplication
	ctx       context.Context
	requested []askswire.PermissionIntent
	request   askswire.PermissionObservation
	observed  []askswire.PermissionObservation
	observes  int
}

func (f *fakeInputPermission) client() *askswire.PermissionApplicationClient {
	return askswire.NewPermissionApplicationClient(&askswire.PermissionApplicationDispatcher{HandlerFor: func(ctx context.Context) askswire.PermissionApplication {
		f.ctx = ctx
		return f
	}})
}

func (f *fakeInputPermission) Request(intent askswire.PermissionIntent) (askswire.PermissionObservation, error) {
	f.requested = append(f.requested, intent)
	return f.request, nil
}

func (f *fakeInputPermission) ObserveQuestion(id string, waitMS int64) (askswire.PendingQuestion, error) {
	ctx := f.ctx
	f.observes++
	if len(f.observed) == 0 {
		select {
		case <-ctx.Done():
			return askswire.PendingQuestion{}, ctx.Err()
		case <-time.After(time.Duration(waitMS) * time.Millisecond):
			return askswire.PendingQuestion{Observation: askswire.PermissionObservation{Outcome: askswire.PermissionOutcomePending, Answer: &askswire.Answer{ID: id, Pending: true}}, PendingUntilMs: 1}, nil
		}
	}
	next := f.observed[0]
	f.observed = f.observed[1:]
	return askswire.PendingQuestion{Observation: next}, nil
}

type fakeInputWriter struct{ writes int }

func (f *fakeInputWriter) Write(_ context.Context, _, digest string, _ io.ReaderAt, size int64) (storage.Stored, error) {
	f.writes++
	return storage.Stored{Digest: digest, Size: size}, nil
}

func pendingOn(id string) askswire.PermissionObservation {
	return askswire.PermissionObservation{Outcome: askswire.PermissionOutcomePending, Answer: &askswire.Answer{ID: id, Pending: true}}
}

// Ask before writing input (architect ruling 2026-11-22 (2)): UploadInput
// requests content.write on the exact input profile under the legacy exact
// profile, follows the named question within the caller's budget and begins
// the upload only once the runtime reports the profile permitted.
func TestUploadInputAsksThenWritesOnlyWhenPermitted(t *testing.T) {
	data := []byte("\x89PNG\r\n\x1a\nbytes")
	permitted := askswire.PermissionObservation{Outcome: askswire.PermissionOutcomePermitted, PolicyRevision: "r2"}
	answered := func(option string) askswire.PermissionObservation {
		return askswire.PermissionObservation{Outcome: askswire.PermissionOutcomeAnswered, Answer: &askswire.Answer{ID: "q1", Option: option, Yes: option == "allow"}}
	}
	for _, row := range []struct {
		name     string
		request  askswire.PermissionObservation
		observed []askswire.PermissionObservation
		budget   time.Duration
		writes   int
		outcome  string
	}{
		{name: "held grant", request: permitted, writes: 1},
		{name: "allow then rule", request: pendingOn("q1"), observed: []askswire.PermissionObservation{answered("allow"), permitted}, budget: time.Minute, writes: 1},
		{name: "refused", request: pendingOn("q1"), observed: []askswire.PermissionObservation{answered("refuse")}, budget: time.Minute, outcome: "refused"},
		{name: "blocked", request: askswire.PermissionObservation{Outcome: askswire.PermissionOutcomeDenied, PolicyRevision: "r1"}, outcome: "blocked"},
		{name: "recent refuse", request: answered("refuse"), outcome: "refused"},
		{name: "unanswered", request: pendingOn("q1"), budget: UploadInputReserve + 200*time.Millisecond, outcome: "pending"},
		{name: "unavailable", request: askswire.PermissionObservation{Outcome: askswire.PermissionOutcomeUnavailable}, outcome: "unavailable"},
	} {
		t.Run(row.name, func(t *testing.T) {
			permission := &fakeInputPermission{request: row.request, observed: row.observed}
			writer := &fakeInputWriter{}
			ctx := context.Background()
			if row.budget > 0 {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, row.budget)
				defer cancel()
			}
			stored, err := UploadInput(ctx, permission.client(), writer, InputImageProfile, "request-0123456789", "sha256:"+string(bytes.Repeat([]byte("a"), 64)), bytes.NewReader(data), int64(len(data)))
			if writer.writes != row.writes {
				t.Fatalf("%d writes, want %d (err %v)", writer.writes, row.writes, err)
			}
			var refused *InputPermissionError
			switch {
			case row.outcome == "" && (err != nil || stored.Size != int64(len(data))):
				t.Fatalf("stored %+v, %v", stored, err)
			case row.outcome != "" && (!errors.As(err, &refused) || refused.Outcome != row.outcome):
				t.Fatalf("err %v, want outcome %s", err, row.outcome)
			}
			if len(permission.requested) != 1 {
				t.Fatalf("%d requests", len(permission.requested))
			}
			selection := permission.requested[0].Selection
			if selection == nil || selection.Permission.Action != "abstraction.storage/content.write" || selection.Permission.ResourceProfile != rwire.LegacyExactResourceProfile ||
				selection.Selector.Kind != rwire.ResourceSelectorKindOne || string(selection.Selector.Target) != "input:image" {
				t.Fatalf("requested %+v", permission.requested[0])
			}
		})
	}
	// Security review 2026-11-22: PNG bytes under input:audio ask nothing
	// and write nothing; the question would grant nothing this upload uses.
	for profile, content := range map[string][]byte{InputAudioProfile: data, InputImageProfile: []byte("plain text")} {
		permission, writer := &fakeInputPermission{request: permitted}, &fakeInputWriter{}
		_, err := UploadInput(context.Background(), permission.client(), writer, profile, "request-0123456789", "sha256:"+string(bytes.Repeat([]byte("a"), 64)), bytes.NewReader(content), int64(len(content)))
		var refused *InputPermissionError
		if !errors.As(err, &refused) || refused.Outcome != "invalid" || len(permission.requested) != 0 || writer.writes != 0 {
			t.Fatalf("%q under %s: %v, %d requests, %d writes", content, profile, err, len(permission.requested), writer.writes)
		}
	}
	if _, err := UploadInput(context.Background(), (&fakeInputPermission{}).client(), &fakeInputWriter{}, "input:video", "request-0123456789", "sha256:x", bytes.NewReader(nil), 0); err == nil {
		t.Fatal("a profile other than input:image or input:audio was accepted")
	}
}
