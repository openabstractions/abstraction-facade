package grants

import (
	"strings"
	"time"
	"unicode"

	credentials "github.com/openabstractions/abstraction-credentials/go"
	rights "github.com/openabstractions/abstraction-rights/go"
	wire "github.com/openabstractions/abstraction-rights/go/abstraction/rights/api"
)

func definitionPlainName(value string) bool {
	if value == "" || len(value) > 64 || strings.ContainsAny(value, `/\`) {
		return false
	}
	hex := 0
	for _, r := range value {
		if r >= '0' && r <= '9' || r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F' {
			hex++
		} else {
			hex = 0
		}
		if hex >= 16 || !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '.' || r == '_' || r == '-' || r == ':' || r == ' ') {
			return false
		}
	}
	return true
}

func definitionQuote(value string) string { return "“" + value + "”" }

// EnrollmentDisclosure is what the first-use question for the enrollment
// (asks ASK-R10) says about the right it asks for, beside the Panel's
// warning, which lists the classes it answers and those that stay with the
// person.
const EnrollmentDisclosure = "Passwords and keys, spending money, new apps, network sharing, deleting your files, OpenAbstractions itself and anything marked sensitive always come to you. An answer to an app's choice cannot be undone. Review it and stop it in the OpenAbstractions Panel."

// ActionApprovalWhy is the reason the pair answering rule records.
func ActionApprovalWhy(answering, asking string) string {
	return "Let " + answering + " answer " + asking + "'s questions"
}

// ActionApprovalDisclosure is the detail line of the question that lets one
// app answer another app's action approvals.
func ActionApprovalDisclosure(answering, asking string) string {
	return "When " + asking + " needs permission, for example to run a command or open a folder outside its project, " + answering + " can answer for you. Activity shows every answer."
}

// FirstUseRefuseInterval is how long a person's refusal of a first-use
// question stands before the same refusal asks again (asks ASK-R2). A plain
// Stop of an enrollment keeps the next enrollment question away as long
// (ASK-R10).
const FirstUseRefuseInterval = 10 * time.Minute

// The reasons the Panel's Stop records on the enrollment it replaces with a
// deny (ASK-R10): a plain Stop's deny lapses after FirstUseRefuseInterval;
// "Stop and don't ask again" stands until the person removes it.
const (
	EnrollmentStoppedWhy    = "Stopped answering for you; may ask again after 10 minutes"
	EnrollmentNeverAgainWhy = "Stopped answering for you; never ask again"
)

// EnrollmentWhy is the reason an enrollment records, as the Panel writes it.
func EnrollmentWhy(name string) string {
	return "Let " + name + " answer OpenAbstractions questions for you"
}

// definitionVerbs holds the one verb of each act a first-use question asks
// about, read with the app's name in front: "<App> will be able to <verb>
// ...". An act is an action, or an action and a resource prefix where one
// action covers two acts. FirstUseWords opens every phrase with its act's
// verb.
var definitionVerbs = []struct{ action, resource, verb string }{
	{CompleteAction, "", "use"},
	{ApplicationReceiveAction, "", "use"},
	{credentials.ActionApply, "", "use"},
	{RouterInventoryAction, "", "list"},
	{ModelLookupAction, "", "look up"},
	{ApplicationMessageAction, "", "send"},
	{ContentWriteAction, "input:", "send"},
	{ContentWriteAction, "output:", "save"},
	{LendAction, "", "run"},
	{JobSubmitAction, "job:inference", "run"},
	{JobSubmitAction, "job:download", "download"},
	{JobSubmitAction, "", "submit"},
	{ApplicationMessageStartAction, "", "give"},
	{ApplicationMessageFullToolsAction, "", "work on"},
	{ContentRemoveAction, "", "remove"},
	{rights.MetaAnswerAction, "", "answer"},
}

// definitionVerb is the verb of the act action on resource, or "" for an
// act no first-use question asks about.
func definitionVerb(action, resource string) string {
	for _, v := range definitionVerbs {
		if v.action == action && strings.HasPrefix(resource, v.resource) {
			return v.verb
		}
	}
	return ""
}

// FirstUseWords is the shared service-owned explanation of supported first-use
// definitions. Structured resource data supplies names; text supplies no target.
// Displaying an existing broad job record preserves its established caption;
// FirstUseMode separately refuses admission for that contract-wide resource.
func FirstUseWords(action, resource string) (verb, object string, ok bool) {
	return FirstUseWordsTitled(action, resource, nil)
}

// FirstUseWordsTitled is FirstUseWords with the names a person knows model
// sources by: title returns a source's title, or "" when it knows none, and
// a nil title knows none. The question record never carries a title; the
// caller that shows the question looks it up.
func FirstUseWordsTitled(action, resource string, title func(name string) string) (verb, object string, ok bool) {
	if action == JobSubmitAction && resource == "abstraction.job/acceptance@1" {
		return "submit background work", "", true
	}
	if FirstUseMode(action, resource) == wire.PermissionFirstUseNone {
		return "", "", false
	}
	switch action {
	case ApplicationMessageStartAction:
		name, valid := MessageStartResource(resource)
		// The question shows the receiver's registered display name
		// (MessageStartWords); without one at hand, its registered name.
		verb, object := MessageStartWords(definitionQuote(name))
		return verb, object, valid
	case ApplicationMessageAction:
		if pairedMessageResource(resource) {
			peer, target, _ := strings.Cut(strings.TrimPrefix(resource, "peer:"), "/")
			return "send messages", "to " + definitionQuote(strings.TrimPrefix(target, "app:")) + " on paired computer " + definitionQuote(peer) + ", which receives them as tasks in its own chat and can act on them there, also while you are away", true
		}
		name := strings.TrimPrefix(resource, "app:")
		return "send tasks", "to " + definitionQuote(name) + "'s chats", true
	case ApplicationMessageFullToolsAction:
		sender, _, valid := MessageFullToolsResource(resource)
		return "work on tasks", "from " + definitionQuote(sender), valid
	case ApplicationReceiveAction:
		name := strings.TrimPrefix(resource, "app:")
		return "use the name", definitionQuote(name) + "; other apps reach it by that name, and no other app can take it", true
	case rights.MetaAnswerAction:
		if name, pair := rights.MetaPairApplication(resource); pair {
			// The asking app stops a tool call and waits; folders outside
			// its project and repeated tool calls are the only kinds.
			return "answer " + name + "'s questions", "", true
		}
		return "answer routine questions and the choices apps share with it", "for you", true
	case credentials.ActionApply:
		value, valid := credentials.ParseResource(resource)
		if !valid {
			return "", "", false
		}
		return savedKeyWords(value.Name), "", true
	case ContentRemoveAction:
		return "remove models and files", "from this computer", true
	case LendAction:
		if name, valid := strings.CutPrefix(resource, "engine:"); valid && definitionPlainName(name) {
			return "run its models", "in " + sourceTitle(name, title), true
		}
		return "run its models", "in an engine", true
	case CompleteAction:
		// The kinds of models come from the host's declaration where the
		// caller has it (ModelUseWords); the engine is never named.
		return "use AI models", "", true
	case RouterInventoryAction:
		return "list available AI models", "", true
	case ModelLookupAction:
		if definitionPlainName(resource) {
			return "look up models", "at " + sourceTitle(resource, title), true
		}
		return "look up models", "", true
	case JobSubmitAction:
		switch resource {
		case "job:inference":
			return "run AI work in the background", "", true
		case "job:download":
			return "download in the background", "", true
		}
		return "submit background work", "", true
	case ContentWriteAction:
		switch resource {
		case "input:image":
			return "send pictures for editing, vision or video", "", true
		case "input:audio":
			return "send audio for transcription", "", true
		case "output:image":
			return "save the pictures it makes and read them back", "", true
		case "output:speech":
			return "save the speech it makes and read it back", "", true
		case "output:video":
			return "save the videos it makes and read them back", "", true
		}
	}
	return "", "", false
}

// FirstUseDisclosure is concise user copy for shared first-use surfaces.
func FirstUseDisclosure(action, resource string) string {
	if action == rights.MetaAnswerAction && FirstUseMode(action, resource) != wire.PermissionFirstUseNone {
		if name, pair := rights.MetaPairApplication(resource); pair {
			return ActionApprovalDisclosure("this app", name)
		}
		return EnrollmentDisclosure
	}
	if action != credentials.ActionApply || FirstUseMode(action, resource) == wire.PermissionFirstUseNone {
		return ""
	}
	value, ok := credentials.ParseResource(resource)
	if !ok {
		return ""
	}
	return "Lets this app use " + definitionQuote(value.Name) + " through its registered services and websites. Access continues when the saved secret is replaced and ends when it is deleted."
}

// FirstUseDefinitionDetails preserves the complete owning disclosure/lifecycle
// in the detailed view, alongside the exact structured permission target.
func FirstUseDefinitionDetails(action, resource string) string {
	if action != credentials.ActionApply || FirstUseMode(action, resource) == wire.PermissionFirstUseNone {
		return ""
	}
	definition, ok := PermissionDefinition(action)
	if !ok {
		return ""
	}
	return definition.Disclosure + " " + definition.Lifecycle
}

// modelKindWords is the word each declared host profile reads as in a model
// row and question, in the router's profile order (architect ruling
// 2026-12-06, permission rows).
var modelKindWords = []struct{ profile, word string }{
	{"chat", "chat"}, {"embed", "embedding"}, {"transcription", "transcription"},
	{"speech", "speech"}, {"image", "picture"}, {"live", "live voice"}, {"video", "video"},
}

// ModelUseWords is the label for using models of the kinds a host declares:
// "Use chat models", "Use picture and video models". A profile the table
// lacks reads as its name in words; no readable profile reads "Use models".
func ModelUseWords(profiles []string) string {
	declared := map[string]bool{}
	for _, profile := range profiles {
		declared[profile] = true
	}
	var kinds []string
	chat := declared["chat"]
	for _, kind := range modelKindWords {
		if declared[kind.profile] && !(kind.profile == "embed" && chat) {
			kinds = append(kinds, kind.word)
		}
		delete(declared, kind.profile)
	}
	for _, profile := range profiles {
		if declared[profile] && definitionPlainName(profile) {
			delete(declared, profile)
			kinds = append(kinds, strings.NewReplacer("-", " ", "_", " ", ".", " ").Replace(profile))
		}
	}
	if len(kinds) == 0 {
		return "Use models"
	}
	text := kinds[0]
	if len(kinds) > 1 {
		text = strings.Join(kinds[:len(kinds)-1], ", ") + " and " + kinds[len(kinds)-1]
	}
	return "Use " + text + " models"
}
