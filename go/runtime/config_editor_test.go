package runtime

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	configwire "github.com/openabstractions/abstraction-config/go/abstraction/config"
	"github.com/openabstractions/abstraction-facade/go/client"
)

func TestResolvedConfigEditorSharesServiceOwnership(t *testing.T) {
	skipOnMacOS(t, whyListenerLifecycle)
	home := t.TempDir()
	for _, key := range []string{"HOME", "APPDATA", "XDG_CONFIG_HOME"} {
		t.Setenv(key, home)
	}
	t.Setenv("ProgramData", filepath.Join(home, "machine"))
	t.Setenv("ABSTRACTION_STORE", "host-run-value")
	o := jobOptions(t)
	h, _ := runJobRuntime(t, o)
	ctx, cancel := testContext(t)
	defer cancel()
	machine := fixtureMachine(t, o.Endpoint)
	editor, err := machine.ResolveConfigEditor(ctx, client.Requirements{})
	if err != nil {
		t.Fatal(err)
	}
	initial, err := editor.WithContext(ctx).ReadUser()
	if err != nil || initial.Values.Store != "" {
		t.Fatalf("user rung includes host override: %+v %v", initial, err)
	}
	values := initial.Values
	values.Off["paused-provider"] = "user choice"
	applied, err := editor.WithContext(ctx).ReplaceUser(initial.Revision, values)
	if err != nil || applied.Outcome != configwire.UserReplaceOutcomeApplied {
		t.Fatalf("selected editor did not apply: %+v %v", applied, err)
	}
	other, err := machine.ResolveConfigEditor(ctx, client.Requirements{})
	if err != nil {
		t.Fatal(err)
	}
	conflict, err := other.WithContext(ctx).ReplaceUser(initial.Revision, initial.Values)
	if err != nil || conflict.Outcome != configwire.UserReplaceOutcomeConflict {
		t.Fatalf("stale editor overwrote newer state: %+v %v", conflict, err)
	}
	reader, err := machine.ResolveConfigReader(ctx, client.Requirements{})
	if err != nil {
		t.Fatal(err)
	}
	effective, err := reader.WithContext(ctx).Read(configwire.RunOverrides{})
	if err != nil || effective.Off["paused-provider"] != "user choice" || effective.Store != "" {
		t.Fatalf("reader disagrees with service edit: %+v %v", effective, err)
	}
	h.config.Close()
	until := time.Now().Add(time.Second)
	for {
		_, err = machine.ResolveConfigEditor(ctx, client.Requirements{})
		var refusal *client.ResolutionError
		if errors.As(err, &refusal) && refusal.Status == "not_ready" {
			break
		}
		if time.Now().After(until) {
			t.Fatalf("stopped editor remained ready: %v", err)
		}
		time.Sleep(time.Millisecond)
	}
	if _, err := editor.WithContext(ctx).ReadUser(); err == nil {
		t.Fatal("stale binding still called stopped config host")
	}
	if _, err := machine.ResolveConfigReader(ctx, client.Requirements{}); err == nil {
		t.Fatal("reader outlived shared config listener")
	}
	if _, err := machine.ResolveJobAcceptance(ctx, client.Requirements{}); err != nil {
		t.Fatalf("config shutdown disabled jobs: %v", err)
	}
}
