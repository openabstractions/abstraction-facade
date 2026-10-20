package programfiles

import (
	"hash"
	"io"
)

// Reading ahead of the hash: one goroutine reads hashPieces pieces of
// hashPiece bytes while the caller hashes the previous ones. A model file's
// first proof reads every byte; 32 KiB reads in turn with SHA-256 hashed a
// 22.85 GB GGUF at 0.52 GB/s on the owner's Strix Halo, and reading ahead
// in 8 MiB pieces lets the hash run at its own rate.
const (
	hashPiece  = 8 << 20
	hashPieces = 3
)

// hashAhead writes r's bytes to h, at most limit of them, and returns how
// many it read. It reads ahead of the hash on its own goroutine.
func hashAhead(h hash.Hash, r io.Reader, limit int64) (int64, error) {
	type piece struct {
		buf []byte
		err error
	}
	size, count := int64(hashPiece), hashPieces
	if limit <= size {
		// A small file is one piece.
		size, count = max(limit, 1), 1
	}
	full := make(chan piece, count)
	free := make(chan []byte, count)
	for i := 0; i < count; i++ {
		free <- make([]byte, size)
	}
	done := make(chan struct{})
	defer close(done)
	go func() {
		defer close(full)
		left := limit
		for left > 0 {
			var buf []byte
			select {
			case buf = <-free:
			case <-done:
				return
			}
			if int64(len(buf)) > left {
				buf = buf[:left]
			}
			n, err := io.ReadFull(r, buf)
			left -= int64(n)
			if err == io.ErrUnexpectedEOF {
				err = io.EOF
			}
			select {
			case full <- piece{buf: buf[:n], err: err}:
			case <-done:
				return
			}
			if err != nil {
				return
			}
		}
	}()
	var total int64
	for p := range full {
		if len(p.buf) > 0 {
			//unchecked: hash.Hash.Write never returns an error
			h.Write(p.buf)
			total += int64(len(p.buf))
		}
		if p.err == io.EOF {
			return total, nil
		}
		if p.err != nil {
			return total, p.err
		}
		free <- p.buf[:cap(p.buf)]
	}
	return total, nil
}
