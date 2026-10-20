package applications

import wire "github.com/openabstractions/abstraction-facade/go/abstraction/facade"

// ShippedDeclaration reports whether standings give the declaration product
// standing: an entry of its name and program reads product. A declaration
// the list does not carry, or carries under another program, reads as
// third_party.
func ShippedDeclaration(standings []wire.ProviderStanding, declaration wire.Declaration) bool {
	for _, s := range standings {
		if s.Name == declaration.Name && s.Program == declaration.Program {
			return s.Standing == wire.ProductStandingProduct
		}
	}
	return false
}
