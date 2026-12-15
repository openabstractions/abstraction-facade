package grants

import (
	"strings"
	"testing"
	"unicode"
)

// Every first-use act reads aloud after the app's name, one plain verb
// phrase per act: "<App> will be able to use AI models". Two acts never
// share their words, and no internal name shows.
func TestDefinitionWordsReadAloudOneVerbPerAct(t *testing.T) {
	seen := map[string]string{}
	words := func(action string) (string, string, bool) {
		for _, resource := range []string{"", "host:lemonade", "abstraction.router/inventory", "engine:llama", "model:qwen"} {
			if verb, object, ok := FirstUseWords(action, resource); ok {
				return verb, object, true
			}
		}
		return "", "", false
	}
	for _, action := range FirstUseActions() {
		verb, object, ok := words(action)
		if !ok {
			continue
		}
		line := strings.TrimSpace(verb + " " + object)
		switch {
		case line == "" || !unicode.IsLower([]rune(line)[0]):
			t.Errorf("%s reads %q: it does not follow \"<App> will be able to\"", action, line)
		case strings.HasSuffix(line, ".") || strings.Contains(line, "abstraction."):
			t.Errorf("%s reads %q: no full stop or internal name", action, line)
		}
		if other, dup := seen[line]; dup {
			t.Errorf("%s and %s both read %q", action, other, line)
		}
		seen[line] = action
	}
	for action, want := range map[string]string{CompleteAction: "use AI models", RouterInventoryAction: "list available AI models"} {
		if verb, _, _ := words(action); verb != want {
			t.Errorf("%s reads %q, want the owner's words %q", action, verb, want)
		}
	}
}
