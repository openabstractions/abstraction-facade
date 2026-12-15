package grants

import (
	"strings"
	"testing"
)

// Every first-use phrase opens with its act's one verb from the table.
func TestDefinitionWordsUseOneVerbTable(t *testing.T) {
	resources := []string{"", "app:codex", "host:lemonade", "abstraction.router/inventory", "engine:llama", "model:qwen",
		"job:inference", "job:download", "input:image", "input:audio", "output:image", "output:speech", "output:video",
		"key:openai", "chat:claude/one"}
	checked := 0
	for _, action := range FirstUseActions() {
		for _, resource := range resources {
			verb, _, ok := FirstUseWords(action, resource)
			if !ok {
				continue
			}
			checked++
			want := definitionVerb(action, resource)
			if want == "" {
				t.Errorf("%s on %q reads %q: its act has no verb in the table", action, resource, verb)
				continue
			}
			if verb != want && !strings.HasPrefix(verb, want+" ") {
				t.Errorf("%s on %q reads %q: the table's verb is %q", action, resource, verb, want)
			}
		}
	}
	if checked == 0 {
		t.Fatal("no first-use phrase was read")
	}
}
