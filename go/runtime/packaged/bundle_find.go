package packaged

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	identity "github.com/openabstractions/abstraction-identity"
	"github.com/openabstractions/abstraction-identity/fileid"
)

// ErrNoBundleCarries answers a bundle lookup where no registered bundle of
// the id holds the program with the signer.
var ErrNoBundleCarries = errors.New("packaged: no installed bundle holds the program with its signer")

// firstCarryingProgram opens program inside each bundle root in order,
// refusing every link on the way, and answers the first single-named
// regular file that carries the signer. A root whose file cannot be opened
// or does not carry it is passed over.
func firstCarryingProgram(ctx context.Context, roots []string, program string, carries func(*os.File) error) (fileid.Handle, error) {
	if program == "" || filepath.IsAbs(program) || !filepath.IsLocal(filepath.FromSlash(program)) {
		return fileid.Handle{}, errors.New("packaged: a relative program inside the bundle is required")
	}
	var causes []error
	for _, root := range roots {
		if err := ctx.Err(); err != nil {
			return fileid.Handle{}, err
		}
		if !filepath.IsAbs(root) {
			continue
		}
		h, err := fileid.Open(ctx, fileid.Self, filepath.Join(root, filepath.FromSlash(program)), fileid.Options{Links: fileid.RefuseLinks, Read: true})
		if err != nil {
			causes = append(causes, err)
			continue
		}
		info, err := h.File().Stat()
		if err == nil && (h.FileID().IsDir() || h.FileID().Links() != 1 || !info.Mode().IsRegular()) {
			err = errors.New("packaged: the bundle's program is not a single-named regular file")
		}
		if err == nil {
			err = carries(h.File())
		}
		if err == nil {
			return h, nil
		}
		causes = append(causes, err, h.Close())
	}
	return fileid.Handle{}, errors.Join(append([]error{ErrNoBundleCarries}, causes...)...)
}

var bundleTeam = regexp.MustCompile(`^[A-Z0-9]{10}$`)

// bundleSigner reads the Developer ID team and signing identifier of a
// publisher subject publisher:<team>/<signing identifier>. Every other
// signer answers an error: a bundle's program proves only that form.
func bundleSigner(signer string) (team, identifier string, err error) {
	p, ok := identity.ParsePublisherSubject(signer)
	if !ok || p.Dev != "" || !bundleTeam.MatchString(p.Team) || p.Product == "" {
		return "", "", errors.New("packaged: a bundle's signer is publisher:<team>/<signing identifier>")
	}
	return p.Team, p.Product, nil
}

// listBundleRoots lists the bundles registered for an id; tests replace it.
var listBundleRoots = bundleRoots

// openSignedBundle holds program inside the first bundle registered for
// bundleID whose file carries the Developer ID Application signature signer
// names, and answers that bundle's folder.
func openSignedBundle(ctx context.Context, bundleID, program, signer string) (fileid.Handle, string, error) {
	team, identifier, err := bundleSigner(signer)
	if err != nil {
		return fileid.Handle{}, "", err
	}
	roots, err := listBundleRoots(bundleID)
	if err != nil {
		return fileid.Handle{}, "", err
	}
	h, err := firstCarryingProgram(ctx, roots, program, func(f *os.File) error {
		return bundleProgramCarries(f, team, identifier)
	})
	if err != nil {
		return fileid.Handle{}, "", err
	}
	root := strings.TrimSuffix(h.FileID().Path(), string(filepath.Separator)+filepath.FromSlash(program))
	return h, root, nil
}

// SignedBundleRoot answers the folder of the first bundle registered for
// bundleID whose program carries signer, publisher:<team>/<signing
// identifier>. ErrNoBundleCarries: no registered bundle holds it.
func SignedBundleRoot(ctx context.Context, bundleID, program, signer string) (string, error) {
	h, root, err := openSignedBundle(ctx, bundleID, program, signer)
	if err != nil {
		return "", err
	}
	return root, h.Close()
}
