package manifest

import (
	"strings"
	"testing"

	registrationwire "github.com/openabstractions/abstraction-facade/go/abstraction/facade/registration"
)

func TestHostVersionsCompareAsDottedNumbers(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
	}{
		{"1.2", "1.2.0", 0},
		{"1.10", "1.9", 1},
		{"0.65.0", "0.65.1", -1},
		{"2.0.0-beta.1", "2.0.0", -1},
		{"2.0.0", "2.0.0-rc", 1},
		{"2.0.0-alpha", "2.0.0-beta", -1},
		{"3", "2.99.99", 1},
	} {
		if got := CompareHostVersions(c.a, c.b); got != c.want {
			t.Errorf("CompareHostVersions(%q, %q) = %d, want %d", c.a, c.b, got, c.want)
		}
		if got := CompareHostVersions(c.b, c.a); got != -c.want {
			t.Errorf("CompareHostVersions(%q, %q) = %d, want %d", c.b, c.a, got, -c.want)
		}
	}
	for _, v := range []string{"", "v1.2", "1..2", "1.2-", "1.2 ", "1.2-a b", strings.Repeat("1.", 9) + "1", "1234567890"} {
		if ValidHostVersion(v) {
			t.Errorf("ValidHostVersion(%q) is true", v)
		}
	}
}

func TestInTestedHasInclusiveBounds(t *testing.T) {
	tested := &registrationwire.TestedVersions{Lowest: "1.0.0", Highest: "1.4"}
	for v, want := range map[string]bool{"1.0.0": true, "1.4.0": true, "1.2.7": true, "1.0.0-rc": false, "1.4.1": false, "": false, "unknown": false} {
		if got := InTested(tested, v); got != want {
			t.Errorf("InTested(%q) = %v", v, got)
		}
	}
	if InTested(nil, "1.2") || InTested(&registrationwire.TestedVersions{Lowest: "2", Highest: "1"}, "1.5") {
		t.Fatal("an absent or inverted range admits a version")
	}
}

func agentWakePanel(limits bool) *registrationwire.PanelManifest {
	return &registrationwire.PanelManifest{Name: "example", Panel: &registrationwire.PanelDeclaration{Sections: []registrationwire.PanelSection{
		{ID: "assistant", Title: "Assistant", Kind: registrationwire.PanelSectionKindAgent}}},
		Wake: &registrationwire.AgentWake{LimitsHostTools: limits}}
}

// Wake is on, with the host's tools limited, for a declaration that limits
// them on an OA-signed image; the person's rule for the sender turns it on
// with the tools unlimited.
func TestDecideWakeFollowsTheRuling(t *testing.T) {
	for _, c := range []struct {
		name  string
		facts WakeFacts
		want  WakeDecision
	}{
		{"no declaration", WakeFacts{Panel: &registrationwire.PanelManifest{Name: "example"}, Proven: true}, WakeDecision{State: WakeNone}},
		{"signed, limited", WakeFacts{Panel: agentWakePanel(true), Proven: true}, WakeDecision{On: true, State: WakeOn, LimitHostTools: true}},
		{"unsigned", WakeFacts{Panel: agentWakePanel(true)}, WakeDecision{State: WakeOff}},
		{"host tools unlimited", WakeFacts{Panel: agentWakePanel(false), Proven: true}, WakeDecision{State: WakeOff}},
		{"all tools allowed", WakeFacts{Panel: agentWakePanel(false), AllTools: true}, WakeDecision{On: true, State: WakeOn}},
		{"all tools allowed on a limiting declaration", WakeFacts{Panel: agentWakePanel(true), Proven: true, AllTools: true}, WakeDecision{On: true, State: WakeOn}},
	} {
		if got := DecideWake(c.facts); got != c.want {
			t.Errorf("%s: DecideWake = %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestPanelManifestRefusesMalformedWakeDeclarations(t *testing.T) {
	host := &registrationwire.AgentHost{Program: "Programs/vendor/host.exe", Signer: "authenticode-dn-sha256:" + strings.Repeat("ab", 32)}
	ok := agentWakePanel(true)
	ok.AgentHost = host
	ok.AgentHost.Tested = &registrationwire.TestedVersions{Lowest: "1.0", Highest: "1.4"}
	if err := ValidatePanelManifest(ok, "example", nil); err != nil {
		t.Fatal(err)
	}
	inverted := *ok
	inverted.AgentHost = &registrationwire.AgentHost{Program: host.Program, Signer: host.Signer, Tested: &registrationwire.TestedVersions{Lowest: "2", Highest: "1"}}
	if err := ValidatePanelManifest(&inverted, "example", nil); err == nil || err.Error() != "agent_host:tested" {
		t.Fatalf("an inverted range: %v", err)
	}
	spelled := *ok
	spelled.AgentHost = &registrationwire.AgentHost{Program: host.Program, Signer: host.Signer, Tested: &registrationwire.TestedVersions{Lowest: "v1", Highest: "2"}}
	if err := ValidatePanelManifest(&spelled, "example", nil); err == nil {
		t.Fatal("a v-prefixed bound registers")
	}
	alone := &registrationwire.PanelManifest{Name: "example", Wake: &registrationwire.AgentWake{LimitsHostTools: true}}
	if err := ValidatePanelManifest(alone, "example", nil); err == nil || err.Error() != "wake:agent" {
		t.Fatalf("wake without an agent section: %v", err)
	}
	// A kept document whose wake no longer validates keeps its ordinary
	// Panel and loses its adopter declarations.
	raw := registrationwire.EncodePanelManifest(alone)
	kept, _, err := ParseKeptPanelManifest(raw, "example", nil)
	if err != nil || kept.Wake != nil {
		t.Fatalf("kept wake without an agent section: %+v %v", kept, err)
	}
}
