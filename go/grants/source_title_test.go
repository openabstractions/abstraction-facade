package grants

import "testing"

// Permission words name a source by the caller's title and fall back to the
// name itself when the caller knows none.
func TestSourceWordsTakeTheCallersTitle(t *testing.T) {
	title := func(name string) string {
		return map[string]string{"deepseek": "DeepSeek", "lmstudio": "LM Studio"}[name]
	}
	if got := sourceTitle("lmstudio", title); got != "LM Studio" {
		t.Errorf("lookup words name lmstudio %q, want LM Studio", got)
	}
	if got := savedKeyWords("deepseek"); got != "use your saved DeepSeek key" {
		t.Errorf("saved-key words for DeepSeek: %q", got)
	}
	if got := sourceTitle("myserver", title); got != "\u201cmyserver\u201d" {
		t.Errorf("unlisted plain name reads %q", got)
	}
	if got := savedKeyWords("my-key"); got != "use your saved key \u201cmy-key\u201d" {
		t.Errorf("unlisted key reads %q", got)
	}
}

// A saved key reads by a hosted service only, whatever titles the caller
// knows.
func TestLocalServerTitleStaysOutOfSavedKeys(t *testing.T) {
	title := func(string) string { return "LM Studio" }
	if got := sourceTitle("lmstudio", title); got != "LM Studio" {
		t.Errorf("lookup words name lmstudio %q, want LM Studio", got)
	}
	if got := savedKeyWords("lmstudio"); got == "use your saved LM Studio key" {
		t.Errorf("saved-key words name a local app as a hosted service: %q", got)
	}
	if got, _ := PersonWordsTitled("abstraction.credentials/apply", "credential:lmstudio", title); got == "use your saved LM Studio key" {
		t.Errorf("set words name a local app's key: %q", got)
	}
}
