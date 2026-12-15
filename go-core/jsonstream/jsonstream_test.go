package jsonstream

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"
	"testing/iotest"
)

// textSink keeps a streamed string and gives it back as its replacement.
type textSink struct{ b bytes.Buffer }

func (s *textSink) Write(p []byte) (int, error) { return s.b.Write(p) }
func (s *textSink) Close() (string, error)      { return s.b.String(), nil }

// allStrings streams every string; largeStrings streams one past the limit.
type allStrings struct{}

func (allStrings) Stream([]Step) (Sink, error) { return &textSink{}, nil }
func (allStrings) Large([]Step) (Sink, error)  { return nil, nil }

type largeStrings struct{}

func (largeStrings) Stream([]Step) (Sink, error) { return nil, nil }
func (largeStrings) Large([]Step) (Sink, error)  { return &textSink{}, nil }

// decoded is what encoding/json's Decoder reads as the first value of data.
func decoded(data []byte) (any, error) {
	var v any
	err := json.NewDecoder(bytes.NewReader(data)).Decode(&v)
	return v, err
}

// copied is the first value as Copy writes it, decoded by encoding/json.
func copied(data []byte, limit int, s Strings, src func(io.Reader) io.Reader) (any, error) {
	var dst bytes.Buffer
	if err := New(src(bytes.NewReader(data))).Copy(&dst, limit, s); err != nil {
		return nil, err
	}
	var v any
	if err := json.Unmarshal(dst.Bytes(), &v); err != nil {
		return nil, err
	}
	return v, nil
}

func same(t *testing.T, data []byte) {
	t.Helper()
	want, wantErr := decoded(data)
	readers := map[string]func(io.Reader) io.Reader{"whole": func(r io.Reader) io.Reader { return r }, "one byte": iotest.OneByteReader}
	for name, src := range readers {
		for _, s := range []struct {
			name    string
			limit   int
			strings Strings
		}{{"raw", 0, nil}, {"streamed", 0, allStrings{}}, {"large", 8, largeStrings{}}} {
			got, err := copied(data, s.limit, s.strings, src)
			if s.limit > 0 && err == ErrTooLarge {
				continue
			}
			if (err == nil) != (wantErr == nil) {
				t.Fatalf("%s %s %q: jsonstream %v, encoding/json %v", name, s.name, data, err, wantErr)
			}
			if err == nil && !reflect.DeepEqual(got, want) {
				t.Fatalf("%s %s %q: jsonstream %#v, encoding/json %#v", name, s.name, data, got, want)
			}
		}
		skipErr := New(src(bytes.NewReader(data))).Skip()
		if (skipErr == nil) != (wantErr == nil) {
			t.Fatalf("%s skip %q: jsonstream %v, encoding/json %v", name, data, skipErr, wantErr)
		}
	}
}

var seeds = []string{
	`{}`, `[]`, `""`, `0`, `-0.5e+10`, `true`, `null`, `{"a":[1,2,{"b":"c"}]}`,
	`"\u00e9\ud83d\ude00\ud800x\udc00\\\"\/\b\f\n\r\t"`, "\"\xff\xfe valid \xe2\x82\"", `{"a" 1}`, `{"a":1,}`,
	`[1 2]`, `01`, `1.`, `-`, `"\x"`, `"\u12"`, "\"a\nb\"", "\xef\xbb\xbf{}", `{} trailing`, `{"a":1}{"b":2}`,
	`{"messages":[1],"messages":[2]}`, `tru`, `nul`, `[`, `{"a":"` + strings.Repeat("x", 100) + `"}`,
	strings.Repeat("[", 10001) + strings.Repeat("]", 10001), strings.Repeat("[", 100) + strings.Repeat("]", 100),
	`{"k\u0000ey":"v"}`, `"` + strings.Repeat(`\\`, 33) + `"`,
}

func TestCopyReadsAsEncodingJSON(t *testing.T) {
	for _, s := range seeds {
		same(t, []byte(s))
	}
}

func FuzzCopyReadsAsEncodingJSON(f *testing.F) {
	for _, s := range seeds {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) { same(t, data) })
}

// TestSyntaxErrorsReadAsEncodingJSON words common faults as encoding/json
// words them.
func TestSyntaxErrorsReadAsEncodingJSON(t *testing.T) {
	for _, s := range []string{`x`, `{"a" 1}`, `{"a":1,}`, `[1 2]`, `{1:2}`, "\xef\xbb\xbf{}", `{"a":tru}`, `"\x"`, "\"a\nb\"", `{"a":01}`, `[`, `{"a":`, strings.Repeat(`[{"a":`, 5001)} {
		_, want := decoded([]byte(s))
		err := New(strings.NewReader(s)).Skip()
		if want == nil || err == nil || err.Error() != want.Error() {
			t.Errorf("%q: jsonstream %v, encoding/json %v", s, err, want)
		}
	}
}

// TestStreamedStringHoldsOneStep streams a 20 MiB string through a sink
// while the reader's buffer stays at one read step.
func TestStreamedStringHoldsOneStep(t *testing.T) {
	text := strings.Repeat("é", 10<<20)
	d := New(strings.NewReader(`{"s":"` + text + `"}`))
	var sink textSink
	err := d.Object(func(key string) error { return d.StreamString(&sink) })
	if err != nil || sink.b.String() != text {
		t.Fatalf("streamed %d bytes, %v", sink.b.Len(), err)
	}
	if cap(d.buf) > 2*step {
		t.Fatalf("the reader grew to %d bytes", cap(d.buf))
	}
}

// endless is prefix and then fill, up to endlessBytes, which a reader that
// keeps its bound never reaches; read counts what it gave.
type endless struct {
	prefix []byte
	fill   byte
	read   int
}

// endlessBytes is where an endless source stops, so a reader past its
// bound fails its test with the heap a few hundred MiB high.
const endlessBytes = 256 << 20

func (e *endless) Read(p []byte) (int, error) {
	if e.read >= endlessBytes {
		return 0, io.EOF
	}
	n := copy(p, e.prefix)
	e.prefix = e.prefix[n:]
	for i := n; i < len(p); i++ {
		p[i] = e.fill
	}
	e.read += len(p)
	return len(p), nil
}

// A key or a number without end ends at MaxToken, read within a few steps
// past it.
func TestTokensEndAtMaxToken(t *testing.T) {
	const max = 1 << 20
	for name, src := range map[string]*endless{
		"key":           {prefix: []byte(`{"`), fill: 'k'},
		"number":        {prefix: []byte(`[1`), fill: '7'},
		"skipped key":   {prefix: []byte(`[{"a":[{"`), fill: 'k'},
		"exponent":      {prefix: []byte(`{"a":1e`), fill: '9'},
		"message field": {prefix: []byte(`{"messages":[{"role":"user","`), fill: 'r'},
	} {
		d := New(src)
		d.MaxToken = max
		var err error
		if name == "skipped key" {
			err = d.Skip()
		} else {
			var dst bytes.Buffer
			err = d.Copy(&dst, 0, nil)
		}
		if !errors.Is(err, ErrTooLarge) {
			t.Errorf("%s: %v", name, err)
		}
		if src.read > max+4*step {
			t.Errorf("%s: read %d bytes for a token bound of %d", name, src.read, max)
		}
	}
}

// A value past the copy's limit is told once, kept no further and read to
// its end; the reader then stands after it.
func TestAValuePastItsLimitIsReadAndDropped(t *testing.T) {
	const limit = 64 << 10
	var numbers strings.Builder
	numbers.WriteString(`[{"a":[`)
	for i := range 200000 {
		if i > 0 {
			numbers.WriteByte(',')
		}
		numbers.WriteString("123456")
	}
	numbers.WriteString(`],"b":"` + strings.Repeat("s", 3*limit) + `"},"after"]`)
	for _, src := range []func(io.Reader) io.Reader{func(r io.Reader) io.Reader { return r }, iotest.OneByteReader} {
		d := New(src(strings.NewReader(numbers.String())))
		overs, peak := 0, 0
		var after string
		err := d.Array(func(i int) error {
			if i == 1 {
				var err error
				after, err = d.String()
				return err
			}
			var dst bytes.Buffer
			err := d.CopyValue(&dst, Copying{Limit: limit, Over: func() { overs++ }, Count: func(n int) error { peak = max(peak, n); return nil }})
			if !errors.Is(err, ErrTooLarge) {
				t.Errorf("a copy past its limit: %v", err)
			}
			return nil
		})
		if err != nil || after != "after" || overs != 1 || peak > limit+step+16 {
			t.Fatalf("err %v, after %q, told %d times, kept up to %d bytes", err, after, overs, peak)
		}
	}
}

// Count's error ends a copy at once.
func TestCountEndsACopy(t *testing.T) {
	src := &endless{prefix: []byte(`[`), fill: ' '}
	src.prefix = append(src.prefix, bytes.Repeat([]byte(`1,`), 1<<20)...)
	stop := errors.New("no room")
	var dst bytes.Buffer
	err := New(src).CopyValue(&dst, Copying{Count: func(n int) error {
		if n > 1<<20 {
			return stop
		}
		return nil
	}})
	if !errors.Is(err, stop) || dst.Len() > 1<<20+16 {
		t.Fatalf("err %v with %d bytes kept", err, dst.Len())
	}
}

// A Reader with StrictStrings refuses a string encoding/json would decode
// with U+FFFD, whether it is read whole, copied inline, copied into a sink
// past the limit or streamed from its first byte, one byte at a time too.
// The same strings without the flag still read as encoding/json reads them,
// and a surrogate pair split across reads decodes whole.
func TestStrictStringsRefuseWhatWouldBeReplaced(t *testing.T) {
	long := strings.Repeat("x", 100)
	bad := map[string]string{
		"lone high":         `"a\ud800b"`,
		"lone low":          `"a\udc00b"`,
		"high at end":       `"a\ud83d"`,
		"high then other":   `"\ud83d\u0041"`,
		"invalid utf-8":     "\"a\xffb\"",
		"cut utf-8":         "\"a\xe2\x82\"",
		"encoded surrogate": "\"\xed\xa0\x80\"",
		"control":           "\"a\x01b\"",
	}
	good := []string{`"\ud83d\ude00 \u00e9 \u2028"`, "\"\xf0\x9f\x98\x80\"", `"\uFFFD"`, "\"\xef\xbf\xbd\""}
	ways := map[string]func(d *Reader) error{
		"String": func(d *Reader) error { _, err := d.String(); return err },
		"Copy":   func(d *Reader) error { var b bytes.Buffer; return d.Copy(&b, 0, nil) },
		"Large": func(d *Reader) error {
			// The sink's replacement is the whole text: past the limit
			// again, which is no refusal of the string.
			var b bytes.Buffer
			if err := d.Copy(&b, 8, largeStrings{}); !errors.Is(err, ErrTooLarge) {
				return err
			}
			return nil
		},
		"Stream": func(d *Reader) error { var b bytes.Buffer; return d.Copy(&b, 0, allStrings{}) },
		"Key": func(d *Reader) error {
			return d.Object(func(string) error { return d.Skip() })
		},
	}
	for name, way := range ways {
		for what, s := range bad {
			text := s
			if name == "Large" {
				text = `"` + long + s[1:]
			}
			if name == "Key" {
				text = "{" + text + ":1}"
			}
			for _, one := range []bool{false, true} {
				var src io.Reader = strings.NewReader(text)
				if one {
					src = iotest.OneByteReader(src)
				}
				d := New(src)
				d.StrictStrings = true
				var bs *BadString
				if err := way(d); !errors.As(err, &bs) {
					t.Errorf("%s of %s (one byte %v): %v", name, what, one, err)
				}
				if what == "control" || name == "Key" {
					continue
				}
				// Without the flag the string reads, as encoding/json reads it.
				if err := way(New(strings.NewReader(text))); err != nil {
					t.Errorf("%s of %s without StrictStrings: %v", name, what, err)
				}
			}
		}
		for _, s := range good {
			text := s
			if name == "Key" {
				text = "{" + text + ":1}"
			}
			d := New(iotest.OneByteReader(strings.NewReader(text)))
			d.StrictStrings = true
			if err := way(d); err != nil {
				t.Errorf("%s of %s: %v", name, s, err)
			}
		}
	}
	d := New(iotest.OneByteReader(strings.NewReader(`"\ud83d\ude00"`)))
	d.StrictStrings = true
	if got, err := d.String(); err != nil || got != "\U0001F600" {
		t.Fatalf("a pair read one byte at a time: %q %v", got, err)
	}
}
