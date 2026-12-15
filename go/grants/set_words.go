package grants

import (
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
	"abstraction.download/schedule.raise":          "move downloads up the queue",
	"abstraction.download/operation.restart":       "start other apps' stopped downloads again",
	"abstraction.download/partial.delete":          "delete what stopped downloads kept",
	"abstraction.facade/application.activate":      "start other apps",
	"abstraction.facade/application.announce":      "tell OpenAbstractions it is running",
	"abstraction.facade/application.manage":        "add and remove apps",
	ApplicationMessageStartAction:                  "start conversations with other assistants",
	ApplicationMessageFullToolsAction:              "use all of an agent's tools in a turn another agent's message started",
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
	"abstraction.resource/lend":                    "lend a graphics card or memory to another app",
	"abstraction.resource/table.read":              "see what uses the graphics card and memory",
	"abstraction.resource/yield":                   "free a graphics card or memory for others",
	"abstraction.router/route":                     "choose a model for its requests",
	"abstraction.router/resident.load":             "load models on this computer",
	"abstraction.router/resident.unload":           "free the memory models use on this computer",
	"abstraction.storage/borrow":                   "use model files another app lends",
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

// sourceTitles are the names a person knows the hosted model services by
// where they differ from the service's own name. Saved-key words use only
// these.
var sourceTitles = map[string]string{"hf": "Hugging Face", "huggingface": "Hugging Face",
	"openrouter": "OpenRouter", "deepseek": "DeepSeek", "openai": "OpenAI"}

// sourceTitle is the name a person knows a model registry or model server
// by: the table's title, a plain lower-case name with a capital first letter,
// or else the quoted name.
func sourceTitle(name string) string {
	if title, ok := sourceTitles[strings.ToLower(name)]; ok {
		return title
	}
	if name != "" && strings.Trim(name, "abcdefghijklmnopqrstuvwxyz") == "" {
		return strings.ToUpper(name[:1]) + name[1:]
	}
	return definitionQuote(name)
}

// savedKeyWords asks to use one saved key: by the service's display name
// where it is known ("use your saved DeepSeek key"), else by its name.
func savedKeyWords(name string) string {
	if title, ok := sourceTitles[strings.ToLower(name)]; ok {
		return "use your saved " + title + " key"
	}
	return "use your saved key " + definitionQuote(name)
}

// outputWords names what an app saves under each output resource.
var outputWords = map[string]string{"output:image": "pictures", "output:speech": "speech", "output:video": "videos"}

// PersonWords is one permission in the words a set question reads, completing
// "permission to ...". Every served action has words.
func PersonWords(action, resource string) (string, bool) {
	p, ok := personPhrase(action, resource)
	if !ok {
		return "", false
	}
	if p.object == "" {
		return p.text(nil), true
	}
	return p.text([]string{p.object}), true
}

func personPhrase(action, resource string) (setPhrase, bool) {
	switch action {
	case CompleteAction:
		if name, ok := strings.CutPrefix(resource, completeResourcePrefix); ok && definitionPlainName(name) {
			return setPhrase{head: "use AI models from", object: sourceTitle(name)}, true
		}
		return setPhrase{head: "use AI models"}, true
	case ModelLookupAction:
		if definitionPlainName(resource) {
			return setPhrase{head: "find models on", object: sourceTitle(resource)}, true
		}
	case credentials.ActionApply:
		if value, ok := credentials.ParseResource(resource); ok {
			if title, known := sourceTitles[strings.ToLower(value.Name)]; known {
				return setPhrase{head: "use your saved", object: title, tail: "key", manyTail: "keys"}, true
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
	}
	if verb, object, ok := FirstUseWords(action, resource); ok {
		return setPhrase{head: strings.TrimSpace(verb + " " + object)}, true
	}
	if words, ok := servedWords[action]; ok {
		return setPhrase{head: words}, true
	}
	if class, ok := strings.CutPrefix(action, applicationCommandPrefix); ok {
		if words, ok := applicationWords[class]; ok {
			return setPhrase{head: strings.ToLower(words[:1]) + words[1:] + " in " + strings.TrimPrefix(resource, "app:")}, true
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
		p, ok := personPhrase(rule.Action, rule.Resource)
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
