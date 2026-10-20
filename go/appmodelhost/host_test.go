package appmodelhost

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"
)

type output struct {
	bytes.Buffer
	closed bool
}

func (o *output) Close() error { o.closed = true; return nil }
func library(t *testing.T) string {
	t.Helper()
	path := os.Getenv("OA_APPMODEL_TEST_LIBRARY")
	if runtime.GOOS != "windows" || path == "" {
		t.Skip("Windows native companion fixture not supplied")
	}
	return path
}
func TestNativeEmptyHost(t *testing.T) {
	lib := library(t)
	frames := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}
{"jsonrpc":"2.0","id":2,"method":"tools/list"}
{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"foreign.command","arguments":{}}}
{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":999}}
{"jsonrpc":"2.0","id":4,"method":"resources/list"}
`
	for i := 0; i < 8; i++ {
		out := &output{}
		if err := ServeEmpty(context.Background(), lib, "service-fixture", "empty-fixture", "0", io.NopCloser(strings.NewReader(frames)), out); err != nil {
			t.Fatal(err)
		}
		if !out.closed {
			t.Fatal("output not closed")
		}
		rows := bytes.Split(bytes.TrimSpace(out.Bytes()), []byte{'\n'})
		if len(rows) != 4 {
			t.Fatalf("responses %s", out.Bytes())
		}
		var first struct {
			Result struct{ ProtocolVersion string }
		}
		if err := json.Unmarshal(rows[0], &first); err != nil || first.Result.ProtocolVersion != "2025-06-18" {
			t.Fatalf("initialize %s: %v", rows[0], err)
		}
		var list struct {
			Result struct{ Tools []struct{ Name string } }
		}
		if err := json.Unmarshal(rows[1], &list); err != nil || len(list.Result.Tools) != 6 {
			t.Fatalf("native binding tools %s: %v", rows[1], err)
		}
		for _, tool := range list.Result.Tools {
			if !strings.HasPrefix(tool.Name, "app_") {
				t.Fatal("empty host advertised an application command")
			}
		}
		var refusal struct{ Error any }
		if err := json.Unmarshal(rows[2], &refusal); err != nil || refusal.Error == nil {
			t.Fatalf("undeclared command not refused: %s", rows[2])
		}
	}
}
func TestNativeBoundsAndRefusal(t *testing.T) {
	lib := library(t)
	for _, frame := range []string{strings.Repeat("x", FrameLimit+1) + "\n", "{broken\n"} {
		out := &output{}
		err := ServeEmpty(context.Background(), lib, "service-fixture", "bounds", "0", io.NopCloser(strings.NewReader(frame)), out)
		if len(frame) > FrameLimit && err == nil {
			t.Fatal("oversized frame accepted")
		}
		if !out.closed {
			t.Fatal("output retained")
		}
		if len(frame) < FrameLimit && err == nil && !bytes.Contains(out.Bytes(), []byte(`"error"`)) {
			t.Fatal("malformed request not refused")
		}
	}
	if _, err := openNative("relative.dll", "fixture", "fixture", "0"); err == nil {
		t.Fatal("relative library accepted")
	}
}
func TestNativeCancellation(t *testing.T) {
	lib := library(t)
	before := runtime.NumGoroutine()
	for i := 0; i < 8; i++ {
		read, write := io.Pipe()
		out := &output{}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- ServeEmpty(ctx, lib, "service-fixture", "cancel", "0", read, out) }()
		cancel()
		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("cancel: %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("owned read not joined")
		}
		write.Close()
		if !out.closed {
			t.Fatal("output not closed")
		}
	}
	if runtime.NumGoroutine() > before+1 {
		t.Fatal("host goroutine leaked")
	}
}

func TestNativeBlockedOSPipeCancellation(t *testing.T) {
	lib := library(t)
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer write.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- ServeEmpty(ctx, lib, "service-fixture", "pipe", "0", read, &output{}) }()
	// The actual OS read has no bytes or EOF; cancellation owns its close.
	time.Sleep(20 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("blocked OS pipe survived cancellation")
	}
}
