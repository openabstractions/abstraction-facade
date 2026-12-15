package readyhint

import (
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"strings"
)

// installedXPCEndpoint is the installed runtime's launchd service.
const installedXPCEndpoint = "xpc:com.openabstractions.runtime-v1"

// runtimeReadyChannelIn names the POSIX marker of endpoint, with root the
// account's runtime root.
func runtimeReadyChannelIn(root, endpoint string) runtimeReadyChannel {
	dir := filepath.Dir(endpoint)
	if strings.HasPrefix(endpoint, "xpc:") {
		// Launchd's Mach service has no filesystem socket. Use the same
		// account-owned control directory for its readiness marker.
		dir = root
	}
	if endpoint == installedXPCEndpoint || endpoint == filepath.Join(root, "runtime-v1.sock") {
		return runtimeReadyChannel{marker: filepath.Join(dir, ".runtime-v1-ready")}
	}
	key := sha256.Sum256([]byte(endpoint))
	return runtimeReadyChannel{marker: filepath.Join(dir, fmt.Sprintf(".ready-%x", key[:16]))}
}
