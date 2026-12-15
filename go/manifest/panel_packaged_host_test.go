package manifest

import (
	"strings"
	"testing"
)

// A packaged host names its package family or bundle, at most one, and
// carries no uninstall entry.
func TestPanelManifestPackagedHosts(t *testing.T) {
	const signer = `"signer": "authenticode-dn-sha256:` + "a9cec3ad6811fea0ba15f22adabc730c5fc0bf918bdf21d8aa2ae7c679b2b937" + `"`
	doc := func(host string) []byte {
		return []byte(`{"name": "claude", "panel": {"sections": [{"id": "assistant", "title": "Assistant", "kind": "agent"}]}, "agent_host": {` + host + `}}`)
	}
	for _, c := range []struct {
		host string
		ok   bool
	}{
		{`"program": "app/claude.exe", ` + signer + `, "package_family": "Claude_pzs8sxrjxfjjc"`, true},
		{`"program": "Claude.app/Contents/MacOS/Claude", "signer": "Q6L2SF6YDW", "bundle_id": "com.example.claude"`, true},
		{`"program": "app/claude.exe", ` + signer + `, "package_family": "Claude_pzs8sxrjxfjjc", "bundle_id": "com.example.claude"`, false},
		{`"program": "app/claude.exe", ` + signer + `, "package_family": "Claude"`, false},
		{`"program": "app/claude.exe", ` + signer + `, "package_family": "Claude_pzs8sxrjxfjjc", "uninstall_key": "x"`, false},
		{`"program": "Claude.app/Contents/MacOS/Claude", ` + signer + `, "bundle_id": "com.example.claude"`, false},
	} {
		_, err := ParsePanelManifest(doc(c.host), "claude", nil)
		if (err == nil) != c.ok {
			t.Errorf("%s: err = %v", strings.TrimSpace(c.host), err)
		}
	}
}
