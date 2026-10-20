//go:build !windows && !unix

package readyhint

import (
	"context"
	"errors"
)

var errRuntimeReadyUnsupported = errors.New("bootstrap: no native runtime readiness notification")

func installedRuntimeReadyChannel(string) (runtimeReadyChannel, error) {
	return runtimeReadyChannel{}, errRuntimeReadyUnsupported
}

func (runtimeReadyChannel) publish(context.Context) error { return errRuntimeReadyUnsupported }

func (runtimeReadyChannel) watchPlatform(context.Context, string) (<-chan struct{}, func() error, error) {
	return nil, nil, errRuntimeReadyUnsupported
}
