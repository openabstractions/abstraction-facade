//go:build windows || unix

package readyhint

import (
	"path/filepath"
	"testing"
)

func testRuntimeReadyChannel(t *testing.T) runtimeReadyChannel {
	t.Helper()
	name, err := nextReadyGeneration()
	if err != nil {
		t.Fatal(err)
	}
	return runtimeReadyChannel{name: name, marker: filepath.Join(t.TempDir(), "runtime-ready")}
}

func watchRuntimeReadyForTest(t *testing.T, c runtimeReadyChannel) <-chan struct{} {
	t.Helper()
	wake, closeWatch, err := c.watch(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := closeWatch(); err != nil {
			t.Error(err)
		}
	})
	return wake
}

func awaitRuntimeReadyForTest(t *testing.T, wake <-chan struct{}) {
	t.Helper()
	select {
	case _, ok := <-wake:
		if !ok {
			t.Fatal("runtime ready notification ended before publication")
		}
	case <-t.Context().Done():
		t.Fatal(t.Context().Err())
	}
}

func TestRuntimeReadyPublicationWakesEveryParkedWatcher(t *testing.T) {
	c := testRuntimeReadyChannel(t)
	first := watchRuntimeReadyForTest(t, c)
	second := watchRuntimeReadyForTest(t, c)
	if err := c.publish(t.Context()); err != nil {
		t.Fatal(err)
	}
	awaitRuntimeReadyForTest(t, first)
	awaitRuntimeReadyForTest(t, second)

	next := watchRuntimeReadyForTest(t, c)
	select {
	case <-next:
		t.Fatal("the prior generation woke a newly parked watcher")
	default:
	}
	if err := c.publish(t.Context()); err != nil {
		t.Fatal(err)
	}
	awaitRuntimeReadyForTest(t, next)
}
