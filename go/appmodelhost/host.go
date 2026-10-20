// Package appmodelhost serves an application-local, empty AppModel through the
// shared native ABI2. It supplies transport scheduling only; native C++ owns MCP.
// This minimum binding declares no kinds, commands, callbacks or contexts.
package appmodelhost

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
)

// FrameLimit is the existing application gateway's maximum stdio frame size.
const FrameLimit = 1 << 20

// ServeEmpty takes ownership of both streams until EOF, cancellation or failure.
// Library is an absolute application-local ABI2 library path. No environment,
// runtime, registration or authority is consulted. Windows 64-bit is supported.
func ServeEmpty(ctx context.Context, library, instance, name, version string, input io.ReadCloser, output io.WriteCloser) (err error) {
	if input == nil || output == nil {
		return errors.New("owned host requires both streams")
	}
	var once sync.Once
	closeIO := func() { once.Do(func() { input.Close(); output.Close() }) }
	defer closeIO()
	native, err := openNative(library, instance, name, version)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, native.close()) }()
	done := make(chan struct{})
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		select {
		case <-ctx.Done():
			closeIO()
		case <-done:
		}
	}()
	defer func() { close(done); <-stopped }()
	scanner := bufio.NewScanner(input)
	scanner.Buffer(make([]byte, 4096), FrameLimit+1)
	var ticket uint64
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return err
		}
		frame := scanner.Bytes()
		if len(frame) > FrameLimit {
			return errors.New("owned host frame exceeds limit")
		}
		ticket++
		if err := native.receive(ticket, frame); err != nil {
			return err
		}
		frames, err := native.drain()
		if err != nil {
			return err
		}
		for _, frame := range frames {
			if len(frame) > FrameLimit {
				return errors.New("owned host output exceeds limit")
			}
			wire := append(frame, '\n')
			var written int
			if written, err = output.Write(wire); err == nil && written != len(wire) {
				err = io.ErrShortWrite
			}
			if err != nil {
				return fmt.Errorf("owned host output: %w", err)
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return scanner.Err()
}

type nativeHost interface {
	receive(uint64, []byte) error
	drain() ([][]byte, error)
	close() error
}
