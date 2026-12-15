//go:build !windows

package supervision

// EndWithThisProcess changes nothing here: this system has no job that ends
// a process tree with the process that holds it.
func EndWithThisProcess() error { return nil }
