//go:build !windows && !unix

package readyhint

import (
	"context"
	"errors"
)

var errRuntimeReadyUnsupported = errors.New("bootstrap: no native runtime readiness notification")

func runtimeReadyChannelOf(string) (runtimeReadyChannel, error) {
	return runtimeReadyChannel{}, errRuntimeReadyUnsupported
}

func (runtimeReadyChannel) publish(context.Context) error { return errRuntimeReadyUnsupported }

func (runtimeReadyChannel) watchPlatform(context.Context, string) (<-chan struct{}, func() error, error) {
	return nil, nil, errRuntimeReadyUnsupported
}

func retireRuntimeReady(context.Context, string) error { return errRuntimeReadyUnsupported }

func removeEndedRuntimeReady(context.Context, []string) (int, error) { return 0, nil }
