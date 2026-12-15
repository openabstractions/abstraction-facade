package grants

import (
	"bytes"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	asks "github.com/openabstractions/abstraction-asks/go"
	askswire "github.com/openabstractions/abstraction-asks/go/abstraction/asks/api"
	"github.com/openabstractions/abstraction-facade/go/abstraction/facade/applications"
	identity "github.com/openabstractions/abstraction-identity"
	rights "github.com/openabstractions/abstraction-rights/go"
	rightswire "github.com/openabstractions/abstraction-rights/go/abstraction/rights/api"
)

const AgentMessageResourceProfile = "abstraction.facade/named-agent-message@1"

// MaxAgentMessageReceivers bounds one sender's question: every receiver is
// one selection of the retained effect.
const MaxAgentMessageReceivers = asks.MaxPermissionSelections

var agentApplicationName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// DecodeNamedApplicationTarget accepts only the public name document. Captured
// image/revision fields are a different generated record and are refused here.
func DecodeNamedApplicationTarget(raw []byte) (string, error) {
	if len(raw) > 256 {
		return "", errors.New("facade: application target too large")
	}
	v, err := applications.DecodeNamedApplicationTarget(raw)
	if err != nil || !agentApplicationName.MatchString(v.Name) {
		return "", errors.New("facade: invalid application target")
	}
	return v.Name, nil
}

func messageResourceName(raw []byte) (string, error) {
	if name, err := DecodeNamedApplicationTarget(raw); err == nil {
		return name, nil
	}
	v, err := DecodeAgentMessageResource(raw)
	return v.Receiver.Name, err
}

// AgentMessagePermission is called only with the Facade's native captures. It
// asks once for the sender to message every given receiver: one selection per
// receiver, each its own per-pair rule once allowed.
func AgentMessagePermission(subject rightswire.Subject, sender applications.CapturedAgentApplication, receivers []applications.CapturedAgentApplication) (asks.TypedPermission, error) {
	invalid := errors.New("facade: invalid native message parties")
	if !validCapturedAgent(sender) || len(receivers) == 0 || len(receivers) > MaxAgentMessageReceivers || subject.Program != sender.Program || subject.Account == "" {
		return asks.TypedPermission{}, invalid
	}
	effect := rightswire.PermissionEffect{Subject: subject}
	names := map[string]bool{}
	for _, receiver := range receivers {
		if !validCapturedAgent(receiver) || names[receiver.Name] {
			return asks.TypedPermission{}, invalid
		}
		names[receiver.Name] = true
		resource := applications.AgentMessageResource{Sender: sender, Receiver: receiver}
		raw := applications.EncodeAgentMessageResource(&resource)
		if _, err := DecodeAgentMessageResource(raw); err != nil {
			return asks.TypedPermission{}, invalid
		}
		effect.Selections = append(effect.Selections, rightswire.PermissionSelection{Permission: rightswire.PermissionKey{Action: ApplicationMessageAction, ResourceProfile: AgentMessageResourceProfile}, Selector: rightswire.ResourceSelector{Kind: rightswire.ResourceSelectorKindOne, Target: raw}})
	}
	// The canonical effect orders one permission's targets by their bytes.
	slices.SortFunc(effect.Selections, func(a, b rightswire.PermissionSelection) int {
		return bytes.Compare(a.Selector.Target, b.Selector.Target)
	})
	p := asks.TypedPermission{Origin: "application", Effect: effect, Display: askswire.PermissionDisplay{Selections: []askswire.PermissionDisplaySelection{}}}
	for _, selection := range effect.Selections {
		//unchecked: each target decoded without error when its selection was built above
		v, _ := DecodeAgentMessageResource(selection.Selector.Target)
		p.Display.Selections = append(p.Display.Selections, askswire.PermissionDisplaySelection{Operation: messagePermissionOperation, Target: v.Receiver.Name, Collection: messagePermissionCollection, Disclosure: messagePermissionDisclosure(v.Receiver.Name)})
	}
	p.Digest = asks.PermissionEffectDigest(p.Effect)
	if !asks.ValidTypedPermission(p) {
		return asks.TypedPermission{}, errors.New("facade: invalid message permission")
	}
	return p, nil
}

// AgentMessageLegacyEffect projects only the complete compiled message effect:
// one sender, one or more distinct receivers. The projection is one exact
// legacy rule per pair; the captures return in effect order. Native capture
// is revalidated by Facade before this effect may be applied.
func AgentMessageLegacyEffect(effect rightswire.PermissionEffect) (rightswire.PermissionEffect, []applications.AgentMessageResource, bool) {
	if effect.Bundle != nil || len(effect.Selections) == 0 || len(effect.Selections) > MaxAgentMessageReceivers {
		return rightswire.PermissionEffect{}, nil, false
	}
	var captured []applications.AgentMessageResource
	var targets []string
	for i, s := range effect.Selections {
		if s.Permission.Action != ApplicationMessageAction || s.Permission.ResourceProfile != AgentMessageResourceProfile || s.Selector.Kind != rightswire.ResourceSelectorKindOne || i > 0 && bytes.Compare(effect.Selections[i-1].Selector.Target, s.Selector.Target) >= 0 {
			return rightswire.PermissionEffect{}, nil, false
		}
		v, err := DecodeAgentMessageResource(s.Selector.Target)
		if err != nil || effect.Subject.Program != v.Sender.Program || i > 0 && v.Sender != captured[0].Sender || slices.Contains(targets, "app:"+v.Receiver.Name) {
			return rightswire.PermissionEffect{}, nil, false
		}
		captured = append(captured, v)
		targets = append(targets, "app:"+v.Receiver.Name)
	}
	slices.Sort(targets)
	projected := rightswire.PermissionEffect{Subject: effect.Subject}
	for _, resource := range targets {
		target, _ := json.Marshal(resource)
		projected.Selections = append(projected.Selections, rightswire.PermissionSelection{Permission: rightswire.PermissionKey{Action: ApplicationMessageAction, ResourceProfile: rights.LegacyExactResourceProfile}, Selector: rightswire.ResourceSelector{Kind: rightswire.ResourceSelectorKindOne, Target: target}})
	}
	return projected, captured, true
}

// AgentMessageReceivers is the receiver names of a compiled message effect,
// in effect order.
func AgentMessageReceivers(effect rightswire.PermissionEffect) ([]string, bool) {
	_, captured, ok := AgentMessageLegacyEffect(effect)
	if !ok {
		return nil, false
	}
	names := make([]string, 0, len(captured))
	for _, v := range captured {
		names = append(names, v.Receiver.Name)
	}
	return names, true
}

func validCapturedAgent(v applications.CapturedAgentApplication) bool {
	return agentApplicationName.MatchString(v.Name) && identity.ValidSubjectProgram(v.Program) &&
		v.FileKey != "" && len(v.FileKey) <= 1024 && utf8.ValidString(v.FileKey) &&
		v.EnrollmentRevision != "" && len(v.EnrollmentRevision) <= 256 && utf8.ValidString(v.EnrollmentRevision)
}

// DecodeAgentMessageResource validates retained Facade evidence without lookup.
// Runtime admission captures and rechecks the actual images and Keep records.
func DecodeAgentMessageResource(raw []byte) (applications.AgentMessageResource, error) {
	if len(raw) > 4096 {
		return applications.AgentMessageResource{}, errors.New("facade: message resource too large")
	}
	v, err := applications.DecodeAgentMessageResource(raw)
	if err != nil {
		return applications.AgentMessageResource{}, err
	}
	// A self pair is the same-app direction only when both captures are the
	// one identical agent; every other pair sharing a name or image refuses.
	self := v.Sender == v.Receiver
	if !validCapturedAgent(v.Sender) || !validCapturedAgent(v.Receiver) || !self && (v.Sender.Name == v.Receiver.Name || v.Sender.FileKey == v.Receiver.FileKey) || !bytes.Equal(raw, applications.EncodeAgentMessageResource(v)) {
		return applications.AgentMessageResource{}, errors.New("facade: invalid message resource")
	}
	return *v, nil
}

// The words of a message permission. Each takes the sender's and receivers'
// titles from the program titler; none names a file or a registered name.
const (
	messagePermissionOperation  = "Send messages"
	messagePermissionCollection = "Your agents"
)

// MessagePermissionNames joins titles as "A", "A and B" or "A, B and C".
func MessagePermissionNames(names []string) string {
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// MessagePermissionQuestion is the question's heading (architect popup
// ruling 2026-11-10, row 4).
func MessagePermissionQuestion(sender string, receivers []string) string {
	chats := make([]string, len(receivers))
	for i, receiver := range receivers {
		chats[i] = receiver + "'s"
	}
	return "Allow " + sender + " to send tasks to " + MessagePermissionNames(chats) + " chats?"
}

// MessagePermissionBody is the question's one body sentence. Working on the
// tasks with all of a receiver's tools is that receiver's own question.
func MessagePermissionBody(receivers []string) string {
	if len(receivers) == 1 {
		return "It can read and answer them. It asks you before it works on them with all its tools."
	}
	return "They can read and answer them. Each asks you before it works on them with all its tools."
}

// MessagePermissionDetails is what the question's details add: where the
// tasks arrive and that each pair is removable on its own.
func MessagePermissionDetails(receivers []string) string {
	if len(receivers) == 1 {
		return receivers[0] + " receives the tasks in its own chat. You can remove this permission in Permissions."
	}
	return MessagePermissionNames(receivers) + " receive the tasks in their own chats. You can remove each one in Permissions."
}

// messagePermissionDisclosure is the retained disclosure of one receiver's
// selection in the typed permission's display.
func messagePermissionDisclosure(receiver string) string {
	return receiver + " receives them as tasks in its own chat and can act on them, also while you are away."
}

// MessagePermissionAnswered is the sentence after the person's click.
func MessagePermissionAnswered(sender string, receivers []string, allowed bool) string {
	if allowed {
		return sender + " can send messages to " + MessagePermissionNames(receivers) + "."
	}
	return sender + " can't send messages to " + MessagePermissionNames(receivers) + "."
}

// MessagePermissionRow is one saved pair as the Panel lists it.
func MessagePermissionRow(sender, receiver string) string {
	return sender + " can send messages to " + receiver
}

// MessagePermissionRemoved is the sentence after one pair's Remove.
func MessagePermissionRemoved(sender, receiver string) string {
	return sender + " can no longer send messages to " + receiver + "."
}
