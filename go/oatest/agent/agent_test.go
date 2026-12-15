package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openabstractions/abstraction-facade/go/abstraction/facade/applications"
	"github.com/openabstractions/abstraction-facade/go/abstraction/facade/appmodel"
	"github.com/openabstractions/abstraction-identity/testisolation/personfolders"
)

// exampleHelperVersion, set in the environment, makes this test binary the
// example integration's helper publishing that host version.
const exampleHelperVersion = "OA_AGENT_EXAMPLE_HOST_VERSION"

// exampleHelperBudget bounds one CheckHelper run when the test has no
// deadline: the example helper answers in milliseconds, and the margin covers
// starting a process on a loaded machine.
const exampleHelperBudget = time.Minute

func TestMain(m *testing.M) {
	if version, ok := os.LookupEnv(exampleHelperVersion); ok {
		serveExample(version)
		os.Exit(0)
	}
	// The tests reach abstraction-rights through the manifest package; their
	// per-user folders live in a temporary folder (personfolders.Main).
	os.Exit(personfolders.Main(m))
}

// serveExample is the example integration's helper: it publishes the host
// version in its connection context and answers wake with applied.
func serveExample(version string) {
	in, out := bufio.NewReader(os.Stdin), os.Stdout
	ref := appmodel.ContextRef{Instance: "example-1", Context: connectionContext, Epoch: "e1"}
	for {
		line, err := in.ReadBytes('\n')
		if err != nil {
			return
		}
		var call struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				Name string `json:"name"`
			} `json:"params"`
		}
		if json.Unmarshal(line, &call) != nil || call.ID == nil {
			continue
		}
		var result any = map[string]any{}
		switch call.Method {
		case "server/discover":
			result = map[string]any{"supportedVersions": []string{revision}}
		case "tools/call":
			var text []byte
			switch call.Params.Name {
			case "app_contexts":
				text = appmodel.EncodeEnvelopeAt(&appmodel.Envelope{Contexts: &appmodel.ContextPage{Outcome: appmodel.ReadingOutcomePage,
					Contexts: []appmodel.ContextEntry{{Context: ref, Title: "Connection", Revision: "r1"}}}}, 0)
			case "app_read":
				properties, _ := json.Marshal(map[string]string{hostVersionProperty: version})
				text = appmodel.EncodeEnvelopeAt(&appmodel.Envelope{Snapshot: &appmodel.ContextSnapshot{Outcome: appmodel.ReadingOutcomePage, Context: ref, Revision: "r1",
					Entities: []appmodel.Entity{{ID: hostEntity, Kind: hostEntity, Properties: string(properties)}}}}, 0)
			case wakeVerb:
				text = bytes.TrimSpace(applications.EncodeHostActivationResult(&applications.HostActivationResult{Outcome: applications.HostActivationOutcomeApplied}))
			}
			result = map[string]any{"structuredContent": json.RawMessage(text), "content": []map[string]string{{"type": "text", "text": string(text)}}}
		}
		frame, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": call.ID, "result": result})
		_, _ = out.Write(append(frame, '\n'))
	}
}

// exampleDocuments are the example integration's two documents in
// testdata/oa-example-integration.
func exampleDocuments(t *testing.T) ([]byte, []byte) {
	t.Helper()
	folder := filepath.Join("testdata", "oa-example-integration")
	app, err := os.ReadFile(filepath.Join(folder, "application-manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	panel, err := os.ReadFile(filepath.Join(folder, "panel-manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	// A Windows checkout may hold the files with CRLF line ends; the edits
	// below match LF text.
	crlf, lf := []byte("\r\n"), []byte("\n")
	return bytes.ReplaceAll(app, crlf, lf), bytes.ReplaceAll(panel, crlf, lf)
}

// The example integration's documents pass, and each part the agent
// contract names is required.
func TestExampleDocumentsConform(t *testing.T) {
	app, panel := exampleDocuments(t)
	docs, err := CheckDocuments(app, panel)
	if err != nil {
		t.Fatal(err)
	}
	if docs.Panel.AgentHost.Tested.Highest != "1.4" || !docs.Panel.Wake.LimitsHostTools {
		t.Fatalf("documents %+v", docs.Panel)
	}
	for name, edit := range map[string]func() ([]byte, []byte){
		"no wake verb": func() ([]byte, []byte) {
			return bytes.Replace(app, []byte(`"name": "wake"`), []byte(`"name": "nudge"`), 1), panel
		},
		"a wake payload without pointer": func() ([]byte, []byte) {
			return bytes.Replace(app, []byte(`"required":["context","pointer"]`), []byte(`"required":["context"]`), 1), panel
		},
		"a wake payload without chat": func() ([]byte, []byte) {
			return bytes.Replace(app, []byte(`,"chat":{"type":"object"}`), nil, 1), panel
		},
		"no connection.remove": func() ([]byte, []byte) {
			return bytes.Replace(app, []byte(`"class": "destroy"`), []byte(`"class": "edit"`), 1), panel
		},
		"no tested range": func() ([]byte, []byte) {
			return app, bytes.Replace(panel, []byte(`,
    "tested": {
      "lowest": "1.0",
      "highest": "1.4"
    }`), nil, 1)
		},
	} {
		a, p := edit()
		if bytes.Equal(a, app) && bytes.Equal(p, panel) {
			t.Fatalf("%s: the edit changed nothing", name)
		}
		if _, err := CheckDocuments(a, p); err == nil {
			t.Errorf("%s passed", name)
		}
	}
}

// The example helper, started as its HostRecipe says, publishes its host
// version and answers wake; a version in another form fails.
func TestExampleHelperConforms(t *testing.T) {
	app, panel := exampleDocuments(t)
	docs, err := CheckDocuments(app, panel)
	if err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(exampleHelperBudget)
	if d, ok := t.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	helper := func(version string) Helper {
		return Helper{Path: self, Args: docs.Application.Host.Arguments, Env: append(os.Environ(), exampleHelperVersion+"="+version)}
	}
	got, err := CheckHelper(ctx, docs, helper("1.2"), "chat-1", "wake-1")
	if err != nil {
		t.Fatal(err)
	}
	if got.HostVersion != "1.2" || got.Wake == nil || got.Wake.Outcome != applications.HostActivationOutcomeApplied {
		t.Fatalf("observed %+v", got)
	}
	if _, err := CheckHelper(ctx, docs, helper("one.two"), "chat-1", "wake-1"); err == nil || !strings.Contains(err.Error(), "host version form") {
		t.Fatalf("a malformed host version: %v", err)
	}
}
