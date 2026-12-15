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

// A host's other programs are file names with no folder, each once.
func TestPanelManifestHostPrograms(t *testing.T) {
	const host = `"program": "Programs/Drafts/Drafts.exe", "signer": "authenticode-dn-sha256:a9cec3ad6811fea0ba15f22adabc730c5fc0bf918bdf21d8aa2ae7c679b2b937"`
	doc := func(programs string) []byte {
		return []byte(`{"name": "drafts", "panel": {"sections": [{"id": "assistant", "title": "Assistant", "kind": "agent"}]}, "agent_host": {` + host + `, "programs": ` + programs + `}}`)
	}
	for programs, ok := range map[string]bool{
		`["drafts.exe", "drafts"]`:     true,
		`[]`:                           true,
		`["bin/drafts.exe"]`:           false,
		`["..\\drafts.exe"]`:           false,
		`["C:drafts.exe"]`:             false,
		`["drafts.exe", "DRAFTS.EXE"]`: false,
		`[""]`:                         false,
		`["drafts."]`:                  false,
	} {
		got, err := ParsePanelManifest(doc(programs), "drafts", nil)
		if (err == nil) != ok {
			t.Errorf("%s: err = %v", programs, err)
		}
		if ok && programs != `[]` && (got == nil || got.AgentHost == nil || len(got.AgentHost.Programs) != 2) {
			t.Errorf("%s: programs not read: %+v", programs, got)
		}
	}
}
