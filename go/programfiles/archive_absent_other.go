//go:build !windows

package programfiles

import (
	"context"
	"errors"
)

func absentArchiveSupported() error {
	return errors.New("enginefiles: absent archive commit is unsupported on this platform")
}

type absentArchive struct{}

func beginAbsentArchive(context.Context, string) (*absentArchive, error) {
	return nil, absentArchiveSupported()
}
func (*absentArchive) stage(context.Context) (string, error) { return "", absentArchiveSupported() }
func (*absentArchive) commit(context.Context) (*Hold, error) { return nil, absentArchiveSupported() }
func (*absentArchive) close() error                          { return nil }
