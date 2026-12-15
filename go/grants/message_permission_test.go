package grants

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/openabstractions/abstraction-facade/go/abstraction/facade/applications"
	rights "github.com/openabstractions/abstraction-rights/go"
	wire "github.com/openabstractions/abstraction-rights/go/abstraction/rights/api"
)

func testMessageAgent(t *testing.T, name string) applications.CapturedAgentApplication {
	return applications.CapturedAgentApplication{Name: name, Program: filepath.Join(t.TempDir(), name+".exe"), FileKey: name + "-key", EnrollmentRevision: name + "-revision"}
}

func TestMessagePermissionProfileIsOneOnlyAndCaptureCannotBeRequested(t *testing.T) {
	catalog, err := SelectorPermissionDefinitions(SelectorServices{})
	if err != nil {
		t.Fatal(err)
	}
	key := wire.PermissionKey{Action: ApplicationMessageAction, ResourceProfile: AgentMessageResourceProfile}
	d, ok := catalog.SelectorDefinition(key)
	if !ok || len(d.SupportedSelectors) != 1 || d.SupportedSelectors[0] != wire.ResourceSelectorKindOne || len(d.FirstUseSelectors) != 1 {
		t.Fatal(d)
	}
	public := applications.EncodeNamedApplicationTarget(&applications.NamedApplicationTarget{Name: "receiver"})
	selection := wire.PermissionSelection{Permission: key, Selector: wire.ResourceSelector{Kind: wire.ResourceSelectorKindOne, Target: public}}
	if _, err := catalog.PrepareSelection(selection); err != nil {
		t.Fatal(err)
	}
	selection.Selector.Kind = wire.ResourceSelectorKindAll
	selection.Selector.Target = nil
	if _, err := catalog.PrepareSelection(selection); err == nil {
		t.Fatal("All admitted")
	}
	sender, receiver := testMessageAgent(t, "sender"), testMessageAgent(t, "receiver")
	permission, err := AgentMessagePermission(wire.Subject{Account: "account", Program: sender.Program}, sender, []applications.CapturedAgentApplication{receiver})
	if err != nil {
		t.Fatal(err)
	}
	if !catalog.ValidPermissionEffect(permission.Effect) {
		t.Fatal("stored native effect invalid")
	}
	if _, err := catalog.PrepareSelection(permission.Effect.Selections[0]); err == nil {
		t.Fatal("caller supplied native capture")
	}
	projected, _, ok := AgentMessageLegacyEffect(permission.Effect)
	if !ok || projected.Selections[0].Permission.ResourceProfile != rights.LegacyExactResourceProfile || string(projected.Selections[0].Selector.Target) != `"app:receiver"` {
		t.Fatal(projected, ok)
	}
	permission.Effect.Subject.Program = receiver.Program
	if _, _, ok := AgentMessageLegacyEffect(permission.Effect); ok {
		t.Fatal("different beneficiary projected")
	}
}

// One sender asks once for every receiver; each pair projects to its own
// exact rule, so each is stored and removable on its own.
func TestMessagePermissionOneQuestionNamesEveryReceiver(t *testing.T) {
	catalog, err := SelectorPermissionDefinitions(SelectorServices{})
	if err != nil {
		t.Fatal(err)
	}
	sender := testMessageAgent(t, "oa-codex-integration")
	opencode, claude := testMessageAgent(t, "oa-opencode-integration"), testMessageAgent(t, "oa-claude-integration")
	subject := wire.Subject{Account: "account", Program: sender.Program}
	both, err := AgentMessagePermission(subject, sender, []applications.CapturedAgentApplication{opencode, claude})
	if err != nil {
		t.Fatal(err)
	}
	if !catalog.ValidPermissionEffect(both.Effect) || len(both.Effect.Selections) != 2 || len(both.Display.Selections) != 2 {
		t.Fatal("two receivers are not one valid effect", both)
	}
	reordered, err := AgentMessagePermission(subject, sender, []applications.CapturedAgentApplication{claude, opencode})
	if err != nil || reordered.Digest != both.Digest {
		t.Fatal("the receiver order changed the question", err)
	}
	projected, captured, ok := AgentMessageLegacyEffect(both.Effect)
	if !ok || len(projected.Selections) != 2 || len(captured) != 2 {
		t.Fatal(projected, captured, ok)
	}
	for i, want := range []string{`"app:oa-claude-integration"`, `"app:oa-opencode-integration"`} {
		if got := projected.Selections[i]; string(got.Selector.Target) != want || got.Permission.Action != ApplicationMessageAction || got.Permission.ResourceProfile != rights.LegacyExactResourceProfile {
			t.Fatal(i, got)
		}
	}
	for i, v := range captured {
		if v.Sender != sender || both.Display.Selections[i].Target != v.Receiver.Name {
			t.Fatal("display and captures disagree", i, v)
		}
	}
	names, ok := AgentMessageReceivers(both.Effect)
	if !ok || len(names) != 2 {
		t.Fatal(names)
	}
	if _, err := AgentMessagePermission(subject, sender, []applications.CapturedAgentApplication{claude, claude}); err == nil {
		t.Fatal("a receiver named twice")
	}
	if _, err := AgentMessagePermission(subject, sender, nil); err == nil {
		t.Fatal("a question naming nobody")
	}
	// The sender as its own receiver is the same-app direction only for the
	// identical capture (TestMessagePermissionSelfPairOnlyIdentical).
	replaced := sender
	replaced.FileKey = "replaced-image"
	if _, err := AgentMessagePermission(subject, sender, []applications.CapturedAgentApplication{replaced}); err == nil {
		t.Fatal("the sender's other image named as its receiver")
	}
	// Two selections from different senders never project.
	other := testMessageAgent(t, "other")
	mixed, err := AgentMessagePermission(wire.Subject{Account: "account", Program: other.Program}, other, []applications.CapturedAgentApplication{claude})
	if err != nil {
		t.Fatal(err)
	}
	forged := both.Effect
	forged.Selections = append(append([]wire.PermissionSelection{}, both.Effect.Selections[0]), mixed.Effect.Selections[0])
	if _, _, ok := AgentMessageLegacyEffect(forged); ok {
		t.Fatal("two senders projected")
	}
	// The reverse direction is its own question with its own subject.
	reverse, err := AgentMessagePermission(wire.Subject{Account: "account", Program: claude.Program}, claude, []applications.CapturedAgentApplication{sender})
	if err != nil || reverse.Digest == both.Digest || reverse.Effect.Subject.Program != claude.Program {
		t.Fatal("reverse direction", err)
	}
	if projected, _, _ := AgentMessageLegacyEffect(reverse.Effect); string(projected.Selections[0].Selector.Target) != `"app:oa-codex-integration"` {
		t.Fatal(projected)
	}
}

func TestMessagePermissionWords(t *testing.T) {
	for _, c := range []struct {
		receivers                     []string
		title, body, allowed, refused string
	}{
		{[]string{"OpenCode"}, "Allow Codex to send tasks to OpenCode's chats?", "It can read and answer them. It asks you before it works on them with all its tools.",
			"Codex can send messages to OpenCode.", "Codex can't send messages to OpenCode."},
		{[]string{"Claude", "OpenCode"}, "Allow Codex to send tasks to Claude's and OpenCode's chats?", "They can read and answer them. Each asks you before it works on them with all its tools.",
			"Codex can send messages to Claude and OpenCode.", "Codex can't send messages to Claude and OpenCode."},
		{[]string{"Claude", "OpenCode", "Gemini"}, "Allow Codex to send tasks to Claude's, OpenCode's and Gemini's chats?", "They can read and answer them. Each asks you before it works on them with all its tools.",
			"Codex can send messages to Claude, OpenCode and Gemini.", "Codex can't send messages to Claude, OpenCode and Gemini."},
	} {
		if got := MessagePermissionQuestion("Codex", c.receivers); got != c.title {
			t.Fatal(got)
		}
		if got := MessagePermissionBody(c.receivers); got != c.body {
			t.Fatal(got)
		}
		if got := MessagePermissionAnswered("Codex", c.receivers, true); got != c.allowed {
			t.Fatal(got)
		}
		if got := MessagePermissionAnswered("Codex", c.receivers, false); got != c.refused {
			t.Fatal(got)
		}
	}
	if got := MessagePermissionDetails([]string{"Claude", "OpenCode"}); got != "Claude and OpenCode receive the tasks in their own chats. You can remove each one in Permissions." {
		t.Fatal(got)
	}
	if got := MessagePermissionRow("Codex", "OpenCode"); got != "Codex can send messages to OpenCode" {
		t.Fatal(got)
	}
	if got := MessagePermissionRemoved("Codex", "OpenCode"); got != "Codex can no longer send messages to OpenCode." {
		t.Fatal(got)
	}
	for _, words := range []string{MessagePermissionQuestion("Codex", []string{"OpenCode"}), MessagePermissionBody([]string{"OpenCode"})} {
		for _, gone := range []string{"One:", "send requests", "(not registered)", "Only you can allow this direction"} {
			if strings.Contains(words, gone) {
				t.Fatal(words)
			}
		}
	}
}

func TestMessagePermissionRefusesOversizedCaptureBeforeEncoding(t *testing.T) {
	base := applications.CapturedAgentApplication{Name: "sender", Program: filepath.Join(t.TempDir(), "sender.exe"), FileKey: "sender-key", EnrollmentRevision: "sender-revision"}
	receiver := base
	receiver.Name, receiver.FileKey = "receiver", "receiver-key"
	for _, change := range []func(*applications.CapturedAgentApplication){
		func(v *applications.CapturedAgentApplication) { v.Name = strings.Repeat("a", 65) },
		func(v *applications.CapturedAgentApplication) { v.Program = strings.Repeat("a", 4097) },
		func(v *applications.CapturedAgentApplication) { v.FileKey = strings.Repeat("a", 1025) },
		func(v *applications.CapturedAgentApplication) { v.EnrollmentRevision = strings.Repeat("a", 257) },
	} {
		capture := base
		change(&capture)
		if _, err := AgentMessagePermission(wire.Subject{Account: "account", Program: capture.Program}, capture, []applications.CapturedAgentApplication{receiver}); err == nil {
			t.Fatal("oversized capture accepted")
		}
	}
}

// S3 (architect ruling 2026-11-09): the same-app direction is a self pair
// whose two captures are one identical agent. Every other pair sharing a
// name or an image still refuses.
func TestMessagePermissionSelfPairOnlyIdentical(t *testing.T) {
	catalog, err := SelectorPermissionDefinitions(SelectorServices{})
	if err != nil {
		t.Fatal(err)
	}
	self := testMessageAgent(t, "claude")
	subject := wire.Subject{Account: "account", Program: self.Program}
	permission, err := AgentMessagePermission(subject, self, []applications.CapturedAgentApplication{self})
	if err != nil || !catalog.ValidPermissionEffect(permission.Effect) {
		t.Fatal("same-app self pair", err)
	}
	projected, captured, ok := AgentMessageLegacyEffect(permission.Effect)
	if !ok || len(captured) != 1 || string(projected.Selections[0].Selector.Target) != `"app:claude"` {
		t.Fatal(projected, captured, ok)
	}
	otherImage := self
	otherImage.FileKey = "other-key"
	otherName := self
	otherName.Name = "claude-copy"
	otherRevision := self
	otherRevision.EnrollmentRevision = "other-revision"
	for _, receiver := range []applications.CapturedAgentApplication{otherImage, otherName, otherRevision} {
		if _, err := AgentMessagePermission(subject, self, []applications.CapturedAgentApplication{receiver}); err == nil {
			t.Fatal("a mixed self pair was admitted", receiver)
		}
	}
}
