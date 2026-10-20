//go:build !windows

package statetest

// ProtectTemp is a no-op outside Windows: a temporary folder there is the
// account's own with mode 0700.
func ProtectTemp() func() { return func() {} }
