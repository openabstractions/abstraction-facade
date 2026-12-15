package packaged

import (
	"context"
	"errors"
	"os"

	"github.com/openabstractions/abstraction-identity/fileid"
)

// Image is a program held inside an installed bundle.
type Image struct{ h fileid.Handle }

func (i *Image) Program() string       { return i.h.FileID().Path() }
func (i *Image) FileKey() string       { return i.h.FileID().Key() }
func (i *Image) FileID() fileid.FileID { return i.h.FileID() }
func (i *Image) File() *os.File        { return i.h.File() }

// Check reports whether the held file still has the path and key it was
// opened with.
func (i *Image) Check(ctx context.Context) error {
	now, err := fileid.Resolve(ctx, fileid.Self, i.Program(), fileid.Options{Links: fileid.RefuseLinks})
	if err != nil {
		return err
	}
	if now.Key() != i.FileKey() {
		return errors.New("packaged: the bundle's program changed")
	}
	return nil
}

func (i *Image) Close() error { return i.h.Close() }

// OpenInstalledBundleImage holds program inside the first bundle Launch
// Services registers for bundleID, in its order, whose file carries the
// signer carries checks.
func OpenInstalledBundleImage(ctx context.Context, bundleID, program string, carries func(*os.File) error) (*Image, error) {
	roots, err := bundleRoots(bundleID)
	if err != nil {
		return nil, err
	}
	h, err := firstCarryingProgram(ctx, roots, program, carries)
	if err != nil {
		return nil, err
	}
	return &Image{h: h}, nil
}

func Registrations(context.Context, string) ([]Registration, error) {
	return nil, errors.New("packaged: native registrations unavailable on this platform")
}
func OpenImage(context.Context, string, string) (*Image, error) {
	return nil, errors.New("packaged: native registered files unavailable on this platform")
}

// OpenInstalledImage needs a signer here: OpenInstalledBundleImage opens a
// bundle's program.
func OpenInstalledImage(context.Context, string, string) (*Image, error) {
	return nil, errors.New("packaged: a bundle's program opens with its signer check")
}
func MatchImage(context.Context, string, string, string) (*Image, bool, error) {
	return nil, false, errors.New("packaged: native registered files unavailable on this platform")
}
