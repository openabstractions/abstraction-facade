// Package agent is the integration side of the agent conformance. An
// integration's own test passes its two documents to CheckDocuments and its
// helper program to CheckHelper. The
// runtime side, registration through Connect, enrollment, a woken
// reply-only turn, no wake outside tested and removal, runs in core
// conformance on the example integration (conformance/agent).
//
// The package imports only the published facade module and the standard
// library, so an integration's workflow runs it with GOWORK=off.
package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"sync"

	downloadrequest "github.com/openabstractions/abstraction-download/go/abstraction/download/request"
	"github.com/openabstractions/abstraction-facade/go/abstraction/facade/applications"
	"github.com/openabstractions/abstraction-facade/go/abstraction/facade/appmodel"
	registrationwire "github.com/openabstractions/abstraction-facade/go/abstraction/facade/registration"
	"github.com/openabstractions/abstraction-facade/go/manifest"
)

// The names the agent contract fixes.
const (
	wakeVerb            = "wake"
	connectionContext   = "connection"
	hostEntity          = "host"
	hostVersionProperty = "host_version"
	connectionUpdate    = "connection.update"
	connectionRemove    = "connection.remove"
)

// revision is the MCP revision the runtime starts an integration's helper
// with.
const revision = "2026-07-28"

// Integration is an integration's two declarations as CheckDocuments read
// them.
type Integration struct {
	Application *registrationwire.Manifest
	Panel       *registrationwire.PanelManifest
}

// CheckDocuments checks an integration's application manifest and Panel
// manifest against the agent contract. The runtime's owners decide requested
// resources, files and the server at Register; this check accepts them.
func CheckDocuments(application, panel []byte) (Integration, error) {
	owners := manifest.ManifestOwners{
		ValidateServer:  func(*registrationwire.Manifest) error { return nil },
		PrepareResource: func(string, string) (bool, error) { return false, nil },
		KnownModality:   func(string) bool { return true },
		ValidateFile:    func(*downloadrequest.Request) error { return nil },
	}
	app, err := manifest.ParseApplicationManifest(application, owners)
	if err != nil {
		return Integration{}, fmt.Errorf("application manifest: %w", err)
	}
	if app.Host.ReadinessDeadlineMs <= 0 {
		return Integration{}, errors.New("application manifest: no host recipe starts the helper")
	}
	classes := map[string]appmodel.CommandClass{}
	for _, c := range app.Offers.Commands {
		classes[c.Name] = c.Class
	}
	if classes[connectionUpdate] != appmodel.CommandClassEdit {
		return Integration{}, errors.New("application manifest: connection.update is not offered with class edit")
	}
	if classes[connectionRemove] != appmodel.CommandClassDestroy {
		return Integration{}, errors.New("application manifest: connection.remove is not offered with class destroy")
	}
	var wake *registrationwire.ActivationVerb
	for i := range app.Verbs {
		if app.Verbs[i].Name == wakeVerb {
			wake = &app.Verbs[i]
		}
	}
	if wake == nil {
		return Integration{}, errors.New("application manifest: no wake verb")
	}
	if err := manifest.ValidateApplicationSchema([]byte(wake.InputSchema), []byte(`{"context":"chat","pointer":"wake"}`)); err != nil {
		return Integration{}, fmt.Errorf("application manifest: the wake verb refuses {context, pointer}: %w", err)
	}
	if err := manifest.ValidateApplicationSchema([]byte(wake.InputSchema), []byte(`{"context":"chat","pointer":"wake","chat":{"chat_id":"chat-1"}}`)); err != nil {
		return Integration{}, fmt.Errorf("application manifest: the wake verb refuses {context, pointer, chat}: %w", err)
	}
	for _, partial := range []string{`{"context":"chat"}`, `{"pointer":"wake"}`} {
		if manifest.ValidateApplicationSchema([]byte(wake.InputSchema), []byte(partial)) == nil {
			return Integration{}, errors.New("application manifest: the wake verb takes a payload without both context and pointer")
		}
	}
	// The documents are checked as written for every system. Parsing for
	// the running system would leave out a host whose signer only another
	// system checks.
	if len(panel) > manifest.MaxPanelManifestBytes {
		return Integration{}, errors.New("panel manifest: panel:size")
	}
	p, err := registrationwire.DecodePanelManifest(panel)
	if err == nil {
		err = manifest.ValidatePanelManifest(p, app.Name, app.Offers.Commands)
	}
	if err != nil {
		return Integration{}, fmt.Errorf("panel manifest: %w", err)
	}
	agents := 0
	if p.Panel != nil {
		for _, s := range p.Panel.Sections {
			if s.Kind == registrationwire.PanelSectionKindAgent {
				agents++
			}
		}
	}
	switch {
	case agents != 1:
		return Integration{}, fmt.Errorf("panel manifest: %d agent sections, want one", agents)
	case p.AgentHost == nil || p.AgentHost.Tested == nil:
		return Integration{}, errors.New("panel manifest: agent_host declares no tested range")
	case p.Wake == nil:
		return Integration{}, errors.New("panel manifest: no wake declaration")
	}
	return Integration{Application: app, Panel: p}, nil
}

// Helper is an integration's helper program as its HostRecipe starts it.
type Helper struct {
	// Path is the helper image; Args are the recipe's arguments.
	Path string
	Args []string
	// Dir and Env, when set, are the process's working folder and
	// environment, for a fixture host home.
	Dir string
	Env []string
}

// Observed is what the helper published and answered.
type Observed struct {
	// HostVersion is the published host_version, empty when unread.
	HostVersion string
	// Wake is the helper's answer to the wake call.
	Wake *applications.HostActivationResult
}

// CheckHelper starts the helper as the runtime does and checks it from the
// helper's side: its connection context publishes entity host with a string
// host_version, empty or in the host version form, and the wake verb takes {context, pointer} and answers a HostActivationResult.
// docs are CheckDocuments' result, chat and pointer the wake payload, and
// ctx bounds the whole check.
func CheckHelper(ctx context.Context, docs Integration, h Helper, chat, pointer string) (Observed, error) {
	if _, bounded := ctx.Deadline(); !bounded {
		return Observed{}, errors.New("helper: the check needs a deadline")
	}
	c, err := start(ctx, h)
	if err != nil {
		return Observed{}, err
	}
	defer c.close()
	if err := c.discover(ctx); err != nil {
		return Observed{}, err
	}
	var out Observed
	if out.HostVersion, err = c.hostVersion(ctx, docs.Application.Name); err != nil {
		return out, err
	}
	if out.HostVersion != "" && !manifest.ValidHostVersion(out.HostVersion) {
		return out, fmt.Errorf("helper: host_version %q is not in the host version form", out.HostVersion)
	}
	payload, _ := json.Marshal(map[string]string{"context": chat, "pointer": pointer})
	text, err := c.tool(ctx, docs.Application.Name, wakeVerb, payload)
	if err != nil {
		return out, err
	}
	if out.Wake, err = applications.DecodeHostActivationResult(text); err != nil {
		return out, fmt.Errorf("helper: the wake answer is no HostActivationResult: %w", err)
	}
	return out, nil
}

// client is one MCP session over the helper's standard input and output,
// newline-delimited JSON-RPC as the runtime's owned session speaks it.
type client struct {
	cmd  *exec.Cmd
	in   io.WriteCloser
	out  *bufio.Reader
	next int
	mu   sync.Mutex
}

func start(ctx context.Context, h Helper) (*client, error) {
	cmd := exec.CommandContext(ctx, h.Path, h.Args...)
	cmd.Dir, cmd.Env = h.Dir, h.Env
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("helper: %w", err)
	}
	return &client{cmd: cmd, in: in, out: bufio.NewReaderSize(out, 1<<20)}, nil
}

func (c *client) close() {
	_ = c.in.Close()
	_ = c.cmd.Wait()
}

func meta() map[string]any {
	return map[string]any{"io.modelcontextprotocol/protocolVersion": revision, "io.modelcontextprotocol/clientCapabilities": map[string]any{},
		"org.openabstractions/appmodel": map[string]any{"extensions": []string{"detail"}}}
}

// exchange sends one request and reads lines until its answer, skipping
// notifications.
func (c *client) exchange(ctx context.Context, method string, params any) (json.RawMessage, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.next++
	id := "check-" + strconv.Itoa(c.next)
	frame, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	if err != nil {
		return nil, err
	}
	if _, err := c.in.Write(append(frame, '\n')); err != nil {
		return nil, fmt.Errorf("helper: %s: %w", method, err)
	}
	type answer struct {
		line []byte
		err  error
	}
	for {
		read := make(chan answer, 1)
		go func() {
			line, err := c.out.ReadBytes('\n')
			read <- answer{line, err}
		}()
		var a answer
		select {
		case a = <-read:
		case <-ctx.Done():
			return nil, fmt.Errorf("helper: %s: %w", method, ctx.Err())
		}
		if a.err != nil {
			return nil, fmt.Errorf("helper: %s: %w", method, a.err)
		}
		var reply struct {
			ID     *string         `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(bytes.TrimSpace(a.line), &reply); err != nil {
			return nil, fmt.Errorf("helper: %s: a frame that is not JSON-RPC: %w", method, err)
		}
		if reply.ID == nil || *reply.ID != id {
			continue
		}
		if reply.Error != nil {
			return nil, fmt.Errorf("helper: %s: %s", method, reply.Error.Message)
		}
		return reply.Result, nil
	}
}

func (c *client) discover(ctx context.Context) error {
	result, err := c.exchange(ctx, "server/discover", map[string]any{"_meta": meta()})
	if err != nil {
		return err
	}
	var reply struct {
		Supported []string `json:"supportedVersions"`
	}
	if json.Unmarshal(result, &reply) != nil {
		return errors.New("helper: server/discover answered no supportedVersions")
	}
	for _, v := range reply.Supported {
		if v == revision {
			_, err := c.exchange(ctx, "subscriptions/listen", map[string]any{"_meta": meta(), "notifications": map[string]bool{"toolsListChanged": true, "resourcesListChanged": true}})
			return err
		}
	}
	return fmt.Errorf("helper: MCP revision %s is not supported", revision)
}

// tool calls one tool and returns the canonical text the answer carries.
func (c *client) tool(ctx context.Context, application, name string, arguments []byte) ([]byte, error) {
	result, err := c.exchange(ctx, "tools/call", map[string]any{"name": name, "arguments": json.RawMessage(arguments), "_meta": meta()})
	if err != nil {
		return nil, err
	}
	var reply struct {
		Structured json.RawMessage `json:"structuredContent"`
		IsError    bool            `json:"isError"`
		Content    []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if json.Unmarshal(result, &reply) != nil || len(reply.Structured) == 0 || len(reply.Content) != 1 || reply.Content[0].Type != "text" {
		return nil, fmt.Errorf("helper: %s of %s answered no structured content with one text", name, application)
	}
	return []byte(reply.Content[0].Text), nil
}

// hostVersion reads property host_version of entity host in context
// connection.
func (c *client) hostVersion(ctx context.Context, application string) (string, error) {
	text, err := c.tool(ctx, application, "app_contexts", []byte(`{}`))
	if err != nil {
		return "", err
	}
	env, err := appmodel.DecodeEnvelope(text)
	if err != nil || env.Contexts == nil || env.Contexts.Outcome != appmodel.ReadingOutcomePage {
		return "", errors.New("helper: app_contexts answered no context page")
	}
	var ref *appmodel.ContextRef
	for i := range env.Contexts.Contexts {
		if env.Contexts.Contexts[i].Context.Context == connectionContext {
			ref = &env.Contexts.Contexts[i].Context
		}
	}
	if ref == nil {
		return "", errors.New("helper: no connection context")
	}
	text, err = c.tool(ctx, application, "app_read", appmodel.EncodeReadRequestAt(&appmodel.ReadRequest{Context: *ref, Entities: []string{hostEntity}, Limit: 1}, 0))
	if err != nil {
		return "", err
	}
	env, err = appmodel.DecodeEnvelope(text)
	if err != nil || env.Snapshot == nil || env.Snapshot.Outcome != appmodel.ReadingOutcomePage {
		return "", errors.New("helper: app_read of connection answered no page")
	}
	for _, entity := range env.Snapshot.Entities {
		if entity.ID != hostEntity {
			continue
		}
		var properties map[string]json.RawMessage
		var version string
		if json.Unmarshal([]byte(entity.Properties), &properties) != nil || json.Unmarshal(properties[hostVersionProperty], &version) != nil {
			return "", errors.New("helper: entity host has no string host_version")
		}
		return version, nil
	}
	return "", errors.New("helper: the connection context has no entity host")
}
