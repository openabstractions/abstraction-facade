package applications

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"sync"

	identity "github.com/openabstractions/abstraction-identity"
)

// PublisherCache holds each program's verified signer
// (identity.VerifiedPublisher) under its identity.ContentStamp. Refresh
// verifies the file again only when the stamp changed. A file without a
// stamp has no signer in Refresh and Held. Held reads the stamp alone and
// answers no signer for a file whose stamp changed. The zero value is ready.

type PublisherCache struct {
	// Verify reads a program's signer; nil uses identity.VerifiedPublisher.
	Verify func(program string) string

	mu   sync.Mutex
	held map[string]publisherEntry
}

type publisherEntry struct {
	// key is the content stamp, or "sha256:" and the digest of the bytes.
	key       string
	stamped   bool
	publisher string
}

// publisherCacheEntries bounds the programs a cache holds; a full cache
// starts over.
const publisherCacheEntries = 1024

// contentStamp reads a file's content stamp; a variable so a test can stand
// for a volume without one.
var contentStamp = identity.ContentStamp

// contentKey is the key of program's content: its content stamp, or the
// digest of its bytes. ok is false for a file that cannot be read.
func contentKey(program string) (key string, stamped, ok bool) {
	if stamp, ok := contentStamp(program); ok {
		return stamp, true, true
	}
	f, err := os.Open(program)
	if err != nil {
		return "", false, false
	}
	defer f.Close()
	sum := sha256.New()
	if _, err := io.Copy(sum, f); err != nil {
		return "", false, false
	}
	return "sha256:" + hex.EncodeToString(sum.Sum(nil)), false, true
}

// Refresh is program's signer, verified again when the key of the file's
// content differs from the one held. A file that cannot be read has none,
// and so has a file without a content stamp, as Held answers: the signer is
// read by name, so it cannot be tied to the bytes hashed around it.
func (c *PublisherCache) Refresh(program string) string {
	key, stamped, ok := contentKey(program)
	if !ok || !stamped {
		c.forget(program)
		return ""
	}
	c.mu.Lock()
	held, found := c.held[program]
	c.mu.Unlock()
	if found && held.key == key {
		return held.publisher
	}
	verify := c.Verify
	if verify == nil {
		verify = identity.VerifiedPublisher
	}
	publisher := verify(program)
	// A file that changed while it was verified keeps no verdict.
	if after, _, ok := contentKey(program); !ok || after != key {
		c.forget(program)
		return ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.held == nil || len(c.held) >= publisherCacheEntries {
		c.held = map[string]publisherEntry{}
	}
	c.held[program] = publisherEntry{key: key, stamped: stamped, publisher: publisher}
	return publisher
}

// Held is the signer last verified for program while its content stamp is
// unchanged, and the empty string otherwise. It reads the stamp and neither
// verifies nor hashes the file.
func (c *PublisherCache) Held(program string) string {
	c.mu.Lock()
	held := c.held[program]
	c.mu.Unlock()
	if held.publisher == "" || !held.stamped {
		return ""
	}
	if stamp, ok := contentStamp(program); !ok || stamp != held.key {

		return ""
	}
	return held.publisher
}

func (c *PublisherCache) forget(program string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.held, program)
}
