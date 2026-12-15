package grants

import "testing"

// A saved key is named by a hosted service only.
func TestLocalServerTitleStaysOutOfSavedKeys(t *testing.T) {
	if got := savedKeyWords("lmstudio"); got != "use your saved key “lmstudio”" {
		t.Errorf("saved-key words name a local app as a hosted service: %q", got)
	}
	if got := savedKeyWords("deepseek"); got != "use your saved DeepSeek key" {
		t.Errorf("saved-key words for DeepSeek: %q", got)
	}
}
