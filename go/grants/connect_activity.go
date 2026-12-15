package grants

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"

	rights "github.com/openabstractions/abstraction-rights/go"
	wire "github.com/openabstractions/abstraction-rights/go/abstraction/rights/api"
)

const (
	ConnectActivityEvent     = "application.connect.rules"
	ConnectActivityMoveEvent = "application.connect.rules.moved"
	// ConnectActivityAddEvent carries the keys of rules a Connect deferred
	// until their host was declared, added to its receipt.
	ConnectActivityAddEvent   = "application.connect.rules.added"
	ConnectActivityPieceEvent = "application.connect.rules.keys"
	ConnectActivityDigest     = "undo_digest"
	ConnectActivityOrigin     = "receipt"

	// Keep pieces within one runtime log line after framing. The read bound
	// covers 64 keys with long program paths and exact target documents.
	connectActivityPieceBytes = 2500
	connectActivityMaxPieces  = 256
)

func ConnectActivityPieces(keys []wire.SelectorRuleKey) (string, []map[string]string, error) {
	if len(keys) == 0 || len(keys) > rights.MaxConnectRules {
		return "", nil, errors.New("invalid number of Connect keys")
	}
	words := make([]string, len(keys))
	for i := range keys {
		words[i] = base64.RawStdEncoding.EncodeToString(wire.EncodeSelectorRuleKey(&keys[i]))
	}
	encoded := strings.Join(words, ".")
	sum := sha256.Sum256([]byte(encoded))
	digest := hex.EncodeToString(sum[:])
	total := (len(encoded) + connectActivityPieceBytes - 1) / connectActivityPieceBytes
	if total > connectActivityMaxPieces {
		return "", nil, errors.New("Connect keys exceed the Activity record bound")
	}
	parts := make([]map[string]string, 0, total)
	for i := range total {
		low := i * connectActivityPieceBytes
		high := min(low+connectActivityPieceBytes, len(encoded))
		parts = append(parts, map[string]string{
			ConnectActivityDigest: digest,
			"piece":               encoded[low:high],
			"piece_index":         strconv.Itoa(i),
			"piece_count":         strconv.Itoa(total),
		})
	}
	return digest, parts, nil
}

type connectActivityParts struct {
	parts []string
	bad   bool
}

// ConnectActivityIndex collects pieces only from the installed runtime's log.
// A visible record refers to a whole list by digest. Missing or damaged parts
// cannot supply an incomplete set of keys to an Undo.
type ConnectActivityIndex map[string]connectActivityParts

func (index ConnectActivityIndex) Observe(attrs map[string]string) {
	if attrs["oa_event"] != ConnectActivityPieceEvent {
		return
	}
	digest, encoded := attrs[ConnectActivityDigest], attrs["piece"]
	if len(digest) != sha256.Size*2 {
		return
	}
	at, atErr := strconv.Atoi(attrs["piece_index"])
	count, countErr := strconv.Atoi(attrs["piece_count"])
	parts := index[digest]
	if atErr != nil || countErr != nil || count < 1 || count > connectActivityMaxPieces ||
		at < 0 || at >= count || len(encoded) < 1 || len(encoded) > connectActivityPieceBytes {
		parts.bad = true
		index[digest] = parts
		return
	}
	if parts.parts == nil {
		parts.parts = make([]string, count)
	}
	if len(parts.parts) != count || parts.parts[at] != "" && parts.parts[at] != encoded {
		parts.bad = true
	} else {
		parts.parts[at] = encoded
	}
	index[digest] = parts
}

func (index ConnectActivityIndex) Keys(digest, origin string) ([]wire.SelectorRuleKey, bool) {
	parts, ok := index[digest]
	if !ok || parts.bad || origin == "" || len(parts.parts) == 0 {
		return nil, false
	}
	for _, part := range parts.parts {
		if part == "" {
			return nil, false
		}
	}
	encoded := strings.Join(parts.parts, "")
	sum := sha256.Sum256([]byte(encoded))
	if hex.EncodeToString(sum[:]) != digest {
		return nil, false
	}
	words := strings.SplitN(encoded, ".", rights.MaxConnectRules+1)
	if len(words) > rights.MaxConnectRules {
		return nil, false
	}
	keys := make([]wire.SelectorRuleKey, 0, len(words))
	for _, word := range words {
		data, err := base64.RawStdEncoding.DecodeString(word)
		if err != nil {
			return nil, false
		}
		key, err := wire.DecodeSelectorRuleKey(data)
		if err != nil || key.Origin != origin {
			return nil, false
		}
		keys = append(keys, *key)
	}
	return keys, true
}
