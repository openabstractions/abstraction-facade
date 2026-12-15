package grants

import (
	"regexp"
	"strings"
)

const ApplicationMessageStartAction = "abstraction.facade/application.message_start"

// MessageStartResource binds a native direction to one approved recipe image.
// MessageStartDisplaySlot stands for the receiver's registered display name
// in the words a start permit binds. The question fills it in when it is
// shown, so the permit stays tied to the receiver's program, enrollment and
// recipe, and renaming the app's title asks nothing again.
const MessageStartDisplaySlot = "{receiver}"

// MessageStartWords is the start question's verb and object for a receiver
// shown as display, its registered display name such as Codex: "give Codex
// tasks in your Codex chats" (architect popup ruling 2026-11-10, row 5).
// MessageStartBody and MessageStartDetails carry VISION 2026-10-31 (the
// session's own access, reading any of its conversations) and 2026-10-23
// (also while you are away).
func MessageStartWords(display string) (verb, object string) {
	return "give", display + " tasks in your " + display + " chats"
}

// MessageStartBody is the start question's one body sentence.
func MessageStartBody(display string) string {
	return display + " works on them with its own access, also while you're away."
}

// MessageStartDetails is what the start question's details add.
func MessageStartDetails(display string) string {
	return "It can read any " + display + " conversation to answer. This permission covers this direction only. Only you can allow it."
}

// MessageStartPreviousWords is the start question's verb and object before
// the 2026-11-10 wording. A permit names its words, and a person's Never
// allow under these words stays in force.
func MessageStartPreviousWords(display string) (verb, object string) {
	return "ask", display + " to read any of your " + display + " conversations and work in them with the tools and access they have, also while you are away; only you can allow this direction"
}

// MessageFullToolsChatResource is the full-tools resource for one sender
// chat: app:<sender>/chat/<chat>.
func MessageFullToolsChatResource(sender, chat string) string {
	return "app:" + sender + "/chat/" + chat
}

// MessageFullToolsResource reads a full-tools resource for one sender chat.
func MessageFullToolsResource(resource string) (sender, chat string, ok bool) {
	sender, chat, ok = strings.Cut(strings.TrimPrefix(resource, "app:"), "/chat/")
	return sender, chat, ok && strings.HasPrefix(resource, "app:") && agentApplicationName.MatchString(sender) && messageChatName.MatchString(chat)
}

var messageChatName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

func MessageStartResource(resource string) (string, bool) {
	name, digest, ok := strings.Cut(strings.TrimPrefix(resource, "app:"), "/start:")
	if !strings.HasPrefix(resource, "app:") || !ok || !agentApplicationName.MatchString(name) || len(digest) != 64 {
		return "", false
	}
	for _, c := range digest {
		if !strings.ContainsRune("0123456789abcdef", c) {
			return "", false
		}
	}
	return name, true
}
