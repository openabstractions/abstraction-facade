package runtime

import (
	"errors"
	"fmt"
	logwire "github.com/openabstractions/abstraction-logging/go/abstraction/logging"
	logstore "github.com/openabstractions/abstraction-logging/go/service/store"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	configwire "github.com/openabstractions/abstraction-config/go/abstraction/config"
	"github.com/openabstractions/abstraction-facade/go-core/resolverhost"
	wire "github.com/openabstractions/abstraction-facade/go/abstraction/facade"
	client "github.com/openabstractions/abstraction-facade/go/client"
)

type sink struct {
	records          chan logstore.Record
	entered, release chan struct{}
}

func (s sink) Write(r logstore.Record) error {
	if r.Msg == "blocked" {
		close(s.entered)
		<-s.release
	}
	s.records <- r
	return nil
}

// The Darwin runtime uses XPC. A fixture on Unix sockets there asserts the
// pid refusal of ruling 11 before exercising stream-only behavior.
func assertDarwinNativeSocketRefusal(t *testing.T, options Options) bool {
	t.Helper()
	if !afUnixOnDarwin(options.Endpoint) {
		return false
	}
	h, err := Listen(options)
	if h != nil {
		h.Close()
		t.Fatal("insufficiently proven caller created a runtime")
	}
	assertPIDRefusal(t, err)
	for _, path := range []string{options.Endpoint, options.Endpoint + ".lock"} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("proof refusal created resolver artifact %q: %v", path, err)
		}
	}
	t.Skip("native Darwin sockets refuse Program at startup; installed XPC behavior has separate proof")
	return true
}

func TestResolvedRuntime(t *testing.T) {
	dir, err := os.MkdirTemp("", "oa-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	endpoint := func(name string) string {
		if runtime.GOOS == "windows" {
			return fmt.Sprintf(`\\.\pipe\oa-runtime-test-%d-%s`, time.Now().UnixNano(), name)
		}
		return filepath.Join(dir, name+".sock")
	}
	out := sink{make(chan logstore.Record, 4), make(chan struct{}), make(chan struct{})}
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(out.release) }) }
	options := Options{Endpoint: endpoint("runtime"), LogEndpoint: endpoint("selected-log"), ConfigEndpoint: endpoint("selected-config"), Sink: out}
	if assertDarwinNativeSocketRefusal(t, options) {
		return
	}
	h, err := Listen(options)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := testContext(t)
	done := make(chan error, 1)
	go func() { done <- h.Serve(ctx) }()
	defer func() {
		release()
		cancel()
		h.Close()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(time.Second):
			t.Error("runtime did not stop")
		}
	}()
	m := fixtureMachine(t, options.Endpoint)
	log, err := m.ResolveLoggingSink(ctx, client.Requirements{})
	if err != nil {
		t.Fatal(err)
	}
	if err := log.Write(logRecord(20, "selected endpoint", nil)); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-out.records:
		if r.Msg != "selected endpoint" {
			t.Fatalf("wrong record: %+v", r)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	config, err := m.ResolveConfigReader(ctx, client.Requirements{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = config.Read(configwire.RunOverrides{}); err != nil {
		t.Fatal(err)
	}
	if probe := os.Getenv("OA_CPP_RESOLUTION_PROBE"); probe != "" {
		output, err := exec.CommandContext(ctx, probe, "--runtime", options.Endpoint).CombinedOutput()
		if err != nil {
			t.Fatalf("C++ installed consumer: %v\n%s", err, output)
		}
		select {
		case record := <-out.records:
			if record.Msg != "cpp-resolved-log" {
				t.Fatalf("C++ delivered wrong record: %+v", record)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		t.Logf("installed C++ consumer → Go runtime: %s", output)
	} else {
		t.Log("C++ consumer not requested; this run verifies Go runtime clients only")
	}
	_, err = m.ResolveRouter(ctx, client.Requirements{})
	var refused *client.ResolutionError
	if !errors.As(err, &refused) || refused.Status != client.ResolutionErrorStatus(wire.ResolutionStatusUnavailable.String()) {
		t.Fatalf("missing router: %v", err)
	}
	_, err = m.ResolveLoggingSink(ctx, client.Requirements{Guarantees: []string{"not-promised"}})
	if !errors.As(err, &refused) || refused.Status != client.ResolutionErrorStatus(wire.ResolutionStatusUnmetRequirements.String()) {
		t.Fatalf("weakened demands: %v", err)
	}
	// Keep the installed binding stable: a stopped provider is not replaced by
	// another provider or a local file sink, while the config sibling still works.
	blockedCall := make(chan error, 1)
	go func() { blockedCall <- log.Write(logRecord(20, "blocked", nil)) }()
	select {
	case <-out.entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	h.logging.Close()
	deadline := time.Now().Add(time.Second)
	for {
		_, err = m.ResolveLoggingSink(ctx, client.Requirements{})
		if errors.As(err, &refused) && refused.Status == client.ResolutionErrorStatus(wire.ResolutionStatusNotReady.String()) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("stopped host still ready: %v", err)
		}
		time.Sleep(time.Millisecond)
	}
	select {
	case err := <-blockedCall:
		if err == nil {
			t.Fatal("write blocked at close completed")
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := log.Write(logRecord(20, "must fail", nil)); err == nil {
		t.Fatal("stale binding succeeded")
	}
	if _, err = config.Read(configwire.RunOverrides{}); err != nil {
		t.Fatal(err)
	}
	release()
	if err := h.resolver.Update(nil); err == nil {
		t.Fatal("accepted nil catalogue")
	}
	if _, err := resolverhost.Listen(endpoint("invalid"), nil, nil); err == nil {
		t.Fatal("accepted missing policy")
	}
}

// logRecord is one record as a writer sends it to sink@1, with the writer's
// unverified self claim.
func logRecord(level int64, msg string, attrs map[string]string) logwire.Record {
	return logwire.Record{Schema: 1, Time: logwire.FormatTimestamp(time.Now()), Level: level, Msg: msg, Attrs: attrs,
		Identity: []logwire.Attestation{{By: "self", UID: -1, GID: -1, PID: -1}}}
}
