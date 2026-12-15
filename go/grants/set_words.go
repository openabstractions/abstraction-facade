package grants

import (
	"github.com/openabstractions/abstraction-router/go/hostedcatalogue"
	"strings"

	credentials "github.com/openabstractions/abstraction-credentials/go"
	host "github.com/openabstractions/abstraction-facade/go/runtime"
	wire "github.com/openabstractions/abstraction-rights/go/abstraction/rights/api"
)

// setPhrase is one permission in person words: head, an object and a tail.
// Permissions with the same head and tail join their objects into one
// phrase; many is the head that reads with more than one object.
type setPhrase struct {
	head, many, object, tail, manyTail string
}

func (p setPhrase) text(objects []string) string {
	head := p.head
	if len(objects) > 1 && p.many != "" {
		head = p.many
	}
	parts := []string{head}
	if len(objects) > 0 {
		parts = append(parts, joinWords(objects))
	}
	if tail := p.tail; tail != "" {
		if len(objects) > 1 && p.manyTail != "" {
			tail = p.manyTail
		}
		parts = append(parts, tail)
	}
	return strings.Join(parts, " ")
}

// joinWords joins items as a person reads a list: "a", "a and b", "a, b and c".
func joinWords(items []string) string {
	switch len(items) {
	case 0:
		return ""
	case 1:
		return items[0]
	}
	return strings.Join(items[:len(items)-1], ", ") + " and " + items[len(items)-1]
}

// servedWords are the person words of the served actions that have no
// first-use question, completing "permission to ...".
var servedWords = map[string]string{
	"abstraction.facade/remote.serve":              "answer requests from your other computers",
	NotificationPostAction:                         "show notifications",
	"abstraction.asks/question.answer":             "answer questions for you",
	"abstraction.asks/question.ask":                "ask you questions",
	"abstraction.config/user.replace":              "change your OpenAbstractions settings",
	host.ConfigKeyReadAction:                       "read OpenAbstractions settings",
	"abstraction.credentials/holder.manage":        "add, replace and delete your saved keys",
	"abstraction.credentials/holder.read":          "see the names of your saved keys",
	"abstraction.download/operator.read":           "see all downloads",
	"abstraction.storage/operator.read":            "see every stored model file",
	"abstraction.download/schedule.raise":          "move downloads up the queue",
	"abstraction.download/operation.restart":       "start other apps' stopped downloads again",
	"abstraction.download/partial.delete":          "delete what stopped downloads kept",
	"abstraction.facade/application.activate":      "start other apps",
	"abstraction.facade/application.announce":      "tell OpenAbstractions it is running",
	"abstraction.facade/application.manage":        "add and remove apps",
	ApplicationMessageStartAction:                  "start chats with other assistants",
	ApplicationMessageFullToolsAction:              "use all of an agent's tools in a turn another agent's message started",
	ApplicationMessageInterruptAction:              "end another agent's running step with an urgent message",
	ApplicationMessageRetainAction:                 "keep its list of chats",
	ApplicationMessageAction:                       "send messages to other apps",
	ApplicationReceiveAction:                       "receive messages under a name",
	"abstraction.facade/application.read":          "see your apps",
	"abstraction.facade/application.register_self": "add itself as an app",
	"abstraction.facade/provider.manage":           "add and remove engines",
	"abstraction.inference/audit.read":             "see which apps used AI models",
	"abstraction.inference/host.manage":            "add and remove model servers",
	"abstraction.inference/key.issue":              "make keys for model servers",
	"abstraction.inference/selection.manage":       "choose which models answer",
	"abstraction.inference/selection.manage_for":   "choose which models answer for other apps",
	"abstraction.job/acceptance.cancel":            "cancel background work",
	"abstraction.job/inventory.read":               "see background work",
	"abstraction.logging/history.read":             "read the OpenAbstractions log",
	"abstraction.resource/hold":                    "keep a graphics card or memory for its work",
	"abstraction.resource/lend":                    "manage the graphics card and memory of programs it works with",
	"abstraction.resource/table.read":              "see what uses the graphics card and memory",
	"abstraction.resource/yield":                   "free memory for others (no longer applies)",
	"abstraction.router/route":                     "choose a model for its requests",
	"abstraction.router/resident.load":             "load models on this computer",
	"abstraction.router/resident.unload":           "free the memory models use on this computer",
	"abstraction.storage/borrow":                   "load models stored on this computer",
	"abstraction.storage/content.observe":          "watch for new files",
	"abstraction.storage/content.read":             "read files OpenAbstractions keeps",
	"abstraction.storage/content.write":            "save files with OpenAbstractions",
	"abstraction.storage/holds.manage":             "change which files OpenAbstractions keeps",
	"abstraction.storage/inventory.provide":        "offer its models to other apps",
	"abstraction.storage/inventory.read":           "see your models",
	credentials.ActionSecretRead:                   "read the value of your saved keys",
	credentials.ActionSecretCreate:                 "save new keys",
	credentials.ActionSecretRotate:                 "replace your saved keys",
	credentials.ActionSecretRevoke:                 "delete your saved keys",
	credentials.ActionSecretMetadataRead:           "see the details of your saved keys",
}

// sourceTitle is the name a person knows a model registry or model server
// by: the caller's title, or else the quoted name.
func sourceTitle(name string, title func(string) string) string {
	if title != nil {
		if known := title(name); known != "" {
			return known
		}
	}
	return definitionQuote(name)
}

// savedKeyWords asks to use one saved key: by the hosted service's label
// ("use your saved DeepSeek key"), else by its name.
func savedKeyWords(name string) string {
	if known := hostedKeyTitle(name); known != "" {
		return "use your saved " + known + " key"
	}
	return "use your saved key " + definitionQuote(name)
}

// outputWords names what an app saves under each output resource.
var outputWords = map[string]string{"output:image": "pictures", "output:speech": "speech", "output:video": "videos"}

// PersonWords is one permission in the words a set question reads, completing
// "permission to ...". Every served action has words.
func PersonWords(action, resource string) (string, bool) {
	return PersonWordsTitled(action, resource, nil)
}

// PersonWordsTitled is PersonWords with the caller's source titles
// (FirstUseWordsTitled).
func PersonWordsTitled(action, resource string, title func(name string) string) (string, bool) {
	p, ok := personPhrase(action, resource, title)
	if !ok {
		return "", false
	}
	if p.object == "" {
		return p.text(nil), true
	}
	return p.text([]string{p.object}), true
}

func personPhrase(action, resource string, title func(string) string) (setPhrase, bool) {
	switch action {
	case CompleteAction:
		if name, ok := strings.CutPrefix(resource, completeResourcePrefix); ok && definitionPlainName(name) {
			return setPhrase{head: "use AI models from", object: sourceTitle(name, title)}, true
		}
		return setPhrase{head: "use AI models"}, true
	case ModelLookupAction:
		if definitionPlainName(resource) {
			return setPhrase{head: "find models on", object: sourceTitle(resource, title)}, true
		}
	case credentials.ActionApply:
		if value, ok := credentials.ParseResource(resource); ok {
			if known := hostedKeyTitle(value.Name); known != "" {
				return setPhrase{head: "use your saved", object: known, tail: "key", manyTail: "keys"}, true
			}
			return setPhrase{head: "use your saved key", many: "use your saved keys", object: definitionQuote(value.Name)}, true
		}
		return setPhrase{}, false
	case ContentWriteAction, ContentReadAction:
		if what, ok := outputWords[resource]; ok {
			if action == ContentReadAction {
				return setPhrase{head: "read back the", object: what, tail: "it makes"}, true
			}
			return setPhrase{head: "save the", object: what, tail: "it makes and read them back"}, true
		}
	case "abstraction.resource/hold":
		switch {
		case resource == "memory":
			return setPhrase{head: "keep memory for its work"}, true
		case resource == "wake":
			return setPhrase{head: "keep this computer awake while it works"}, true
		case strings.HasPrefix(resource, "card:"):
			return setPhrase{head: "keep a graphics card for its work"}, true
		}
	case "abstraction.logging/history.read":
		if resource == "abstraction.logging/history" {
			return setPhrase{head: "read the log of all apps"}, true
		}
	}
	if verb, object, ok := FirstUseWordsTitled(action, resource, title); ok {
		return setPhrase{head: strings.TrimSpace(verb + " " + object)}, true
	}
	if words, ok := servedWords[action]; ok {
		return setPhrase{head: words}, true
	}
	if class, ok := strings.CutPrefix(action, applicationCommandPrefix); ok {
		if words, ok := applicationWords[class]; ok {
			name := strings.TrimPrefix(resource, "app:")
			if title != nil {
				if known := title(name); known != "" {
					name = known
				}
			}
			return setPhrase{head: strings.ToLower(words[:1]) + words[1:] + " in " + name}, true
		}
	}
	return setPhrase{}, false
}

// coveredBy reports whether a member grants nothing the person would read
// apart from another member of the set: the router and job steps of a model
// call read as the call itself, and reading back output reads as saving it.
func coveredBy(rule wire.PolicyRule, set []wire.PolicyRule) bool {
	has := func(match func(wire.PolicyRule) bool) bool {
		for _, other := range set {
			if match(other) {
				return true
			}
		}
		return false
	}
	switch {
	case rule.Action == RouterInventoryAction, rule.Action == "abstraction.router/route",
		rule.Action == JobSubmitAction && rule.Resource == "job:inference":
		return has(func(o wire.PolicyRule) bool {
			return o.Action == CompleteAction && strings.HasPrefix(o.Resource, completeResourcePrefix)
		})
	case rule.Action == ContentReadAction && outputWords[rule.Resource] != "":
		return has(func(o wire.PolicyRule) bool { return o.Action == ContentWriteAction && o.Resource == rule.Resource })
	}
	return false
}

// SetWords is what a set of permits lets an app do, completing "permission
// to ...": "use AI models from openrouter and use your saved key “openrouter”".
// Phrases keep the order of the members' first appearance. It reports the
// first member it cannot word.
func SetWords(rules []wire.PolicyRule) (string, *wire.PolicyRule) {
	return SetWordsTitled(rules, nil)
}

// SetWordsTitled is SetWords with the caller's source titles
// (FirstUseWordsTitled).
func SetWordsTitled(rules []wire.PolicyRule, title func(name string) string) (string, *wire.PolicyRule) {
	type group struct {
		phrase  setPhrase
		objects []string
	}
	var groups []*group
	for i := range rules {
		rule := rules[i]
		if coveredBy(rule, rules) {
			continue
		}
		p, ok := personPhrase(rule.Action, rule.Resource, title)
		if !ok {
			return "", &rules[i]
		}
		var into *group
		for _, g := range groups {
			if g.phrase.head == p.head && g.phrase.tail == p.tail && (g.phrase.object == "") == (p.object == "") {
				into = g
			}
		}
		if into == nil {
			into = &group{phrase: p}
			groups = append(groups, into)
		}
		if p.object != "" && !containsWord(into.objects, p.object) {
			into.objects = append(into.objects, p.object)
		}
	}
	phrases := make([]string, 0, len(groups))
	for _, g := range groups {
		phrases = append(phrases, g.phrase.text(g.objects))
	}
	return joinWords(phrases), nil
}

func containsWord(items []string, item string) bool {
	for _, have := range items {
		if have == item {
			return true
		}
	}
	return false
}

// hostedKeyTitle is the label of the hosted service a saved key is named
// for, or "". A key reads only by a hosted service: a local app has no key.
func hostedKeyTitle(name string) string {
	if preset, ok := hostedcatalogue.Lookup(strings.ToLower(name)); ok {
		return preset.Label
	}
	return ""
}
