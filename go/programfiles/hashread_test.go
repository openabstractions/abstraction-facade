package programfiles

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"io"
	"testing"
)

func TestHashAheadMatchesAPlainHash(t *testing.T) {
	for _, size := range []int{0, 1, hashPiece - 1, hashPiece, hashPiece + 1, 3*hashPiece + 5} {
		data := make([]byte, size)
		for i := range data {
			data[i] = byte(i*31 + i>>9)
		}
		for _, limit := range []int64{int64(size) + 1, int64(size), int64(size) / 2} {
			h := sha256.New()
			n, err := hashAhead(h, bytes.NewReader(data), limit)
			want := min(int64(size), limit)
			if err != nil || n != want {
				t.Fatalf("size %d limit %d: read %d, %v", size, limit, n, err)
			}
			if got, plain := h.Sum(nil), sha256.Sum256(data[:want]); !bytes.Equal(got, plain[:]) {
				t.Fatalf("size %d limit %d: digest differs", size, limit)
			}
		}
	}
}

type failingReader struct{ left int }

var errDisk = errors.New("disk")

func (r *failingReader) Read(p []byte) (int, error) {
	if r.left == 0 {
		return 0, errDisk
	}
	n := min(len(p), r.left)
	r.left -= n
	return n, nil
}

func TestHashAheadReportsAReadError(t *testing.T) {
	n, err := hashAhead(sha256.New(), &failingReader{left: hashPiece + 10}, 4*hashPiece)
	if !errors.Is(err, errDisk) || n != hashPiece+10 {
		t.Fatalf("read %d, %v", n, err)
	}
	var _ io.Reader = &failingReader{}
}
