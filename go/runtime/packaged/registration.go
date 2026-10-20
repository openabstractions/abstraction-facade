// Package packaged provides native registered-product file custody. Registration
// metadata names a root; canonical native descriptors own object identity.
package packaged

import "errors"

var ErrNotRegistered = errors.New("packaged: product is not registered for this account")

type Registration struct{ Name, Family, Path string }
