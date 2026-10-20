package applications

import (
	"bytes"
	"errors"
	"io"
	"testing"
	"time"
)

func TestNewRequestKey(t *testing.T) {
	key, err := newRequestKey(time.UnixMilli(123), bytes.NewReader(make([]byte, 24)))
	if err != nil || key != "a3.123.AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA" {
		t.Fatalf("key=%q error=%v", key, err)
	}
	a, err := NewRequestKey()
	if err != nil {
		t.Fatal(err)
	}
	b, err := NewRequestKey()
	if err != nil || a == b {
		t.Fatalf("fresh keys: %q %q %v", a, b, err)
	}
}

func TestNewRequestKeyRefusesUnavailableInputs(t *testing.T) {
	for _, now := range []time.Time{time.UnixMilli(0), time.UnixMilli(-1)} {
		if key, err := newRequestKey(now, bytes.NewReader(make([]byte, 24))); err == nil || key != "" {
			t.Fatal("invalid clock accepted")
		}
	}
	if key, err := newRequestKey(time.Now(), bytes.NewReader(make([]byte, 23))); !errors.Is(err, io.ErrUnexpectedEOF) || key != "" {
		t.Fatal("short entropy accepted")
	}
}
