package grants

import (
	"testing"

	wire "github.com/openabstractions/abstraction-rights/go/abstraction/rights/api"
)

func TestSetWordsInferenceBundle(t *testing.T) {
	permit := func(action, resource string) wire.PolicyRule {
		return wire.PolicyRule{Action: action, Resource: resource, Permit: true}
	}
	rules := []wire.PolicyRule{
		permit(RouterInventoryAction, "account"),
		permit("abstraction.router/route", "account"),
		permit(JobSubmitAction, "job:inference"),
		permit(CompleteAction, "host:openrouter"),
		permit(CompleteAction, "host:deepseek"),
		permit("abstraction.credentials/apply", "credential:openrouter"),
		permit("abstraction.credentials/apply", "credential:deepseek"),
		permit(ContentWriteAction, "output:image"),
		permit(ContentReadAction, "output:image"),
		permit(ContentWriteAction, "output:video"),
	}
	title := func(name string) string {
		return map[string]string{"openrouter": "OpenRouter", "deepseek": "DeepSeek"}[name]
	}
	words, missing := SetWordsTitled(rules, title)
	want := "use AI models from OpenRouter and DeepSeek, use your saved OpenRouter and DeepSeek keys and save the pictures and videos it makes and read them back"
	if missing != nil || words != want {
		t.Fatalf("SetWords = %q, %v; want %q", words, missing, want)
	}
	for _, d := range PermissionDefinitions() {
		if _, ok := PersonWords(d.Action, "account"); !ok {
			if _, ok := PersonWords(d.Action, "credential:a"); !ok {
				t.Errorf("served action %s has no person words", d.Action)
			}
		}
	}
	if _, missing := SetWords([]wire.PolicyRule{permit("vendor.example/unknown", "account")}); missing == nil {
		t.Fatal("an unworded member must be reported")
	}
}

func TestEveryServedActionDecidesSetMembership(t *testing.T) {
	served := map[string]bool{}
	for _, d := range PermissionDefinitions() {
		served[d.Action] = true
		if _, ok := setMembership[d.Action]; !ok {
			t.Errorf("served action %s has no set membership", d.Action)
		}
	}
	joins := 0
	for action, join := range setMembership {
		if !served[action] {
			t.Errorf("set membership names %s, which is not served", action)
		}
		if join {
			joins++
		}
	}
	if joins != 14 {
		t.Errorf("%d actions join a set; the closed list has 14", joins)
	}
	for _, action := range []string{ApplicationMessageAction, "abstraction.asks/question.answer", "abstraction.rights/meta",
		"abstraction.facade/command.read", "abstraction.credentials/holder.read", "abstraction.storage/lend", "vendor.example/new"} {
		if JoinsSet(action) {
			t.Errorf("%s must be asked alone", action)
		}
	}
}
