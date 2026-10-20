//go:build !windows && !darwin && !linux

package programfiles

import "errors"

func archiveFreeBytes(string) (uint64, error) { return 0, errors.ErrUnsupported }
