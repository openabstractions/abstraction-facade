package packaged

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unsafe"

	identity "github.com/openabstractions/abstraction-identity"
	"github.com/openabstractions/abstraction-identity/fileid"
	"github.com/openabstractions/abstraction-storage/go/layout"
	"golang.org/x/sys/windows"
)

type Image struct {
	mu           sync.Mutex
	registration Registration
	relative     string
	holds        []fileid.Handle
	id           fileid.FileID
	closed       bool
}

func (i *Image) Program() string       { return i.id.Path() }
func (i *Image) FileKey() string       { return i.id.Key() }
func (i *Image) FileID() fileid.FileID { return i.id }

// File is borrowed until Close; callers must not close it.
func (i *Image) File() *os.File {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed {
		return nil
	}
	return i.holds[len(i.holds)-1].File()
}
func (i *Image) Close() error {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed {
		return nil
	}
	i.closed = true
	return closeHandles(i.holds)
}

func closeHandles(handles []fileid.Handle) error {
	var errs []error
	for n := len(handles) - 1; n >= 0; n-- {
		errs = append(errs, handles[n].Close())
	}
	return errors.Join(errs...)
}

// OpenImage trusts only the single current-user OS registration as its root.
// It never claims an ancestor walk above that registered root. Each bounded
// relative component uses canonical Beneath/RefuseLinks; directories retain
// read/write sharing without delete, and the regular file shares read only.
func OpenImage(ctx context.Context, family, relative string) (*Image, error) {
	return openRegisteredImage(ctx, family, relative, false)
}

// OpenInstalledImage is OpenImage for a package the OS installed into its
// package root, %ProgramFiles%\WindowsApps. A package registered in
// development mode from a loose folder, or installed on another volume, is
// refused: its files are writable by the account or by other admins' tools.
// The check compares paths and opens nothing above the package's own folder,
// which a standard account may not open.
func OpenInstalledImage(ctx context.Context, family, relative string) (*Image, error) {
	return openRegisteredImage(ctx, family, relative, true)
}

// packageRoot is %ProgramFiles%\WindowsApps in DOS form and as a volume GUID
// path, read from the known folder and its volume's mount point name.
func packageRoot() (dos, volume string, err error) {
	programFiles, err := layout.ProgramFiles()
	if err != nil {
		return "", "", err
	}
	dos = filepath.Join(programFiles, "WindowsApps")
	in, err := windows.UTF16PtrFromString(dos)
	if err != nil {
		return "", "", err
	}
	mount := make([]uint16, windows.MAX_PATH+1)
	if err := windows.GetVolumePathName(in, &mount[0], uint32(len(mount))); err != nil {
		return "", "", err
	}
	name := make([]uint16, 64)
	if err := windows.GetVolumeNameForVolumeMountPoint(&mount[0], &name[0], uint32(len(name))); err != nil {
		return "", "", err
	}
	mountPath, guid := windows.UTF16ToString(mount), windows.UTF16ToString(name)
	if len(dos) <= len(mountPath) || !fileid.PathNameWithin(dos, mountPath) {
		return "", "", errors.New("packaged: package root is not on its volume")
	}
	return dos, strings.TrimSuffix(guid, `\`) + `\` + dos[len(mountPath):], nil
}

// volumeNameGUID asks GetFinalPathNameByHandle for a \\?\Volume{GUID} path.
const volumeNameGUID = 0x1

// heldVolumePath is the volume GUID final path of a held handle.
func heldVolumePath(h fileid.Handle) (string, error) {
	f := h.File()
	if f == nil {
		return "", errors.New("packaged: hold closed")
	}
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n, err := windows.GetFinalPathNameByHandle(windows.Handle(f.Fd()), &buf[0], uint32(len(buf)), volumeNameGUID)
	if err != nil {
		return "", err
	}
	if int(n) >= len(buf) {
		return "", errors.New("packaged: held path too long")
	}
	return windows.UTF16ToString(buf[:n]), nil
}

// underPackageRoot admits a path naming one folder directly inside root,
// compared by name through identity's path owner; it opens nothing.
func underPackageRoot(root, path string) error {
	if !fileid.PathNameWithin(path, root) || !fileid.SamePathName(filepath.Dir(path), filepath.Clean(root)) {
		return fmt.Errorf("packaged: %s is outside the OS package root %s", path, root)
	}
	return nil
}

func openRegisteredImage(ctx context.Context, family, relative string, installed bool) (*Image, error) {
	rows, err := Registrations(ctx, family)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, ErrNotRegistered
	}
	if len(rows) != 1 {
		return nil, errors.New("packaged: registered product is ambiguous")
	}
	var volumeRoot string
	if installed {
		dosRoot, v, err := packageRoot()
		if err != nil {
			return nil, err
		}
		if err := underPackageRoot(dosRoot, filepath.Clean(rows[0].Path)); err != nil {
			return nil, err
		}
		volumeRoot = v
	}
	i, err := openImage(ctx, rows[0], relative)
	if err != nil {
		return nil, err
	}
	if installed {
		held, err := heldVolumePath(i.holds[0])
		if err == nil {
			err = underPackageRoot(volumeRoot, held)
		}
		if err != nil {
			return nil, errors.Join(err, i.Close())
		}
	}
	if err := i.Check(ctx); err != nil {
		return nil, errors.Join(err, i.Close())
	}
	return i, nil
}

func imageParts(relative string) ([]string, error) {
	if relative == "" || len(relative) > 4096 || filepath.IsAbs(relative) || filepath.VolumeName(relative) != "" || strings.HasPrefix(relative, "/") || strings.HasPrefix(relative, `\`) {
		return nil, errors.New("packaged: invalid relative image")
	}
	parts := strings.FieldsFunc(relative, func(r rune) bool { return r == '/' || r == '\\' })
	if len(parts) == 0 || len(parts) > 16 {
		return nil, errors.New("packaged: image depth exceeds bound")
	}
	for _, part := range parts {
		if err := fileid.SafeName(part); err != nil {
			return nil, err
		}
	}
	return parts, nil
}

func openImage(ctx context.Context, registration Registration, relative string) (*Image, error) {
	return openImageAfterHold(ctx, registration, relative, nil)
}

func openImageAfterHold(ctx context.Context, registration Registration, relative string, afterHold func(string)) (*Image, error) {
	parts, err := imageParts(relative)
	if err != nil {
		return nil, err
	}
	root, err := openRegisteredRoot(ctx, registration.Path)
	if err != nil {
		return nil, fmt.Errorf("packaged: registered root hold: %w", err)
	}
	i := &Image{registration: registration, relative: relative, holds: []fileid.Handle{root}}
	fail := func(err error) (*Image, error) { return nil, errors.Join(err, i.Close()) }
	if afterHold != nil {
		afterHold(root.FileID().Path())
	}
	parent := root
	for n, part := range parts {
		if err := ctx.Err(); err != nil {
			return fail(err)
		}
		last := n == len(parts)-1
		next, err := parent.Beneath(part, fileid.Options{Read: last})
		if err != nil {
			return fail(fmt.Errorf("packaged: relative component %s: %w", part, err))
		}
		if next.FileID().IsDir() == last || last && next.FileID().Links() != 1 {
			next.Close()
			return fail(errors.New("packaged: image component has wrong kind or multiple names"))
		}
		held, err := holdDescriptor(ctx, next, !last)
		if err != nil {
			return fail(errors.Join(fmt.Errorf("packaged: descriptor hold %s: %w", part, err), next.Close()))
		}
		if err := next.Close(); err != nil {
			held.Close()
			return fail(err)
		}
		i.holds = append(i.holds, held)
		if !last && afterHold != nil {
			afterHold(held.FileID().Path())
		}
		parent = held
	}
	i.id = parent.FileID()
	return i, nil
}

func openRegisteredRoot(ctx context.Context, path string) (fileid.Handle, error) {
	if !filepath.IsAbs(path) {
		return fileid.Handle{}, errors.New("packaged: OS registration path is not absolute")
	}
	if err := identity.LocalPath(path); err != nil {
		return fileid.Handle{}, err
	}
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return fileid.Handle{}, err
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.SECURITY_SQOS_PRESENT|windows.SECURITY_IDENTIFICATION, 0)
	if err != nil {
		return fileid.Handle{}, fmt.Errorf("root native open: %w", err)
	}
	f := os.NewFile(uintptr(h), path)
	root, err := fileid.FromFile(ctx, f)
	if err != nil {
		return fileid.Handle{}, errors.Join(fmt.Errorf("root descriptor facts: %w", err), f.Close())
	}
	if err := f.Close(); err != nil {
		return fileid.Handle{}, errors.Join(err, root.Close())
	}
	if !root.FileID().IsDir() {
		return fileid.Handle{}, errors.Join(errors.New("packaged: registered root is not a directory"), root.Close())
	}
	return root, nil
}

func holdDescriptor(ctx context.Context, source fileid.Handle, directory bool) (fileid.Handle, error) {
	access, share := uint32(windows.FILE_GENERIC_READ), uint32(windows.FILE_SHARE_READ)
	options := uint32(windows.FILE_NON_DIRECTORY_FILE)
	if directory {
		access = windows.FILE_GENERIC_READ
		share |= windows.FILE_SHARE_WRITE
		options = windows.FILE_DIRECTORY_FILE
	}
	name, err := windows.NewNTUnicodeString("")
	if err != nil {
		return fileid.Handle{}, err
	}
	qos := windows.SECURITY_QUALITY_OF_SERVICE{Length: uint32(unsafe.Sizeof(windows.SECURITY_QUALITY_OF_SERVICE{})), ImpersonationLevel: windows.SecurityIdentification}
	oa := windows.OBJECT_ATTRIBUTES{Length: uint32(unsafe.Sizeof(windows.OBJECT_ATTRIBUTES{})), RootDirectory: windows.Handle(source.File().Fd()), ObjectName: name, Attributes: windows.OBJ_CASE_INSENSITIVE, SecurityQoS: &qos}
	var native windows.Handle
	var iosb windows.IO_STATUS_BLOCK
	err = windows.NtCreateFile(&native, access, &oa, &iosb, nil, 0, share, windows.FILE_OPEN, options|windows.FILE_OPEN_REPARSE_POINT|windows.FILE_SYNCHRONOUS_IO_NONALERT|windows.FILE_OPEN_FOR_BACKUP_INTENT, 0, 0)
	if err != nil {
		return fileid.Handle{}, err
	}
	f := os.NewFile(uintptr(native), source.FileID().Path())
	h, err := fileid.FromFile(ctx, f)
	if err != nil {
		return fileid.Handle{}, errors.Join(err, f.Close())
	}
	if err := f.Close(); err != nil {
		return fileid.Handle{}, errors.Join(err, h.Close())
	}
	if !h.FileID().Equal(source.FileID()) {
		return fileid.Handle{}, errors.Join(errors.New("packaged: descriptor identity changed"), h.Close())
	}
	return h, nil
}

func (i *Image) Check(ctx context.Context) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed {
		return errors.New("packaged: image is closed")
	}
	rows, err := Registrations(ctx, i.registration.Family)
	if err != nil {
		return err
	}
	if len(rows) != 1 || rows[0].Name != i.registration.Name {
		return errors.New("packaged: registration changed")
	}
	root, err := openRegisteredRoot(ctx, rows[0].Path)
	if err != nil {
		return err
	}
	if !root.FileID().Equal(i.holds[0].FileID()) {
		return errors.Join(errors.New("packaged: registered root identity changed"), root.Close())
	}
	fresh, err := root.Beneath(i.relative, fileid.Options{Links: fileid.RefuseLinks})
	if err != nil {
		return errors.Join(err, root.Close())
	}
	same := fresh.FileID().Equal(i.id) && !fresh.FileID().IsDir() && fresh.FileID().Links() == 1
	closed := errors.Join(fresh.Close(), root.Close())
	if !same {
		return errors.Join(errors.New("packaged: named image identity changed"), closed)
	}
	return errors.Join(ctx.Err(), closed)
}

// MatchImage accepts only the exact OS-derived Program locator as a request
// selection. It opens no caller-supplied path and claims no alias equivalence.
// Identity and execution remain owned by the independently selected Image.
func MatchImage(ctx context.Context, family, relative, program string) (*Image, bool, error) {
	image, err := OpenImage(ctx, family, relative)
	if errors.Is(err, ErrNotRegistered) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	fail := func(err error) (*Image, bool, error) { return nil, false, errors.Join(err, image.Close()) }
	if program != image.Program() {
		return nil, false, image.Close()
	}
	if err := image.Check(ctx); err != nil {
		return fail(err)
	}
	return image, true, nil
}
