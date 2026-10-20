package applications

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	wire "github.com/openabstractions/abstraction-facade/go/abstraction/facade"
	"github.com/openabstractions/abstraction-facade/go/internal/descriptorinput"
	"github.com/openabstractions/abstraction-facade/go/internal/manifesttext"
)

// MaxApplicationDescriptorBytes bounds one JSON-encoded application manifest
// (facade.thrift, ApplicationDescriptor).
const MaxApplicationDescriptorBytes = 8192

var applicationName = manifesttext.Name

// ValidApplicationDescriptor holds an application manifest to the bounds
// facade.thrift states for ApplicationDescriptor and its activation recipe.
// The applications service applies it at Register; a program that shows a
// manifest before registering it applies the same check first.
func ValidApplicationDescriptor(v wire.ApplicationDescriptor) error {
	raw, err := json.Marshal(v)
	if err != nil || len(raw) > MaxApplicationDescriptorBytes {
		return errors.New("the application manifest is larger than 8192 encoded bytes")
	}
	if !applicationName.MatchString(v.Name) {
		return errors.New("the application name must be 1 to 64 lowercase letters, digits, '-' or '_'")
	}
	if !filepath.IsAbs(v.Program) || filepath.Clean(v.Program) != v.Program || len(v.Program) > 4096 || strings.ContainsRune(v.Program, 0) {
		return errors.New("the program must be a clean absolute path")
	}
	if len(v.Title) == 0 || len(v.Title) > 256 || len(v.StartGuidance) > 4096 {
		return errors.New("the title must be 1 to 256 bytes and the start guidance at most 4096")
	}
	if v.Activation == nil {
		return nil
	}
	r := v.Activation
	if len(r.Arguments) > 64 || r.ReadinessTimeoutMs < 100 || r.ReadinessTimeoutMs > 30000 {
		return errors.New("the activation recipe needs at most 64 arguments and a 100 to 30000 ms readiness budget")
	}
	if !applicationName.MatchString(r.Readiness.Name) || len(r.Readiness.Protocol) == 0 || len(r.Readiness.Protocol) > 128 || len(r.Readiness.Contract) > 256 {
		return errors.New("the readiness interface is invalid")
	}
	for _, argument := range r.Arguments {
		if len(argument) == 0 || len(argument) > 4096 || strings.ContainsRune(argument, 0) {
			return errors.New("each activation argument must be 1 to 4096 bytes without NUL")
		}
	}
	return nil
}

// ParseApplicationDescriptor reads one application manifest in the Facade's
// wire form (facade.thrift: name, program, title, start_guidance and the
// optional activation recipe). Unknown, duplicate or missing required fields,
// trailing data and a manifest outside ValidApplicationDescriptor are refused.
func ParseApplicationDescriptor(data []byte) (wire.ApplicationDescriptor, error) {
	return ParseApplicationDescriptorResolving(data, nil)
}

// ParseApplicationDescriptorResolving is ParseApplicationDescriptor for a
// manifest file whose program and activation arguments may name folders
// known only on the installing machine. resolve, when not nil, receives the
// program (program true) and then each argument, and returns the value the
// descriptor carries or refuses the manifest; the result is checked as
// ParseApplicationDescriptor checks it. The wire form is unchanged: a
// resolved descriptor holds literal paths.
func ParseApplicationDescriptorResolving(data []byte, resolve func(value string, program bool) (string, error)) (wire.ApplicationDescriptor, error) {
	if len(data) > MaxApplicationDescriptorBytes {
		return wire.ApplicationDescriptor{}, errors.New("the application manifest is larger than 8192 bytes")
	}
	in, err := descriptorinput.Decode(data)
	if err != nil {
		return wire.ApplicationDescriptor{}, fmt.Errorf("the application manifest is malformed: %w", err)
	}
	// File input permits omitted guidance; the service wire record remains
	// complete and contains the corresponding empty string.
	out := wire.ApplicationDescriptor{Name: in.Name, Program: in.Program, Title: in.Title,
		StartGuidance: in.StartGuidance, Activation: in.Activation}
	if resolve != nil {
		var err error
		if out.Program, err = resolve(out.Program, true); err != nil {
			return wire.ApplicationDescriptor{}, fmt.Errorf("the program: %w", err)
		}
		if out.Activation != nil {
			arguments := make([]string, len(out.Activation.Arguments))
			for i, argument := range out.Activation.Arguments {
				if arguments[i], err = resolve(argument, false); err != nil {
					return wire.ApplicationDescriptor{}, fmt.Errorf("activation argument %d: %w", i+1, err)
				}
			}
			out.Activation.Arguments = arguments
		}
	}
	if err := ValidApplicationDescriptor(out); err != nil {
		return wire.ApplicationDescriptor{}, err
	}
	if err := manifesttext.Validate(out); err != nil {
		return wire.ApplicationDescriptor{}, err
	}
	return out, nil
}
