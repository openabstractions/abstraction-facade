package grants

import "testing"

// Words that differ by resource say what that resource allows, and app
// commands name the app by its title.
func TestPersonWordsSayWhatEachResourceAllows(t *testing.T) {
	title := func(name string) string {
		if name == "sketch" {
			return "Sketch Studio"
		}
		return ""
	}
	for _, c := range []struct{ action, resource, want string }{
		{"abstraction.resource/hold", "memory", "keep memory for its work"},
		{"abstraction.resource/hold", "card:0", "keep a graphics card for its work"},
		{"abstraction.resource/hold", "wake", "keep this computer awake while it works"},
		{"abstraction.logging/history.read", "abstraction.logging/history", "read the log of all apps"},
		{"abstraction.storage/borrow", "model:m1", "load models stored on this computer"},
		{"abstraction.resource/lend", "memory", "manage the graphics card and memory of programs it works with"},
		{applicationCommandPrefix + "read", "app:sketch", "read what is open in Sketch Studio"},
		{applicationCommandPrefix + "read", "app:other", "read what is open in other"},
	} {
		if got, ok := PersonWordsTitled(c.action, c.resource, title); !ok || got != c.want {
			t.Errorf("%s %s: %q, want %q", c.action, c.resource, got, c.want)
		}
	}
}
