package grants

import (
	"slices"
	"strings"

	asks "github.com/openabstractions/abstraction-asks/go"
)

// The first-use permissions the tier table names, spelled as their owners
// spell them: inference.ActionComplete, the facade runtime's
// ModelLookupAction and JobSubmitAction, and the runtime's lend action. The
// runtime's tests hold each to its owner's constant.
const (
	CompleteAction    = "abstraction.inference/complete"
	ModelLookupAction = "abstraction.model/lookup"
	JobSubmitAction   = "abstraction.job/acceptance.submit"
	LendAction        = "abstraction.storage/lend"
	// ContentRemoveAction is the Panel's removal of content and OA's model
	// files, asked once on ContentRemoveAccount (storage STO-W16). No tier
	// row names it, so it is sensitive.
	ContentRemoveAction  = "abstraction.storage/content.remove"
	ContentRemoveAccount = "account"
	// RouterInventoryAction is the router's inventory read, asked at first use
	// (default-policy D5). No tier row names it, so it is sensitive.
	RouterInventoryAction    = "abstraction.router/inventory.read"
	ApplicationMessageAction = "abstraction.facade/application.message"
	// ApplicationReceiveAction on app:<name> is the person's grant that an
	// app receives messages under that name. It is exclusive: one app at
	// most holds a name.
	ApplicationReceiveAction = "abstraction.facade/application.receive"
	// ApplicationMessageRetainAction keeps a proven boxed app's own chat roster.
	ApplicationMessageRetainAction = "abstraction.facade/application.message_retain"
	// ApplicationMessageFullToolsAction is the receiving agent's own rule on
	// app:<sender>: a turn a message from that sender started may use all of
	// the receiver's tools (S5 ruling, 2026-11-22). Without it such a turn is
	// reply-only. Only the person sets it, on the Panel; it is never asked.
	ApplicationMessageFullToolsAction = "abstraction.facade/application.message_full_tools"
	// ApplicationMessageInterruptAction is the sending agent's rule on
	// app:<receiver>: an urgent message from it ends the receiving chat's
	// running turn. Only the person sets it, on the receiving app's Panel
	// page; it is never asked.
	ApplicationMessageInterruptAction = "abstraction.facade/application.message_interrupt"
	// completeResourcePrefix is inference.ResourceHost's prefix: the resource
	// of complete names one inference server.
	completeResourcePrefix = "host:"
)

// TierFacts are what the runtime knows about a first-use resource that its
// name does not say. A nil function knows of nothing, so its rows fall to the
// stricter tier.
type TierFacts struct {
	// LocalServer reports whether the named inference server is one
	// OpenAbstractions runs on this machine: a native provider over
	// authenticated local IPC with product standing. A hosted server, a
	// remote runtime, a server the runtime does not list and any HTTP
	// endpoint, loopback included, are not.
	LocalServer func(name string) bool
	// ListedRegistry reports whether the runtime lists the named model
	// registry.
	ListedRegistry func(name string) bool
}

// TierClass is one row of the first-use tier table: which permissions it
// covers, their tier, and the words the Panel's enrollment warning names it
// with (completing "an app may ..."). The words are this table's; the Panel
// keeps no copy.
type TierClass struct {
	Tier  asks.Tier
	Words string
	match func(action, resource string, facts TierFacts) bool
}

func outputContent(action, resource string, _ TierFacts) bool {
	return (action == ContentWriteAction || action == ContentReadAction) && slices.Contains(OutputProfileResources, resource)
}

func localComplete(action, resource string, facts TierFacts) bool {
	name, ok := strings.CutPrefix(resource, completeResourcePrefix)
	return action == CompleteAction && ok && name != "" && facts.LocalServer != nil && facts.LocalServer(name)
}

func listedLookup(action, resource string, facts TierFacts) bool {
	return action == ModelLookupAction && facts.ListedRegistry != nil && facts.ListedRegistry(resource)
}

// FirstUseTierClasses is the one table of first-use tiers (asks ASK-R6;
// research/rights-model/PROPOSAL.md §7.1, §15 part 1; VISION 2026-10-03),
// read by the runtime's answerer check and by the Panel. The first row that
// matches decides; a permission no row names is sensitive.
var FirstUseTierClasses = []TierClass{
	{asks.TierSensitive, "ask another assistant to read any of your chats with it and work in them with the tools and access they have, also while you are away", func(action, _ string, _ TierFacts) bool { return action == ApplicationMessageStartAction }},
	{asks.TierSensitive, "send messages to another agent, which receives them as tasks in its own chat and can act on them, also while you are away", func(action, _ string, _ TierFacts) bool {
		return action == ApplicationMessageAction
	}},
	{asks.TierSensitive, "use all of an agent's tools in a turn another agent's message started", func(action, _ string, _ TierFacts) bool {
		return action == ApplicationMessageFullToolsAction
	}},
	{asks.TierAdministrative, "change what apps may do or who answers for you", func(action, _ string, _ TierFacts) bool {
		return strings.HasPrefix(action, "abstraction.asks/") || strings.HasPrefix(action, "abstraction.rights/")
	}},
	{asks.TierRoutine, "use a model on this PC", localComplete},
	{asks.TierAdministrative, "use a model on a server OpenAbstractions does not run, which can cost money", func(action, _ string, _ TierFacts) bool {
		return action == CompleteAction
	}},
	{asks.TierRoutine, "look up a model in a registry OpenAbstractions lists", listedLookup},
	{asks.TierRoutine, "start a model job on this PC", func(action, resource string, _ TierFacts) bool {
		return action == JobSubmitAction && resource == "job:inference"
	}},
	{asks.TierRoutine, "save and show the pictures, speech or video it made", outputContent},
	// Routine on a running instance only (coordinator, 2026-11-09): an
	// agent's start of a stopped app is the person's own once-answer
	// (ASK-O10, FAC-M32), which no answering program answers, so this row's
	// permit, however written, starts nothing.
	{asks.TierRoutine, "read what is open in another app and suggest changes there", func(action, resource string, _ TierFacts) bool {
		class, ok := strings.CutPrefix(action, applicationCommandPrefix)
		_, valid := ApplicationCommandAction(class, resource)
		_, kind := applicationClasses(class)
		return ok && valid && kind == "routine"
	}},
	{asks.TierSensitive, "download a model", func(action, resource string, _ TierFacts) bool {
		return action == JobSubmitAction && resource == "job:download"
	}},
	{asks.TierSensitive, "run your models in an engine", func(action, _ string, _ TierFacts) bool {
		return action == LendAction
	}},
}

// FirstUseTier is the tier of the first-use question on action and resource
// (asks ASK-R6). Only a routine one may be answered by an answerer.
func FirstUseTier(action, resource string, facts TierFacts) asks.Tier {
	for _, class := range FirstUseTierClasses {
		if class.match(action, resource, facts) {
			return class.Tier
		}
	}
	return asks.TierSensitive
}
