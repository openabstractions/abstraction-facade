package applications

import (
	"reflect"

	wire "github.com/openabstractions/abstraction-facade/go/abstraction/facade"
)

// descriptorWords is every ApplicationDescriptor field that is display text
// or guidance alone. The same program may change these by registering again.
// Every other field, and every field added later, is identity or authority.
var descriptorWords = [...]func(*wire.ApplicationDescriptor){
	func(d *wire.ApplicationDescriptor) { d.Title = "" },
	func(d *wire.ApplicationDescriptor) { d.StartGuidance = "" },
}

// SameApplicationIdentity reports whether two descriptors differ at most in
// their words: the same name, the same program by sameProgram, and equal
// activation and every other field. A descriptor that differs only in words
// is the same app's newer or older entry; the last registration wins.
func SameApplicationIdentity(a, b wire.ApplicationDescriptor, sameProgram func(a, b string) bool) bool {
	if a.Name != b.Name || !sameProgram(a.Program, b.Program) {
		return false
	}
	a.Program, b.Program = "", ""
	for _, w := range descriptorWords {
		w(&a)
		w(&b)
	}
	return reflect.DeepEqual(a, b)
}
