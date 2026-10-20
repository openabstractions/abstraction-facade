package applications

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"io"
	"strconv"
	"time"
)

// NewRequestKey creates a fresh Applications@3 Call, Activate or Announce key.
// Retain the key when retrying the same request; a new operation needs a new key.
func NewRequestKey() (string, error) { return newRequestKey(time.Now(), rand.Reader) }

func newRequestKey(now time.Time, entropy io.Reader) (string, error) {
	issued := now.UnixMilli()
	if issued <= 0 {
		return "", errors.New("applications: positive request time required")
	}
	var nonce [24]byte
	if _, err := io.ReadFull(entropy, nonce[:]); err != nil {
		return "", err
	}
	return "a3." + strconv.FormatInt(issued, 10) + "." + base64.RawURLEncoding.EncodeToString(nonce[:]), nil
}
