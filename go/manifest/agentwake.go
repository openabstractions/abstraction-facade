package manifest

import (
	"regexp"
	"strconv"
	"strings"

	registrationwire "github.com/openabstractions/abstraction-facade/go/abstraction/facade/registration"
)

// Host versions and wake. An integration declares the host releases it was
// tested on in agent_host.tested. The integration applies that range to each
// wake it is asked for, and the Panel shows it; the runtime decides wake from
// the declaration, its proof and the person's rule here, in one place.

// hostVersionForm is dotted decimal numbers, at most eight, each at most nine
// digits, with an optional - suffix of letters, digits and dots.
var hostVersionForm = regexp.MustCompile(`^[0-9]{1,9}(\.[0-9]{1,9}){0,7}(-[0-9A-Za-z.]{1,32})?$`)

// ValidHostVersion reports whether v is a host version in the declared form.
func ValidHostVersion(v string) bool {
	return len(v) <= 64 && hostVersionForm.MatchString(v)
}

// CompareHostVersions orders two valid host versions: number by number, a
// missing number is zero, and a suffixed version sorts before its bare
// number; two suffixes of equal numbers compare as text. It answers -1, 0 or
// 1.
func CompareHostVersions(a, b string) int {
	an, as, _ := strings.Cut(a, "-")
	bn, bs, _ := strings.Cut(b, "-")
	ap, bp := strings.Split(an, "."), strings.Split(bn, ".")
	for i := 0; i < len(ap) || i < len(bp); i++ {
		x, y := 0, 0
		if i < len(ap) {
			x, _ = strconv.Atoi(ap[i])
		}
		if i < len(bp) {
			y, _ = strconv.Atoi(bp[i])
		}
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	switch {
	case as == bs:
		return 0
	case as == "":
		return 1
	case bs == "":
		return -1
	case as < bs:
		return -1
	}
	return 1
}

// validTested checks a declared tested range: two valid versions with
// lowest at most highest.
func validTested(t *registrationwire.TestedVersions) bool {
	return t != nil && ValidHostVersion(t.Lowest) && ValidHostVersion(t.Highest) && CompareHostVersions(t.Lowest, t.Highest) <= 0
}

// InTested reports whether version, as the integration published it, lies
// inside the declared range, both bounds inclusive. An absent range, an
// empty version and a version in another form are outside.
func InTested(t *registrationwire.TestedVersions, version string) bool {
	if !validTested(t) || !ValidHostVersion(version) {
		return false
	}
	return CompareHostVersions(t.Lowest, version) <= 0 && CompareHostVersions(version, t.Highest) <= 0
}

// Wake states an agent section shows and the runtime logs.
const (
	// WakeOn: the runtime may call the integration's wake verb.
	WakeOn = "on"
	// WakeNone: the app declares no wake; messages to its closed chats wait.
	WakeNone = "no_wake"
	// WakeOffUntested: the host version is unread or outside tested. The
	// integration answers a wake with unsupported:untested in that state; the
	// Panel shows it.
	WakeOffUntested = "off_untested"
	// WakeOff: wake is declared and off by default.
	WakeOff = "off"
)

// WakeFacts are the inputs of one wake decision.
type WakeFacts struct {
	// Panel is the kept Panel manifest as ReadPanel answers it, nil for none.
	Panel *registrationwire.PanelManifest
	// Proven is current OA release signer proof of the declaring image.
	Proven bool
	// AllTools is the person's own rule application.message_full_tools for
	// the receiving app on the sending agent: a woken turn may use all of the
	// host's tools, so the declaration need not limit them.
	AllTools bool
}

// WakeDecision is the answer of DecideWake.
type WakeDecision struct {
	// On is whether the runtime may wake the app's closed chats.
	On bool
	// State is the state word.
	State string
	// LimitHostTools is whether the woken turn must limit the agent
	// program's own tools to reading and replying; it is the WakeRequest
	// field of the same name.
	LimitHostTools bool
}

// DecideWake answers whether the runtime may wake the app's closed chats.
// The person's rule for the sender turns wake on with the host's tools
// unlimited. Otherwise wake is on, with the host's tools limited, when the
// declaration limits them and the image is OA-signed. The person turns wake
// off with the Messages start settings and the start permit, which the
// runtime checks after this decision.
func DecideWake(f WakeFacts) WakeDecision {
	switch {
	case f.Panel == nil || f.Panel.Wake == nil || !panelDeclaresAgent(f.Panel):
		return WakeDecision{State: WakeNone}
	case f.AllTools:
		return WakeDecision{On: true, State: WakeOn}
	case f.Panel.Wake.LimitsHostTools && f.Proven:
		return WakeDecision{On: true, State: WakeOn, LimitHostTools: true}
	}
	return WakeDecision{State: WakeOff}
}
func panelDeclaresAgent(v *registrationwire.PanelManifest) bool {
	if v == nil || v.Panel == nil {
		return false
	}
	for _, s := range v.Panel.Sections {
		if s.Kind == registrationwire.PanelSectionKindAgent {
			return true
		}
	}
	return false
}
