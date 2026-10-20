package manifesttext

import (
	"fmt"
	wire "github.com/openabstractions/abstraction-facade/go/abstraction/facade"
	"regexp"
	"unicode"
	"unicode/utf8"
)

var Name = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// plainManifestText refuses a manifest whose shown text carries a control,
// format or separator character (Unicode Cc, Cf, Zl or Zp: bidirectional
// overrides such as U+202E, zero-width characters, NUL, U+2028 and U+2029)
// or invalid UTF-8. A person
// confirms the title, program and recipe as written; such a character could
// make them read as something else. The start guidance may hold line breaks
// and tabs.
type manifestText struct {
	name, value string
	breaks      bool // line breaks and tabs are allowed
}

func Validate(d wire.ApplicationDescriptor) error {
	fields := []manifestText{{"title", d.Title, false}, {"program", d.Program, false}, {"start guidance", d.StartGuidance, true}}
	if d.Activation != nil {
		for _, argument := range d.Activation.Arguments {
			fields = append(fields, manifestText{"activation argument", argument, false})
		}
		fields = append(fields, manifestText{"readiness protocol", d.Activation.Readiness.Protocol, false},
			manifestText{"readiness contract", d.Activation.Readiness.Contract, false})
	}
	for _, field := range fields {
		if !utf8.ValidString(field.value) {
			return fmt.Errorf("the %s is not valid UTF-8", field.name)
		}
		for _, r := range field.value {
			if field.breaks && (r == '\n' || r == '\t') {
				continue
			}
			if r == utf8.RuneError || unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp) {
				return fmt.Errorf("the %s holds the control or format character U+%04X", field.name, r)
			}
		}
	}
	return nil
}
