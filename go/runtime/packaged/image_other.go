//go:build !windows && !darwin

package packaged

import (
	"context"
	"errors"
	"github.com/openabstractions/abstraction-identity/fileid"
	"os"
)

type Image struct{}

func (*Image) Program() string       { return "" }
func (*Image) FileKey() string       { return "" }
func (*Image) FileID() fileid.FileID { return fileid.FileID{} }
func (*Image) File() *os.File        { return nil }
func (*Image) Check(context.Context) error {
	return errors.New("packaged: native registered files unavailable on this platform")
}
func (*Image) Close() error { return nil }
func Registrations(context.Context, string) ([]Registration, error) {
	return nil, errors.New("packaged: native registrations unavailable on this platform")
}
func OpenImage(context.Context, string, string) (*Image, error) {
	return nil, errors.New("packaged: native registered files unavailable on this platform")
}
func OpenInstalledImage(context.Context, string, string) (*Image, error) {
	return nil, errors.New("packaged: native registered files unavailable on this platform")
}
func MatchImage(context.Context, string, string, string) (*Image, bool, error) {
	return nil, false, errors.New("packaged: native registered files unavailable on this platform")
}
