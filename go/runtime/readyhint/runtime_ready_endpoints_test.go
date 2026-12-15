//go:build windows || unix

package readyhint

import (
	"path/filepath"
	"testing"
)

// TestReadyChannelsOfTwoEndpointsStayApart: a publish on one endpoint wakes
// that endpoint's watcher and leaves another endpoint's watcher armed. On
// POSIX the installed forms keep the marker 0.9.0 watches and an isolated
// launchd service gets its own, named here under a fixture runtime root.
func TestReadyChannelsOfTwoEndpointsStayApart(t *testing.T) {
	root := readyRootForTest(t)
	legacy := filepath.Join(root, ".runtime-v1-ready")
	for endpoint, want := range map[string]string{
		filepath.Join(root, "runtime-v1.sock"): legacy,
		installedXPCEndpoint:                   legacy,
	} {
		if got := readyChannelForTest(t, root, endpoint).marker; got != want {
			t.Fatalf("the installed form %q uses %q, want %q", endpoint, got, want)
		}
	}
	isolated := readyChannelForTest(t, root, "xpc:com.openabstractions.isolated.ready-test.runtime-v1").marker
	other := readyChannelForTest(t, root, "xpc:com.openabstractions.isolated.ready-other.runtime-v1").marker
	if isolated == legacy || isolated == other || filepath.Dir(isolated) != root {
		t.Fatalf("isolated markers %q and %q beside the installed %q", isolated, other, legacy)
	}

	a, err := selectedRuntimeReadyChannel(endpointForTest(t, "ready-a"))
	if err != nil {
		t.Fatal(err)
	}
	b, err := selectedRuntimeReadyChannel(endpointForTest(t, "ready-b"))
	if err != nil {
		t.Fatal(err)
	}
	if a.marker == b.marker || a.name != "" && a.name == b.name {
		t.Fatalf("two endpoints share a channel: %+v %+v", a, b)
	}
	wakeA := watchRuntimeReadyForTest(t, a)
	wakeB := watchRuntimeReadyForTest(t, b)
	if err := a.publish(t.Context()); err != nil {
		t.Fatal(err)
	}
	awaitRuntimeReadyForTest(t, wakeA)
	select {
	case <-wakeB:
		t.Fatal("a publish on one endpoint woke another endpoint's watcher")
	default:
	}
}
