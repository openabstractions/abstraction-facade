// Package jsonstream reads one JSON value as its bytes arrive. A caller walks
// objects and arrays, copies a value's raw bytes into a buffer, or streams a
// string's decoded text into a writer. It accepts and refuses the same text
// as encoding/json, and a string it decodes reads as encoding/json decodes
// it: invalid UTF-8 and lone surrogates become U+FFFD. A Reader with
// StrictStrings refuses such a string instead, as the generated decoders do.
package jsonstream

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strconv"
	"unicode/utf16"
	"unicode/utf8"
)

// maxDepth is the deepest nesting read, as encoding/json allows.
const maxDepth = 10000

// step is the bytes read from the source at once.
const step = 64 << 10

// ErrTooLarge is a copied value past the limit its caller gave, or a key or
// number past the reader's MaxToken.
var ErrTooLarge = errors.New("jsonstream: value larger than its limit")

// SyntaxError is text that is not JSON, worded as encoding/json words it.
type SyntaxError struct {
	msg    string
	Offset int64
}

func (e *SyntaxError) Error() string { return e.msg }

// BadString is a string a Reader with StrictStrings refuses: it holds
// invalid UTF-8, a lone surrogate, a control character or an escape that is
// none, as the generated decoders' bad_string. Offset is about where.
type BadString struct{ Offset int64 }

func (e *BadString) Error() string {
	return fmt.Sprintf("jsonstream: a string holds invalid UTF-8, a lone surrogate or a bad escape (near byte %d)", e.Offset)
}

// Reader reads JSON from src as it arrives.
type Reader struct {
	// MaxToken bounds an object key's decoded bytes and a number's digits;
	// past it a read ends with ErrTooLarge. Zero bounds neither.
	MaxToken int
	// StrictStrings refuses a string, key or value, that encoding/json
	// would decode with U+FFFD or refuse inside it: the read ends with
	// *BadString. A string copied whole is checked as it is decoded.
	StrictStrings bool

	src   io.Reader
	buf   []byte
	pos   int
	off   int64 // source offset of buf[0]
	err   error // the source's error once buf is drained
	depth int
	path  []Step
	begun bool
}

// Step is one level of a value's place: an object key or an array index.
type Step struct {
	Key   string
	Index int
	InKey bool
}

// New reads JSON from src.
func New(src io.Reader) *Reader {
	return &Reader{src: src, buf: make([]byte, 0, step)}
}

// Offset is the number of bytes read past.
func (d *Reader) Offset() int64 { return d.off + int64(d.pos) }

// Path is the place of the value being read, valid until the next call.
func (d *Reader) Path() []Step { return d.path }

// fill reads more of the source; it reports false at the source's end.
func (d *Reader) fill() bool {
	if d.err != nil {
		return false
	}
	if d.pos > 0 {
		d.off += int64(d.pos)
		n := copy(d.buf, d.buf[d.pos:])
		d.buf = d.buf[:n]
		d.pos = 0
	}
	if cap(d.buf)-len(d.buf) < step/2 {
		grown := make([]byte, len(d.buf), 2*cap(d.buf))
		copy(grown, d.buf)
		d.buf = grown
	}
	for {
		n, err := d.src.Read(d.buf[len(d.buf):cap(d.buf)])
		d.buf = d.buf[:len(d.buf)+n]
		if err != nil {
			d.err = err
			return n > 0
		}
		if n > 0 {
			return true
		}
	}
}

// sourceErr is the error a read ended with: the source's own, io.EOF before
// any value began, and io.ErrUnexpectedEOF inside one, as encoding/json's
// Decoder answers.
func (d *Reader) sourceErr() error {
	if d.err != nil && d.err != io.EOF {
		return d.err
	}
	if !d.begun {
		return io.EOF
	}
	return io.ErrUnexpectedEOF
}

// peek is the next byte, filling as needed.
func (d *Reader) peek() (byte, error) {
	for d.pos >= len(d.buf) {
		if !d.fill() {
			return 0, d.sourceErr()
		}
	}
	return d.buf[d.pos], nil
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\r' || c == '\n' }

// next is the next byte after white space.
func (d *Reader) next() (byte, error) {
	for {
		c, err := d.peek()
		if err != nil {
			return 0, err
		}
		if !isSpace(c) {
			d.begun = true
			return c, nil
		}
		d.pos++
	}
}

func quoteChar(c byte) string {
	if c == '\'' {
		return `'\''`
	}
	if c == '"' {
		return `'"'`
	}
	s := strconv.Quote(string(rune(c)))
	return "'" + s[1:len(s)-1] + "'"
}

func (d *Reader) bad(c byte, context string) error {
	return &SyntaxError{"invalid character " + quoteChar(c) + " " + context, d.Offset() + 1}
}

func (d *Reader) push(s Step) error {
	d.depth++
	if d.depth > maxDepth {
		c := byte('[')
		if s.InKey {
			c = '{'
		}
		return &SyntaxError{"invalid character " + quoteChar(c) + " exceeded max depth", d.Offset()}
	}
	d.path = append(d.path, s)
	return nil
}

func (d *Reader) pop() {
	d.depth--
	d.path = d.path[:len(d.path)-1]
}

// Kind is the next value's first byte: '{', '[', '"', 't', 'f', 'n' or a
// number's first byte. It reads past white space only.
func (d *Reader) Kind() (byte, error) {
	c, err := d.next()
	if err != nil {
		return 0, err
	}
	switch {
	case c == '{' || c == '[' || c == '"' || c == 't' || c == 'f' || c == 'n' || c == '-' || (c >= '0' && c <= '9'):
		return c, nil
	}
	return 0, d.bad(c, "looking for beginning of value")
}

// Object reads an object, calling each with each key while the reader stands
// at its value; each must read the value.
func (d *Reader) Object(each func(key string) error) error {
	c, err := d.next()
	if err != nil {
		return err
	}
	if c != '{' {
		return d.bad(c, "looking for beginning of value")
	}
	d.pos++
	if err := d.push(Step{InKey: true}); err != nil {
		return err
	}
	defer d.pop()
	first := true
	for {
		c, err := d.next()
		if err != nil {
			return err
		}
		if first && c == '}' {
			d.pos++
			return nil
		}
		if c != '"' {
			return d.bad(c, "looking for beginning of object key string")
		}
		var key bytes.Buffer
		if err := d.decodeString(nil, tokenBuffer{&key, d.MaxToken}); err != nil {
			return err
		}
		c, err = d.next()
		if err != nil {
			return err
		}
		if c != ':' {
			return d.bad(c, "after object key")
		}
		d.pos++
		d.path[len(d.path)-1] = Step{Key: key.String(), InKey: true}
		if err := each(key.String()); err != nil {
			return err
		}
		c, err = d.next()
		if err != nil {
			return err
		}
		switch c {
		case ',':
			d.pos++
			first = false
		case '}':
			d.pos++
			return nil
		default:
			return d.bad(c, "after object key:value pair")
		}
	}
}

// Array reads an array, calling each with each element's index while the
// reader stands at it; each must read the element.
func (d *Reader) Array(each func(i int) error) error {
	c, err := d.next()
	if err != nil {
		return err
	}
	if c != '[' {
		return d.bad(c, "looking for beginning of value")
	}
	d.pos++
	if err := d.push(Step{}); err != nil {
		return err
	}
	defer d.pop()
	c, err = d.next()
	if err != nil {
		return err
	}
	if c == ']' {
		d.pos++
		return nil
	}
	for i := 0; ; i++ {
		d.path[len(d.path)-1] = Step{Index: i}
		if err := each(i); err != nil {
			return err
		}
		c, err := d.next()
		if err != nil {
			return err
		}
		switch c {
		case ',':
			d.pos++
		case ']':
			d.pos++
			return nil
		default:
			return d.bad(c, "after array element")
		}
	}
}

// tokenBuffer keeps a key's decoded bytes up to max.
type tokenBuffer struct {
	b   *bytes.Buffer
	max int
}

func (t tokenBuffer) Write(p []byte) (int, error) {
	if t.max > 0 && t.b.Len()+len(p) > t.max {
		return 0, ErrTooLarge
	}
	return t.b.Write(p)
}

// Sink takes a string's decoded text as it is read. Close ends it and gives
// the string Copy writes in its place.
type Sink interface {
	io.Writer
	Close() (replacement string, err error)
}

// Strings decides where a copied value's strings go. Stream may answer a
// sink for the string at path from its first byte; Large answers one for a
// string that would take the copy past its limit. Either may answer nil,
// which keeps the string in the copy.
type Strings interface {
	Stream(path []Step) (Sink, error)
	Large(path []Step) (Sink, error)
}

// Copying is how Copy keeps a value.
type Copying struct {
	// Limit bounds the bytes kept, zero none. A value past it is read to
	// its end and dropped, and Copy returns ErrTooLarge.
	Limit int
	// Slack lets the bytes kept pass Limit by up to Slack outside a string
	// Strings.Large takes, so that a long string that begins just past
	// Limit, after a key or a short value, still goes to its sink.
	Slack int
	// Strings decides where the value's strings go; nil keeps them.
	Strings Strings
	// Count sees the kept size after each element and each step of a
	// string. ErrTooLarge from it drops the rest of the value as Limit
	// does; another error ends the copy at once.
	Count func(size int) error
	// Over runs once, when the value passes Limit, before the rest of it is
	// read.
	Over func()
}

// Copy reads one value and appends its bytes, as they arrive, to dst, up to
// limit bytes (0 for none). Strings goes through strings; a string streamed
// into a sink is replaced in dst by the sink's replacement. A value past
// limit is read to its end and Copy returns ErrTooLarge.
func (d *Reader) Copy(dst *bytes.Buffer, limit int, strings Strings) error {
	return d.CopyValue(dst, Copying{Limit: limit, Strings: strings})
}

// CopyValue reads one value into dst as o says.
func (d *Reader) CopyValue(dst *bytes.Buffer, o Copying) error {
	c := copier{d: d, dst: dst, o: o}
	if err := c.value(); err != nil {
		return err
	}
	if c.over {
		return ErrTooLarge
	}
	return nil
}

// copier is one Copy. Past its limit it keeps nothing more and reads on.
type copier struct {
	d    *Reader
	dst  *bytes.Buffer
	o    Copying
	over bool
}

// check counts what was kept and notes a copy past its limit.
func (c *copier) check() error {
	if c.over {
		return nil
	}
	over := c.o.Limit > 0 && c.dst.Len() > c.o.Limit+c.o.Slack
	if c.o.Count != nil && !over {
		if err := c.o.Count(c.dst.Len()); errors.Is(err, ErrTooLarge) {
			over = true
		} else if err != nil {
			return err
		}
	}
	if over {
		c.over = true
		if c.o.Over != nil {
			c.o.Over()
		}
	}
	return nil
}

func (c *copier) value() error {
	if c.over {
		return c.d.Skip()
	}
	d, dst := c.d, c.dst
	kind, err := d.Kind()
	if err != nil {
		return err
	}
	switch kind {
	case '{':
		dst.WriteByte('{')
		n := 0
		err := d.Object(func(key string) error {
			if !c.over {
				if n > 0 {
					dst.WriteByte(',')
				}
				n++
				appendQuoted(dst, key)
				dst.WriteByte(':')
				if err := c.check(); err != nil {
					return err
				}
			}
			if err := c.value(); err != nil {
				return err
			}
			return c.check()
		})
		if err != nil {
			return err
		}
		dst.WriteByte('}')
	case '[':
		dst.WriteByte('[')
		err := d.Array(func(i int) error {
			if i > 0 && !c.over {
				dst.WriteByte(',')
			}
			if err := c.value(); err != nil {
				return err
			}
			return c.check()
		})
		if err != nil {
			return err
		}
		dst.WriteByte(']')
	case '"':
		if err := c.copyString(); err != nil {
			return err
		}
	default:
		if err := d.literal(dst); err != nil {
			return err
		}
	}
	return c.check()
}

// Skip reads one value and keeps nothing of it.
func (d *Reader) Skip() error {
	c, err := d.Kind()
	if err != nil {
		return err
	}
	switch c {
	case '{':
		return d.Object(func(string) error { return d.Skip() })
	case '[':
		return d.Array(func(int) error { return d.Skip() })
	case '"':
		return d.decodeString(nil, nil)
	}
	return d.literal(nil)
}

// String reads one string value whole, as encoding/json decodes it.
func (d *Reader) String() (string, error) {
	c, err := d.next()
	if err != nil {
		return "", err
	}
	if c != '"' {
		return "", errNotString
	}
	var b bytes.Buffer
	err = d.decodeString(&b, nil)
	return b.String(), err
}

var errNotString = errors.New("jsonstream: not a string")

// StreamString reads one string value into sink as it is decoded.
func (d *Reader) StreamString(sink io.Writer) error {
	c, err := d.next()
	if err != nil {
		return err
	}
	if c != '"' {
		return errNotString
	}
	return d.decodeString(nil, sink)
}

// copyString copies one string. Its raw bytes go to dst as they are, so a
// later decoder reads them as it would have; one a sink takes goes as the
// sink's replacement.
func (c *copier) copyString() error {
	d, dst, limit, strings := c.d, c.dst, c.o.Limit, c.o.Strings
	if strings != nil {
		sink, err := strings.Stream(d.path)
		if err != nil {
			return err
		}
		if sink != nil {
			return d.toSink(dst, sink)
		}
	}
	start := dst.Len()
	d.pos++ // the opening quote
	dst.WriteByte('"')
	esc := false
	// asked is set once Large declined this string, which is then kept
	// within the slack.
	asked := false
	for {
		if d.pos >= len(d.buf) && !d.fill() {
			return d.sourceErr()
		}
		chunk := d.buf[d.pos:]
		i := 0
	scan:
		for ; i < len(chunk); i++ {
			ch := chunk[i]
			switch {
			case ch < 0x20 && d.StrictStrings:
				return &BadString{d.Offset() + int64(i)}
			case ch < 0x20:
				return &SyntaxError{"invalid character " + quoteChar(ch) + " in string literal", d.Offset() + int64(i) + 1}
			case esc:
				esc = false
			case ch == '\\':
				esc = true
			case ch == '"':
				break scan
			}
		}
		if i < len(chunk) {
			dst.Write(chunk[:i])
			dst.WriteByte('"')
			d.pos += i + 1
			raw := dst.Bytes()[start+1 : dst.Len()-1]
			if d.StrictStrings {
				return d.strictCheck(raw)
			}
			return validEscapes(raw, d.Offset())
		}
		dst.Write(chunk)
		d.pos += len(chunk)
		if limit <= 0 || dst.Len() <= limit || asked && dst.Len() <= limit+c.o.Slack {
			if err := c.check(); err != nil {
				return err
			}
			continue
		}
		var sink Sink
		if strings != nil && !asked {
			var err error
			if sink, err = strings.Large(d.path); err != nil {
				return err
			}
		}
		if sink == nil && dst.Len() <= limit+c.o.Slack {
			asked = true
			if err := c.check(); err != nil {
				return err
			}
			continue
		}
		if sink == nil {
			// The copy is past its limit: the rest of the string is
			// read and dropped.
			if err := c.check(); err != nil {
				return err
			}
			u := d.unquoter(io.Discard)
			for _, ch := range dst.Bytes()[start+1:] {
				if err := u.byte(ch, d.Offset()); err != nil {
					return err
				}
			}
			dst.Truncate(start)
			dst.WriteString(`""`)
			return d.unquoteRest(&u)
		}
		// What was copied so far is decoded into the sink, and the rest
		// streams after it.
		raw := append([]byte(nil), dst.Bytes()[start+1:]...)
		dst.Truncate(start)
		u := d.unquoter(sink)
		for _, ch := range raw {
			if err := u.byte(ch, d.Offset()); err != nil {
				return err
			}
		}
		return d.finishSink(dst, sink, &u)
	}
}

// unquoter is a decoder of one string to to, strict when the reader is.
func (d *Reader) unquoter(to io.Writer) unquoter {
	return unquoter{to: to, strict: d.StrictStrings}
}

// strictCheck decodes a copied string's raw bytes for the errors
// StrictStrings refuses, keeping nothing.
func (d *Reader) strictCheck(raw []byte) error {
	u := d.unquoter(io.Discard)
	at := d.Offset() - int64(len(raw)) - 1
	for i, ch := range raw {
		if err := u.byte(ch, at+int64(i)); err != nil {
			return err
		}
	}
	return u.end(d.Offset())
}

// validEscapes checks a string's escapes as encoding/json does.
func validEscapes(raw []byte, offset int64) error {
	for i := 0; i < len(raw); i++ {
		if raw[i] != '\\' {
			continue
		}
		i++
		if i >= len(raw) {
			return &SyntaxError{"unexpected end of JSON input", offset}
		}
		switch raw[i] {
		case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
		case 'u':
			for k := 1; k <= 4; k++ {
				if i+k >= len(raw) || !isHex(raw[i+k]) {
					c := byte('"')
					if i+k < len(raw) {
						c = raw[i+k]
					}
					return &SyntaxError{"invalid character " + quoteChar(c) + " in \\u hexadecimal character escape", offset}
				}
			}
			i += 4
		default:
			return &SyntaxError{"invalid character " + quoteChar(raw[i]) + " in string escape code", offset}
		}
	}
	return nil
}

func isHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

// toSink streams one string from its first byte.
func (d *Reader) toSink(dst *bytes.Buffer, sink Sink) error {
	d.pos++ // the opening quote
	u := d.unquoter(sink)
	return d.finishSink(dst, sink, &u)
}

func (d *Reader) finishSink(dst *bytes.Buffer, sink Sink, u *unquoter) error {
	if err := d.unquoteRest(u); err != nil {
		return err
	}
	replacement, err := sink.Close()
	if err != nil {
		return err
	}
	appendQuoted(dst, replacement)
	return nil
}

// appendQuoted writes s as a JSON string.
func appendQuoted(dst *bytes.Buffer, s string) {
	const hexDigits = "0123456789abcdef"
	dst.WriteByte('"')
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '"' || c == '\\':
			dst.WriteByte('\\')
			dst.WriteByte(c)
		case c < 0x20:
			dst.WriteString(`\u00`)
			dst.WriteByte(hexDigits[c>>4])
			dst.WriteByte(hexDigits[c&0xf])
		default:
			dst.WriteByte(c)
		}
	}
	dst.WriteByte('"')
}

// decodeString reads one string from its opening quote, decoding it into
// into or to, either of which may be nil.
func (d *Reader) decodeString(into *bytes.Buffer, to io.Writer) error {
	d.pos++
	u := d.unquoter(io.Discard)
	switch {
	case into != nil:
		u.to = into
	case to != nil:
		u.to = to
	}
	return d.unquoteRest(&u)
}

// unquoteRest decodes up to and past the closing quote.
func (d *Reader) unquoteRest(u *unquoter) error {
	for {
		if d.pos >= len(d.buf) && !d.fill() {
			return d.sourceErr()
		}
		for d.pos < len(d.buf) {
			c := d.buf[d.pos]
			d.pos++
			if c == '"' && u.state == 0 {
				return u.end(d.Offset())
			}
			if err := u.byte(c, d.Offset()); err != nil {
				return err
			}
		}
		if err := u.flush(); err != nil {
			return err
		}
	}
}

// unquoter decodes a string's raw bytes as encoding/json does, one byte at
// a time across reads.
type unquoter struct {
	to    io.Writer
	out   []byte
	state int // 0 plain, 1 after '\', 2..5 hex digits of \u
	hex   rune
	high  rune // a pending high surrogate, or 0
	raw   []byte
	err   error
	// strict refuses what would decode as U+FFFD (BadString); at is the
	// offset of the byte last given.
	strict bool
	at     int64
}

// bad is the error of a string strict refuses, or of one encoding/json
// refuses: syntax when not strict.
func (u *unquoter) bad(syntax error) error {
	if u.strict {
		return &BadString{u.at}
	}
	return syntax
}

func (u *unquoter) emit(p []byte) error {
	u.out = append(u.out, p...)
	if len(u.out) >= step {
		return u.flush()
	}
	return nil
}

func (u *unquoter) flush() error {
	if err := u.flushRaw(false); err != nil {
		return err
	}
	if len(u.out) == 0 {
		return nil
	}
	_, err := u.to.Write(u.out)
	u.out = u.out[:0]
	return err
}

// flushRaw decodes pending plain bytes as UTF-8, keeping an incomplete rune
// unless at is the end.
func (u *unquoter) flushRaw(atEnd bool) error {
	p := u.raw
	for len(p) > 0 {
		if p[0] < utf8.RuneSelf {
			u.out = append(u.out, p[0])
			p = p[1:]
			continue
		}
		if !atEnd && !utf8.FullRune(p) {
			break
		}
		r, size := utf8.DecodeRune(p)
		if u.strict && r == utf8.RuneError && size == 1 {
			return &BadString{u.at}
		}
		u.out = utf8.AppendRune(u.out, r)
		p = p[size:]
	}
	u.raw = append(u.raw[:0], p...)
	return nil
}

func (u *unquoter) pendingHigh() error {
	if u.high > 0 {
		if u.strict {
			return &BadString{u.at}
		}
		u.out = utf8.AppendRune(u.out, utf8.RuneError)
		u.high = 0
	}
	return nil
}

func (u *unquoter) byte(c byte, offset int64) error {
	u.at = offset
	switch u.state {
	case 0:
		if c == '\\' {
			if err := u.flushRaw(true); err != nil {
				return err
			}
			u.state = 1
			return nil
		}
		if c < 0x20 {
			return u.bad(&SyntaxError{"invalid character " + quoteChar(c) + " in string literal", offset})
		}
		if err := u.pendingHigh(); err != nil {
			return err
		}
		u.raw = append(u.raw, c)
		if len(u.raw) >= step {
			if err := u.flushRaw(false); err != nil {
				return err
			}
			if len(u.out) >= step {
				return u.flush()
			}
		}
		return nil
	case 1:
		u.state = 0
		var r byte
		switch c {
		case '"', '\\', '/':
			r = c
		case 'b':
			r = '\b'
		case 'f':
			r = '\f'
		case 'n':
			r = '\n'
		case 'r':
			r = '\r'
		case 't':
			r = '\t'
		case 'u':
			u.state, u.hex = 2, 0
			return nil
		default:
			return u.bad(&SyntaxError{"invalid character " + quoteChar(c) + " in string escape code", offset})
		}
		if err := u.pendingHigh(); err != nil {
			return err
		}
		return u.emit([]byte{r})
	default:
		if !isHex(c) {
			return u.bad(&SyntaxError{"invalid character " + quoteChar(c) + " in \\u hexadecimal character escape", offset})
		}
		v, _ := strconv.ParseUint(string(c), 16, 8)
		u.hex = u.hex<<4 | rune(v)
		u.state++
		if u.state < 6 {
			return nil
		}
		u.state = 0
		r := u.hex
		switch {
		case utf16.IsSurrogate(r) && r < 0xdc00:
			if err := u.pendingHigh(); err != nil {
				return err
			}
			u.high = r
			return nil
		case utf16.IsSurrogate(r):
			if u.high > 0 {
				pair := utf16.DecodeRune(u.high, r)
				u.high = 0
				return u.emit(utf8.AppendRune(nil, pair))
			}
			if u.strict {
				return &BadString{offset}
			}
			return u.emit(utf8.AppendRune(nil, utf8.RuneError))
		}
		if err := u.pendingHigh(); err != nil {
			return err
		}
		return u.emit(utf8.AppendRune(nil, r))
	}
}

func (u *unquoter) end(offset int64) error {
	if u.state != 0 {
		return u.bad(&SyntaxError{"unexpected end of JSON input", offset})
	}
	u.at = offset
	if err := u.pendingHigh(); err != nil {
		return err
	}
	if err := u.flushRaw(true); err != nil {
		return err
	}
	return u.flush()
}

// literal reads true, false, null or a number, appending it to dst.
func (d *Reader) literal(dst *bytes.Buffer) error {
	c, err := d.peek()
	if err != nil {
		return err
	}
	var word string
	switch c {
	case 't':
		word = "true"
	case 'f':
		word = "false"
	case 'n':
		word = "null"
	default:
		return d.number(dst)
	}
	context := map[byte]string{'t': "in literal true (expecting '%c')", 'f': "in literal false (expecting '%c')", 'n': "in literal null (expecting '%c')"}[c]
	for i := 0; i < len(word); i++ {
		b, err := d.peek()
		if err != nil {
			return err
		}
		if b != word[i] {
			return d.bad(b, fmt.Sprintf(context, word[i]))
		}
		d.pos++
	}
	if dst != nil {
		dst.WriteString(word)
	}
	return d.afterValue()
}

// afterValue refuses a value run into the next one without a separator.
func (d *Reader) afterValue() error {
	c, err := d.peek()
	if err != nil {
		if d.depth == 0 {
			return nil
		}
		return err
	}
	if isSpace(c) || c == ',' || c == '}' || c == ']' {
		return nil
	}
	if d.depth == 0 {
		return nil
	}
	if d.path[len(d.path)-1].InKey {
		return d.bad(c, "after object key:value pair")
	}
	return d.bad(c, "after array element")
}

// number reads one number by JSON's grammar. Its digits are kept only for
// dst, and end at MaxToken.
func (d *Reader) number(dst *bytes.Buffer) error {
	var n []byte
	size := 0
	keep := func(c byte) error {
		size++
		if d.MaxToken > 0 && size > d.MaxToken {
			return ErrTooLarge
		}
		if dst != nil {
			n = append(n, c)
		}
		return nil
	}
	take := func() (byte, bool) {
		c, err := d.peek()
		if err != nil {
			return 0, false
		}
		return c, true
	}
	digits := func(context string) error {
		c, ok := take()
		if !ok {
			return d.sourceErr()
		}
		if c < '0' || c > '9' {
			return d.bad(c, context)
		}
		for ok && c >= '0' && c <= '9' {
			if err := keep(c); err != nil {
				return err
			}
			d.pos++
			c, ok = take()
		}
		return nil
	}
	c, _ := take()
	if c == '-' {
		if err := keep(c); err != nil {
			return err
		}
		d.pos++
		if c, ok := take(); !ok {
			return d.sourceErr()
		} else if c < '0' || c > '9' {
			return d.bad(c, "in numeric literal")
		}
	}
	c, ok := take()
	if ok && c == '0' {
		if err := keep(c); err != nil {
			return err
		}
		d.pos++
	} else if err := digits("in numeric literal"); err != nil {
		return err
	}
	if c, ok := take(); ok && c == '.' {
		if err := keep(c); err != nil {
			return err
		}
		d.pos++
		if err := digits("after decimal point in numeric literal"); err != nil {
			return err
		}
	}
	if c, ok := take(); ok && (c == 'e' || c == 'E') {
		if err := keep(c); err != nil {
			return err
		}
		d.pos++
		if c, ok := take(); ok && (c == '+' || c == '-') {
			if err := keep(c); err != nil {
				return err
			}
			d.pos++
		}
		if err := digits("in exponent of numeric literal"); err != nil {
			return err
		}
	}
	if dst != nil {
		dst.Write(n)
	}
	return d.afterValue()
}
