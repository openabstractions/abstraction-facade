package programfiles

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
)

// ReadArchiveFiles verifies a pinned archive and returns the bytes of each
// regular file entry whose name is in names, by name. An entry above limit
// bytes refuses the read. A name the archive lacks is absent from the result;
// the caller pins what it reads.
func ReadArchiveFiles(ctx context.Context, a PinnedArchive, names []string, limit int64) (map[string][]byte, error) {
	if !filepath.IsAbs(a.Path) || a.Size <= 0 || !lowerHex64(a.SHA256) || limit <= 0 {
		return nil, errors.New("enginefiles: the archive pin needs an absolute path, a size and a lower-case SHA-256")
	}
	file, err := openArchive(a.Path)
	if err != nil {
		return nil, fmt.Errorf("enginefiles: opening the archive: %w", err)
	}
	defer file.Close()
	reader, err := verifiedArchive(ctx, file, a, &progress{})
	if err != nil {
		return nil, err
	}
	wanted := make(map[string]bool, len(names))
	for _, n := range names {
		wanted[n] = true
	}
	out := map[string][]byte{}
	read := func(e archiveEntry, src io.Reader) error {
		if !e.regular || e.size > limit {
			return archiveRefusal("entry %q is not a regular file of at most %d bytes", e.name, limit)
		}
		if _, seen := out[e.name]; seen {
			return archiveRefusal("entry %q occurs twice", e.name)
		}
		var buf bytes.Buffer
		n, err := copyBounded(ctx, &buf, io.LimitReader(src, limit+1), &progress{})
		if err != nil {
			return fmt.Errorf("enginefiles: reading %s from the archive: %w", e.name, err)
		}
		if n > limit {
			return archiveRefusal("entry %q is larger than %d bytes", e.name, limit)
		}
		out[e.name] = buf.Bytes()
		return nil
	}
	if reader.tarball {
		err := walkTar(reader.file, reader.size, func(_ int, h *tar.Header, body io.Reader) error {
			if !wanted[h.Name] {
				return nil
			}
			return read(archiveEntry{name: h.Name, regular: h.Typeflag == tar.TypeReg || h.Typeflag == '\x00', size: h.Size}, body)
		})
		return out, err
	}
	for _, e := range reader.entries {
		if !wanted[e.name] {
			continue
		}
		if !e.regular {
			return nil, archiveRefusal("entry %q is not a regular file", e.name)
		}
		src, err := e.zip.Open()
		if err != nil {
			return nil, archiveRefusal("reading %s: %v", e.name, err)
		}
		err = read(e, src)
		//unchecked: a ZIP entry reader's Close reports nothing the bounded read did not
		_ = src.Close()
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}
