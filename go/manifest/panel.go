package manifest

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/url"
	"path"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	configwire "github.com/openabstractions/abstraction-config/go/abstraction/config"
	"github.com/openabstractions/abstraction-facade/go/abstraction/facade/appmodel"
	registrationwire "github.com/openabstractions/abstraction-facade/go/abstraction/facade/registration"
	"github.com/openabstractions/abstraction-facade/go/internal/manifesttext"
	identity "github.com/openabstractions/abstraction-identity"
)

// MaxPanelManifestBytes bounds the Panel manifest's raw document, the
// PanelManifest record's own ceiling.
const MaxPanelManifestBytes = 65536

// PanePanelAPI is the one pane host API a pane section may declare.
const PanePanelAPI = "pane-host@1"

var (
	panelLocalName   = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)
	panelSettingName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)
	panelHexDigest   = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// ParsePanelManifest decodes an app's Panel manifest (ruling 2026-11-27
// panel-declarations, rulings 0 to 4, and ruling 2026-11-28
// adopters-declared-only 2.1 to 2.4) and checks it against application and
// offers, the name and declared commands of the application manifest it
// travels beside. It refuses the whole document on the first defect, naming
// it. A declaration grants nothing.
func ParsePanelManifest(data []byte, application string, offers []appmodel.DeclaredCommand) (*registrationwire.PanelManifest, error) {
	if len(data) > MaxPanelManifestBytes {
		return nil, errors.New("panel:size")
	}
	v, err := registrationwire.DecodePanelManifest(data)
	if err != nil {
		return nil, err
	}
	if err := ValidatePanelManifest(v, application, offers); err != nil {
		return nil, err
	}
	dropUncheckableHosts(v, application)
	return v, nil
}

// ParseKeptPanelManifest reads a kept Panel manifest as ParsePanelManifest
// does, except that a commands section whose inputs or command list no
// longer validate against offers is left out and its id returned in dropped. That happens
// when the kept application manifest no longer reads, or when an older
// runtime kept inputs it ignored. The rest of the document, its settings
// included, stays.
func ParseKeptPanelManifest(data []byte, application string, offers []appmodel.DeclaredCommand) (*registrationwire.PanelManifest, []string, error) {
	if len(data) > MaxPanelManifestBytes {
		return nil, nil, errors.New("panel:size")
	}
	v, err := registrationwire.DecodePanelManifest(data)
	adopterOmitted := err != nil
	if err != nil {
		// Earlier versions could keep unknown members verbatim. Keep the
		// ordinary Panel if those members are malformed adopter data.
		without, omitted := withoutKeptPanelAdopterFields(data)
		if !omitted {
			return nil, nil, err
		}
		v, err = registrationwire.DecodePanelManifest(without)
		if err != nil {
			return nil, nil, err
		}
	}
	if validatePanelAdopterDeclarations(v) != nil {
		v.AgentHost, v.Box, v.Wake = nil, nil, nil
		adopterOmitted = true
	}
	var dropped []string
	if v.Panel != nil {
		kept := make([]registrationwire.PanelSection, 0, len(v.Panel.Sections))
		for _, s := range v.Panel.Sections {
			if s.Kind == registrationwire.PanelSectionKindCommands && (len(s.Inputs) > 0 || len(s.Commands) > 0) && (validateInputs(s, offers) != nil || validateCommands(s, offers) != nil) {
				dropped = append(dropped, s.ID)
				continue
			}
			kept = append(kept, s)
		}
		v.Panel.Sections = kept
	}
	if err := ValidatePanelManifest(v, application, offers); err != nil {
		return nil, nil, err
	}
	if adopterOmitted {
		log.Printf("applications: malformed kept adopter declarations of %s are hidden", application)
	}
	dropUncheckableHosts(v, application)
	return v, dropped, nil
}

// Keep the other keys and encoded values in their original wire order,
// including any duplicate keys, so the generated reader still judges them.
func withoutKeptPanelAdopterFields(data []byte) ([]byte, bool) {
	d := json.NewDecoder(bytes.NewReader(data))
	start, err := d.Token()
	if err != nil || start != json.Delim('{') {
		return nil, false
	}
	out := []byte{'{'}
	omitted := false
	for d.More() {
		offset := d.InputOffset()
		token, err := d.Token()
		key, ok := token.(string)
		if err != nil || !ok {
			return nil, false
		}
		wireKey := bytes.TrimSpace(data[offset:d.InputOffset()])
		wireKey = bytes.TrimSpace(bytes.TrimPrefix(wireKey, []byte{','}))
		var value json.RawMessage
		if err := d.Decode(&value); err != nil {
			return nil, false
		}
		if key == "agent_host" || key == "box" || key == "wake" {
			omitted = true
			continue
		}
		if len(out) > 1 {
			out = append(out, ',')
		}
		out = append(out, wireKey...)
		out = append(out, ':')
		out = append(out, value...)
	}
	end, err := d.Token()
	if err != nil || end != json.Delim('}') || d.Decode(new(json.RawMessage)) != io.EOF {
		return nil, false
	}
	return append(out, '}'), omitted
}

// ValidatePanelManifest applies the Panel manifest's declaration checks.
// offers is the application manifest's declared commands, which a section's
// inputs name.
func ValidatePanelManifest(v *registrationwire.PanelManifest, application string, offers []appmodel.DeclaredCommand) error {
	if v == nil || v.Name != application || application == "" {
		return errors.New("panel:name")
	}
	if len(v.Settings) > 16 {
		return errors.New("panel:settings")
	}
	declared := map[string]bool{}
	for _, s := range v.Settings {
		if err := validateSetting(s, application); err != nil {
			return err
		}
		if declared[s.Key] {
			return errors.New("setting:" + s.Key)
		}
		declared[s.Key] = true
	}
	if v.Panel == nil {
		return validatePanelAdopterDeclarations(v)
	}
	if len(v.Panel.Sections) > 16 {
		return errors.New("panel:sections")
	}
	ids := map[string]bool{}
	agent := false
	for _, section := range v.Panel.Sections {
		if !panelLocalName.MatchString(section.ID) || ids[section.ID] {
			return errors.New("section:" + section.ID)
		}
		ids[section.ID] = true
		if section.Kind == registrationwire.PanelSectionKindAgent {
			if agent {
				return errors.New("section:" + section.ID + ":agent")
			}
			agent = true
		}
		if err := validateSection(section, declared, offers); err != nil {
			return errors.New("section:" + section.ID + ":" + err.Error())
		}
	}
	return validatePanelAdopterDeclarations(v)
}

func validatePanelAdopterDeclarations(v *registrationwire.PanelManifest) error {
	if h := v.AgentHost; h != nil {
		if err := validateDeclaredHost(h); err != nil {
			return errors.New("agent_host:" + err.Error())
		}
	}
	if v.Box != nil && v.Box.Host != nil {
		if err := validateDeclaredHost(v.Box.Host); err != nil {
			return errors.New("box:host:" + err.Error())
		}
	}
	if v.Box != nil && v.Box.HostDownload != nil {
		if v.Box.Host == nil {
			return errors.New("box:host_download:host")
		}
		if err := validateProgramDownload(v.Box.HostDownload); err != nil {
			return errors.New("box:host_download:" + err.Error())
		}
	}
	if v.Wake != nil && !panelDeclaresAgent(v) {
		return errors.New("wake:agent")
	}
	if v.Box != nil {
		if len(v.Box.Widenings) > 8 {
			return errors.New("box:widenings")
		}
		seen := map[string]bool{}
		for _, w := range v.Box.Widenings {
			if (w.Kind != "ancestor-attributes" && w.Kind != "write-attributes") || seen[w.Kind] || strings.TrimSpace(w.Reason) == "" {
				return errors.New("box:widening")
			}
			seen[w.Kind] = true
		}
	}
	return nil
}

// validateProgramDownload checks where a declared program is fetched: an
// https url with a host, a lowercase hex SHA-256, a positive size and, for an
// archive, a clean relative member path.
func validateProgramDownload(d *registrationwire.ProgramDownload) error {
	u, err := url.Parse(d.URL)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return errors.New("url")
	}
	if len(d.SHA256) != 64 || strings.Trim(d.SHA256, "0123456789abcdef") != "" {
		return errors.New("sha256")
	}
	if d.Size < 1 {
		return errors.New("size")
	}
	if d.Member != "" && (!validPanelRelativePath(d.Member) || strings.ContainsAny(d.Member, `<>"|?*`)) {
		return errors.New("member")
	}
	return nil
}

// validateDeclaredHost checks an agent_host or box.host pin: a clean
// relative program path, a P-06 signer key and an optional uninstall entry.
func validateDeclaredHost(h *registrationwire.AgentHost) error {
	if !validPanelRelativePath(h.Program) || strings.ContainsAny(h.Program, `<>"|?*`) {
		return errors.New("program")
	}
	for _, part := range strings.Split(h.Program, "/") {
		if strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") {
			return errors.New("program")
		}
	}
	if h.PackageFamily != "" && h.BundleID != "" {
		return errors.New("package_family")
	}
	if h.PackageFamily != "" && !panelPackageFamily.MatchString(h.PackageFamily) {
		return errors.New("package_family")
	}
	if h.BundleID != "" && !panelBundleID.MatchString(h.BundleID) {
		return errors.New("bundle_id")
	}
	form, err := DeclaredSignerForm(h.Signer)
	if err != nil {
		return errors.New("signer")
	}
	if h.BundleID != "" && form != SignerMacSubject && form != SignerCertificateSubject && form != SignerDevSubject {
		return errors.New("signer")
	}
	if h.UninstallKey != "" && (h.PackageFamily != "" || h.BundleID != "") {
		return errors.New("uninstall_key")
	}
	if key := h.UninstallKey; key != "" && (!validPanelRelativePath(key) || strings.Contains(key, "/")) {
		return errors.New("uninstall_key")
	}
	if h.Tested != nil && !validTested(h.Tested) {
		return errors.New("tested")
	}
	seen := map[string]bool{}
	for _, name := range h.Programs {
		// A file name with no folder, unique without regard to case.
		folded := strings.ToLower(name)
		if name == "" || name == "." || name == ".." || len(name) > 255 || seen[folded] ||
			strings.ContainsAny(name, `/\:<>"|?*`) || strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") || !validPanelRelativePath(name) {
			return errors.New("programs")
		}
		seen[folded] = true
	}
	var others []string
	for _, name := range h.OtherNames {
		if !validOtherName(name) {
			return errors.New("other_names")
		}
		for _, other := range others {
			if strings.EqualFold(other, name) {
				return errors.New("other_names")
			}
		}
		others = append(others, name)
	}
	return nil
}

// validOtherName reports a name of 1 to 64 bytes of valid UTF-8 with no
// control, line-break or direction character and no space at either end.
func validOtherName(name string) bool {
	if name == "" || len(name) > 64 || !utf8.ValidString(name) || strings.TrimSpace(name) != name {
		return false
	}
	for _, r := range name {
		if unicode.IsControl(r) || unicode.In(r, unicode.Zl, unicode.Zp) || unicode.Is(unicode.Bidi_Control, r) {
			return false
		}
	}
	return true
}

func validateSection(s registrationwire.PanelSection, declared map[string]bool, offers []appmodel.DeclaredCommand) error {
	if strings.TrimSpace(s.Title) == "" || len(s.Title) > 80 {
		return errors.New("title")
	}
	if s.Context != "" && !panelLocalName.MatchString(s.Context) {
		return errors.New("context")
	}
	usesContext, usesKeys, usesPane, usesInputs, usesCommands := false, false, false, false, false
	switch s.Kind {
	case registrationwire.PanelSectionKindStatus:
		if s.Context == "" {
			return errors.New("context")
		}
		usesContext = true
	case registrationwire.PanelSectionKindCommands:
		if err := validateInputs(s, offers); err != nil {
			return err
		}
		if err := validateCommands(s, offers); err != nil {
			return err
		}
		usesContext, usesInputs, usesCommands = true, true, true
	case registrationwire.PanelSectionKindSettings:
		if len(s.Keys) == 0 || len(s.Keys) > 16 {
			return errors.New("keys")
		}
		seen := map[string]bool{}
		for _, key := range s.Keys {
			if !declared[key] || seen[key] {
				return errors.New("key:" + key)
			}
			seen[key] = true
		}
		usesKeys = true
	case registrationwire.PanelSectionKindFolders:
	case registrationwire.PanelSectionKindPane:
		if s.Pane == nil || !validPane(*s.Pane) {
			return errors.New("pane")
		}
		usesPane = true
	case registrationwire.PanelSectionKindAgent:
	default:
		return errors.New("kind")
	}
	if !usesContext && s.Context != "" || !usesKeys && len(s.Keys) > 0 || !usesPane && s.Pane != nil || !usesInputs && len(s.Inputs) > 0 || !usesCommands && len(s.Commands) > 0 {
		return errors.New("member")
	}
	return nil
}

// validateInputs checks a commands section's inputs (ruling 2026-11-28
// adopters-declared-only 2.2): at most four, each naming a command offers
// declares in a class other than propose, at most once in the section, with
// a member in the local-name grammar and a known source. entity needs the
// section's context.
func validateInputs(s registrationwire.PanelSection, offers []appmodel.DeclaredCommand) error {
	if len(s.Inputs) > 4 {
		return errors.New("inputs")
	}
	seen := map[string]bool{}
	for _, in := range s.Inputs {
		bad := errors.New("input:" + in.Command)
		i := slices.IndexFunc(offers, func(c appmodel.DeclaredCommand) bool { return c.Name == in.Command })
		if i < 0 || offers[i].Class == appmodel.CommandClassPropose || seen[in.Command] || !panelLocalName.MatchString(in.Member) {
			return bad
		}
		seen[in.Command] = true
		switch in.Source {
		case registrationwire.PanelInputSourceEntity:
			if s.Context == "" {
				return bad
			}
		case registrationwire.PanelInputSourceFolder:
		default:
			return bad
		}
	}
	return nil
}

// validateCommands checks a commands section's command list (ruling
// 2026-11-28 adopters-declared-only amendment B): at most sixteen, each a
// command offers declares in a class other than propose, each once, and
// every inputs command among them. An absent list passes.
func validateCommands(s registrationwire.PanelSection, offers []appmodel.DeclaredCommand) error {
	if len(s.Commands) == 0 {
		return nil
	}
	if len(s.Commands) > 16 {
		return errors.New("commands")
	}
	seen := map[string]bool{}
	for _, name := range s.Commands {
		i := slices.IndexFunc(offers, func(c appmodel.DeclaredCommand) bool { return c.Name == name })
		if i < 0 || offers[i].Class == appmodel.CommandClassPropose || seen[name] {
			return errors.New("command:" + name)
		}
		seen[name] = true
	}
	for _, in := range s.Inputs {
		if !seen[in.Command] {
			return errors.New("command:" + in.Command)
		}
	}
	return nil
}

func validPane(p registrationwire.PanelPane) bool {
	return validPanelRelativePath(p.Bundle) && panelHexDigest.MatchString(p.SHA256) && p.API == PanePanelAPI
}

// A Windows package family name is "<name>_<13-character publisher id>";
// a macOS bundle identifier is reverse-DNS.
var (
	panelPackageFamily = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]{0,49}_[a-z0-9]{13}$`)
	panelBundleID      = regexp.MustCompile(`^[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)+$`)
)

func validPanelRelativePath(p string) bool {
	return p != "" && len(p) <= 256 && !strings.ContainsAny(p, `\:`) && !path.IsAbs(p) &&
		path.Clean(p) == p && p != "." && p != ".." && !strings.HasPrefix(p, "../")
}

// catalogueKeyTaken reports a key the config catalogue holds or one under a
// catalogue key's prefix (download.).
func catalogueKeyTaken(key, application string) bool {
	for _, d := range configwire.ConfigKeyDescriptors() {
		if d.Key == key {
			return true
		}
		if prefix, _, dotted := strings.Cut(d.Key, "."); dotted && (prefix == application || strings.HasPrefix(key, prefix+".")) {
			return true
		}
	}
	return false
}

func validateSetting(s registrationwire.SettingDeclaration, application string) error {
	bad := errors.New("setting:" + s.Key)
	setting, own := strings.CutPrefix(s.Key, application+".")
	if !own || !panelSettingName.MatchString(setting) || len(s.Key) > 64 || catalogueKeyTaken(s.Key, application) {
		return bad
	}
	if d := strings.TrimSpace(s.Description); d == "" || len(s.Description) > 512 {
		return bad
	}
	ranged := s.Minimum != nil || s.Maximum != nil
	if ranged && (s.Minimum == nil || s.Maximum == nil || *s.Minimum > *s.Maximum) {
		return bad
	}
	inRange := func(n int64) bool { return !ranged || *s.Minimum <= n && n <= *s.Maximum }
	switch s.Kind {
	case registrationwire.SettingKindBoolean:
		if ranged || len(s.Choices) > 0 || s.DefaultNumber != nil || s.DefaultText != "" {
			return bad
		}
	case registrationwire.SettingKindInteger, registrationwire.SettingKindBytes, registrationwire.SettingKindDuration:
		if len(s.Choices) > 0 || s.DefaultBoolean || s.DefaultText != "" || s.DefaultNumber == nil || !inRange(*s.DefaultNumber) {
			return bad
		}
		if s.Kind != registrationwire.SettingKindInteger && (*s.DefaultNumber < 0 || ranged && *s.Minimum < 0) {
			return bad
		}
	case registrationwire.SettingKindText:
		if ranged || len(s.Choices) > 0 || s.DefaultBoolean || s.DefaultNumber != nil {
			return bad
		}
	case registrationwire.SettingKindChoice:
		if ranged || len(s.Choices) == 0 || len(s.Choices) > 16 || s.DefaultBoolean || s.DefaultNumber != nil || !slices.Contains(s.Choices, s.DefaultText) {
			return bad
		}
		seen := map[string]bool{}
		for _, c := range s.Choices {
			if c == "" || seen[c] {
				return bad
			}
			seen[c] = true
		}
	default:
		return bad
	}
	return nil
}

// SettingDescriptor is the config descriptor of one validated app setting:
// the app's group, live apply, user as its lowest location and its declared
// default.
func SettingDescriptor(application string, s registrationwire.SettingDeclaration) configwire.KeyDescriptor {
	d := configwire.KeyDescriptor{Key: s.Key, Description: s.Description, Group: application, Apply: configwire.ApplyModeLive,
		Lockable: s.Lockable, LowestLocation: configwire.LocationUser, Choices: slices.Clone(s.Choices)}
	if s.Minimum != nil && s.Maximum != nil {
		d.Range = &configwire.ValueRange{Min: *s.Minimum, Max: *s.Maximum}
	}
	number := int64(0)
	if s.DefaultNumber != nil {
		number = *s.DefaultNumber
	}
	switch s.Kind {
	case registrationwire.SettingKindBoolean:
		d.Kind = configwire.ValueKindBoolean
		d.Default = &configwire.Value{Kind: d.Kind, Boolean: s.DefaultBoolean}
	case registrationwire.SettingKindInteger:
		d.Kind = configwire.ValueKindInteger
		d.Default = &configwire.Value{Kind: d.Kind, Integer: number}
	case registrationwire.SettingKindBytes:
		d.Kind = configwire.ValueKindBytes
		d.Default = &configwire.Value{Kind: d.Kind, Bytes: number}
	case registrationwire.SettingKindDuration:
		d.Kind = configwire.ValueKindDuration
		d.Default = &configwire.Value{Kind: d.Kind, DurationMs: number}
	case registrationwire.SettingKindText:
		d.Kind = configwire.ValueKindText
		d.Default = &configwire.Value{Kind: d.Kind, Text: s.DefaultText}
	case registrationwire.SettingKindChoice:
		d.Kind = configwire.ValueKindChoice
		d.Default = &configwire.Value{Kind: d.Kind, Choice: s.DefaultText}
	}
	return d
}

// ValidName reports an application manifest's name grammar.
func ValidName(name string) bool { return manifesttext.Name.MatchString(name) }

// SignerForm names a spelling of agent_host.signer.
type SignerForm string

const (
	// SignerWindowsKey is authenticode-dn-sha256: and 64 lowercase hex digits.
	SignerWindowsKey SignerForm = "authenticode-dn-sha256"
	// SignerCertificateSubject is a publisher subject of a certificate
	// subject's attributes, as Windows and Linux name a publisher.
	SignerCertificateSubject SignerForm = "publisher-certificate"
	// SignerMacSubject is publisher:<team>/<signing identifier>.
	SignerMacSubject SignerForm = "publisher-team"
	// SignerDevSubject is a dev-publisher: subject.
	SignerDevSubject SignerForm = "dev-publisher"
)

// DeclaredSignerForm reads the form of a declared signer. A form this
// version does not know answers its own word, "<word>:" with the text after
// it unread. A known form with a malformed value, and a signer with no form
// word, answer an error.
func DeclaredSignerForm(signer string) (SignerForm, error) {
	const windowsKey = "authenticode-dn-sha256:"
	if digest, ok := strings.CutPrefix(signer, windowsKey); ok {
		if !panelHexDigest.MatchString(digest) {
			return "", errors.New("signer")
		}
		return SignerWindowsKey, nil
	}
	if strings.HasPrefix(signer, identity.PublisherSubjectPrefix) || strings.HasPrefix(signer, identity.DevPublisherSubjectPrefix) {
		p, ok := identity.ParsePublisherSubject(signer)
		switch {
		case !ok:
			return "", errors.New("signer")
		case p.Dev != "":
			return SignerDevSubject, nil
		case p.Team != "":
			if !panelTeamID.MatchString(p.Team) || !panelBundleID.MatchString(p.Product) {
				return "", errors.New("signer")
			}
			return SignerMacSubject, nil
		}
		return SignerCertificateSubject, nil
	}
	word, text, ok := strings.Cut(signer, ":")
	if !ok || text == "" || !panelSignerWord.MatchString(word) || len(signer) > 1024 || !utf8.ValidString(signer) {
		return "", errors.New("signer")
	}
	return SignerForm(word), nil
}

// SignerCheckable reports whether a runtime on goos checks a signer of form
// against a held file.
func SignerCheckable(form SignerForm, goos string) bool {
	switch goos {
	case "windows":
		return form == SignerWindowsKey || form == SignerCertificateSubject || form == SignerDevSubject
	case "linux":
		return form == SignerCertificateSubject || form == SignerDevSubject
	case "darwin":
		return form == SignerMacSubject
	}
	return false
}

// hostSignerChecked reports whether a runtime on goos checks a declared
// host's signer before it starts the host. Linux finds the host by its path
// only.
func hostSignerChecked(goos string) bool { return goos != "linux" }

// dropUncheckableHosts applies dropHostsOn for this system.
func dropUncheckableHosts(v *registrationwire.PanelManifest, application string) {
	dropHostsOn(v, application, runtime.GOOS)
}

// dropHostsOn leaves out a declared host whose signer a runtime on goos
// checks and cannot check in this form, with the agent sections that depend
// on it, and logs the app and the form. Where the system checks no signer,
// the host stays and one line says its signer is not checked. The rest of
// the document stands.
func dropHostsOn(v *registrationwire.PanelManifest, application, goos string) {
	if !hostSignerChecked(goos) {
		if v.AgentHost != nil && v.AgentHost.Signer != "" {
			log.Printf("applications: the agent host of %s is found by its path; this system does not check its signer", application)
		}
		return
	}
	if h := v.AgentHost; h != nil {
		if form, err := DeclaredSignerForm(h.Signer); err == nil && !SignerCheckable(form, goos) {
			log.Printf("applications: the agent host of %s is absent: this system cannot check a %s signer", application, form)
			v.AgentHost, v.Wake = nil, nil
		}
	}
	if v.Box != nil && v.Box.Host != nil {
		if form, err := DeclaredSignerForm(v.Box.Host.Signer); err == nil && !SignerCheckable(form, goos) {
			log.Printf("applications: the box host of %s is absent: this system cannot check a %s signer", application, form)
			v.Box.Host, v.Box.HostDownload = nil, nil
		}
	}
}

var (
	panelTeamID     = regexp.MustCompile(`^[A-Z0-9]{10}$`)
	panelSignerWord = regexp.MustCompile(`^[a-z][a-z0-9-]{0,63}$`)
)
