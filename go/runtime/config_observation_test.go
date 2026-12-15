package runtime

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	casapi "github.com/openabstractions/abstraction-cas/go/api"
	config "github.com/openabstractions/abstraction-config/go"
	wire "github.com/openabstractions/abstraction-config/go/abstraction/config"
	"github.com/openabstractions/abstraction-facade/go/client"
)

func TestResolvedConfigObservationComposition(t *testing.T) {
	if programProofUnavailable() {
		t.Skip("current Program proof limitation")
	}
	options := jobOptions(t)
	options.ConfigStore = casapi.BoundedFileStore{MaxBytes: config.MaxUserFileBytes}
	options.ConfigUserKey = filepath.Join(t.TempDir(), "selected-state")
	// The source fails to start while broken; the host retries until it starts.
	var source struct {
		sync.Mutex
		changes chan struct{}
		broken  bool
	}
	source.changes = make(chan struct{}, 1)
	options.ConfigObservationSource = func(context.Context) (<-chan struct{}, func(), error) {
		source.Lock()
		defer source.Unlock()
		if source.broken {
			return nil, nil, errors.New("notification source unavailable")
		}
		return source.changes, func() {}, nil
	}
	changes := source.changes
	_, stop := runJobRuntime(t, options)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	m := fixtureMachine(t, options.Endpoint)
	observer, err := m.ResolveConfigObserver(ctx, client.Requirements{})
	if err != nil {
		t.Fatal(err)
	}
	first, err := observer.WithContext(ctx).Observe(wire.RunOverrides{}, "", 0)
	if err != nil || first.Outcome.String() != "snapshot" || first.Snapshot == nil {
		t.Fatal(first, err)
	}
	editor, err := m.ResolveConfigEditor(ctx, client.Requirements{})
	if err != nil {
		t.Fatal(err)
	}
	current, err := editor.WithContext(ctx).ReadUser()
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"intermediate", "latest"} {
		current.Values.Store = value
		result, e := editor.WithContext(ctx).ReplaceUser(current.Revision, current.Values)
		if e != nil || result.Outcome.String() != "applied" {
			t.Fatal(result, e)
		}
		current = result.Snapshot
	}
	changes <- struct{}{}
	next, err := observer.WithContext(ctx).Observe(wire.RunOverrides{}, first.Cursor, 1000)
	if err != nil || next.Snapshot == nil || next.Snapshot.Store != "latest" {
		t.Fatal(next, err)
	}
	short, endWait := context.WithTimeout(ctx, 15*time.Millisecond)
	_, err = observer.WithContext(short).Observe(wire.RunOverrides{}, next.Cursor, 1000)
	endWait()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("wait budget", err)
	}
	source.Lock()
	source.broken = true
	source.Unlock()
	close(changes)
	for {
		_, err = m.ResolveConfigObserver(ctx, client.Requirements{})
		var refused *client.ResolutionError
		if errors.As(err, &refused) && refused.Status == "not_ready" {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("failed observer remained ready", err)
		case <-time.After(time.Millisecond):
		}
	}
	failure, err := observer.WithContext(ctx).Observe(wire.RunOverrides{}, next.Cursor, 0)
	if err != nil || failure.Outcome.String() != "unavailable" {
		t.Fatal(failure, err)
	}
	if _, err := m.ResolveConfigEditor(ctx, client.Requirements{}); err != nil {
		t.Fatal("observer failure disabled editing", err)
	}
	if _, err := m.ResolveJobAcceptance(ctx, client.Requirements{}); err != nil {
		t.Fatal("observer failure disabled jobs", err)
	}
	// Once the source starts again the observer is ready without a restart.
	source.Lock()
	source.broken, source.changes = false, make(chan struct{}, 1)
	source.Unlock()
	for {
		if _, err = m.ResolveConfigObserver(ctx, client.Requirements{}); err == nil {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("restarted source left the observer not ready", err)
		case <-time.After(5 * time.Millisecond):
		}
	}
	stop()
	_, stop = runJobRuntime(t, options)
	defer stop()
	observer, err = m.ResolveConfigObserver(ctx, client.Requirements{})
	if err != nil {
		t.Fatal(err)
	}
	gap, err := observer.WithContext(ctx).Observe(wire.RunOverrides{}, next.Cursor, 0)
	if err != nil || gap.Outcome.String() != "gap" || gap.Snapshot != nil {
		t.Fatal(gap, err)
	}
	recovered, err := observer.WithContext(ctx).Observe(wire.RunOverrides{}, "", 0)
	if err != nil || recovered.Snapshot == nil || recovered.Snapshot.Store != "latest" {
		t.Fatal(recovered, err)
	}
}

func TestConfigRuntimeRequiresMatchingObservationSource(t *testing.T) {
	if programProofUnavailable() {
		t.Skip("current Program proof limitation")
	}
	options := jobOptions(t)
	options.ConfigStore = casapi.BoundedFileStore{MaxBytes: config.MaxUserFileBytes}
	options.ConfigUserKey = filepath.Join(t.TempDir(), "selected-state")
	_, stop := runJobRuntime(t, options)
	defer stop()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	m := fixtureMachine(t, options.Endpoint)
	if _, err := m.ResolveConfigObserver(ctx, client.Requirements{}); err == nil {
		t.Fatal("custom store inherited native observation")
	}
	if _, err := m.ResolveConfigEditor(ctx, client.Requirements{}); err != nil {
		t.Fatal(err)
	}
}
