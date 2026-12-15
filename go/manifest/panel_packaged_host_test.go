package manifest

import (
	"runtime"
	"slices"
	"strings"
	"testing"

	registrationwire "github.com/openabstractions/abstraction-facade/go/abstraction/facade/registration"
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
		{`"program": "Claude.app/Contents/MacOS/Claude", "signer": "publisher:Q6L2SF6YDW/com.example.claude", "bundle_id": "com.example.claude"`, true},
		{`"program": "Claude.app/Contents/MacOS/Claude", "signer": "Q6L2SF6YDW", "bundle_id": "com.example.claude"`, false},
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
		if ok && programs != `[]` && (SignerCheckable(SignerWindowsKey, runtime.GOOS) || !hostSignerChecked(runtime.GOOS)) && (got == nil || got.AgentHost == nil || len(got.AgentHost.Programs) != 2) {
			t.Errorf("%s: programs not read: %+v", programs, got)
		}
	}
}

// A signer is a Windows key or a publisher subject. A form this system cannot
// check leaves the host absent and keeps the rest; a malformed known form
// refuses the document.
func TestDeclaredSignerForms(t *testing.T) {
	const key = "authenticode-dn-sha256:a9cec3ad6811fea0ba15f22adabc730c5fc0bf918bdf21d8aa2ae7c679b2b937"
	for _, c := range []struct {
		signer string
		form   SignerForm
		ok     bool
	}{
		{key, SignerWindowsKey, true},
		{"publisher:Q6L2SF6YDW/com.example.claude", SignerMacSubject, true},
		{"publisher:Example Ltd;Example Ltd;US;123;US/Example;example.exe", SignerCertificateSubject, true},
		{"dev-publisher:someone/example", SignerDevSubject, true},
		{"future-form:anything", "future-form", true},
		{"authenticode-dn-sha256:ABC", "", false},
		{"publisher:Q6L2SF6YDW", "", false},
		{"publisher:Q6L2SF6YDW/not a bundle id", "", false},
		{"Q6L2SF6YDW", "", false},
	} {
		form, err := DeclaredSignerForm(c.signer)
		if (err == nil) != c.ok || form != c.form {
			t.Errorf("%s: form %q, err %v", c.signer, form, err)
		}
	}
	for goos, want := range map[string][]SignerForm{
		"windows": {SignerWindowsKey, SignerCertificateSubject, SignerDevSubject},
		"linux":   {SignerCertificateSubject, SignerDevSubject},
		"darwin":  {SignerMacSubject},
	} {
		for _, form := range []SignerForm{SignerWindowsKey, SignerCertificateSubject, SignerDevSubject, SignerMacSubject, "future-form"} {
			if got := SignerCheckable(form, goos); got != slices.Contains(want, form) {
				t.Errorf("%s on %s: checkable = %v", form, goos, got)
			}
		}
	}
	doc := func(signer string) []byte {
		return []byte(`{"name": "drafts", "panel": {"sections": [{"id": "assistant", "title": "Assistant", "kind": "agent"}]}, "agent_host": {"program": "Programs/Drafts/Drafts.exe", "signer": "` + signer + `"}}`)
	}
	for _, signer := range []string{key, "publisher:Q6L2SF6YDW/com.example.drafts", "future-form:anything"} {
		form, _ := DeclaredSignerForm(signer)
		got, err := ParsePanelManifest(doc(signer), "drafts", nil)
		if err != nil {
			t.Fatalf("%s: %v", signer, err)
		}
		if got.Panel == nil || len(got.Panel.Sections) != 1 {
			t.Errorf("%s: the Panel section was lost", signer)
		}
		if (got.AgentHost != nil) != (SignerCheckable(form, runtime.GOOS) || !hostSignerChecked(runtime.GOOS)) {
			t.Errorf("%s: host present = %v on %s", signer, got.AgentHost != nil, runtime.GOOS)
		}
	}
	if _, err := ParsePanelManifest(doc("authenticode-dn-sha256:00"), "drafts", nil); err == nil {
		t.Error("a malformed key was accepted")
	}
}

// A Windows key signer leaves the host absent where publishers are checked
// in another form, and keeps it, with its wake, where the host is found by
// its path.
func TestLinuxKeepsAHostWhoseSignerFormIsAnotherSystems(t *testing.T) {
	doc := []byte(`{"name": "drafts", "panel": {"sections": [{"id": "assistant", "title": "Assistant", "kind": "agent"}]}, "agent_host": {"program": "app/drafts", "signer": "authenticode-dn-sha256:` + strings.Repeat("ab", 32) + `"}}`)
	for goos, kept := range map[string]bool{"linux": true, "darwin": false, "windows": true} {
		v, err := ParsePanelManifest(doc, "drafts", nil)
		if err != nil {
			t.Fatal(err)
		}
		v.AgentHost = &registrationwire.AgentHost{Program: "app/drafts", Signer: "authenticode-dn-sha256:" + strings.Repeat("ab", 32)}
		dropHostsOn(v, "drafts", goos)
		if (v.AgentHost != nil) != kept {
			t.Errorf("%s: host present = %v, want %v", goos, v.AgentHost != nil, kept)
		}
	}
}

// A box's host_download needs host and names an https file by its digest
// and size, with a clean relative member inside an archive.
func TestPanelManifestBoxHostDownload(t *testing.T) {
	const host = `"host": {"program": "OpenAbstractions/integrations/drafts/cli/drafts.exe", "signer": "authenticode-dn-sha256:a9cec3ad6811fea0ba15f22adabc730c5fc0bf918bdf21d8aa2ae7c679b2b937"}`
	const digest = "0072544b2a8bc9c8abbd866c7989bf41e70e8ff003b077acec8edbe63e7fe430"
	doc := func(box string) []byte {
		return []byte(`{"name": "drafts", "panel": {"sections": [{"id": "assistant", "title": "Assistant", "kind": "agent"}]}, "box": {"widenings": [], ` + box + `}}`)
	}
	download := func(fields string) string { return `"host_download": {` + fields + `}` }
	for box, ok := range map[string]bool{
		host + `, ` + download(`"url": "https://example.com/d.zip", "sha256": "`+digest+`", "size": 10, "member": "drafts.exe"`): true,
		host + `, ` + download(`"url": "https://example.com/d.exe", "sha256": "`+digest+`", "size": 10`):                         true,
		download(`"url": "https://example.com/d.zip", "sha256": "` + digest + `", "size": 10`):                                   false,
		host + `, ` + download(`"url": "http://example.com/d.zip", "sha256": "`+digest+`", "size": 10`):                          false,
		host + `, ` + download(`"url": "https://example.com/d.zip", "sha256": "`+strings.ToUpper(digest)+`", "size": 10`):        false,
		host + `, ` + download(`"url": "https://example.com/d.zip", "sha256": "`+digest+`", "size": 10, "member": "../x.exe"`):   false,
		host + `, ` + download(`"url": "https://example.com/d.zip", "sha256": "`+digest+`", "size": 10, "member": "/x.exe"`):     false,
	} {
		v, err := ParsePanelManifest(doc(box), "drafts", nil)
		if (err == nil) != ok {
			t.Errorf("%s: err = %v", box, err)
		}
		// A runtime that cannot check the authenticode signer leaves the
		// box host and its download out.
		form, _ := DeclaredSignerForm("authenticode-dn-sha256:" + strings.Repeat("ab", 32))
		kept := !hostSignerChecked(runtime.GOOS) || SignerCheckable(form, runtime.GOOS)
		if ok && err == nil && (v.Box.HostDownload != nil) != kept {
			t.Errorf("%s: host_download read = %v, want %v on %s", box, v.Box.HostDownload != nil, kept, runtime.GOOS)
		}
	}
}
