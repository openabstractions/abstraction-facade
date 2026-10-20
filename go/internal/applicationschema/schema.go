package applicationschema

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/openabstractions/abstraction-facade/go/abstraction/facade/appmodel"
)

// ValidateApplicationSchema validates the bounded appmodel core vocabulary.
// A nil value checks the schema alone; a nonnil value checks its original JSON
// bytes as well. It performs no lookup, evaluation, or authority admission.
// Unknown keywords and references refuse rather than claiming full JSON Schema.
func ValidateApplicationSchema(schema, value []byte) error {
	s, err := Parse(string(schema))
	if err != nil {
		return err
	}
	if value == nil {
		return nil
	}
	if len(value) > 1<<20 {
		return errors.New("value size")
	}
	v, err := JSON(string(value))
	if err != nil {
		return err
	}
	if !applicationSchemaConforms(s, v) {
		return errors.New("value does not conform")
	}
	return nil
}

// This implements the bounded application-core keyword vocabulary documented
// in javascript/appmodel/README.md and project.mjs conforms. Registration
// refuses unknown keywords/references; no remote schema lookup occurs.
func JSON(raw string) (any, error) {
	// Reuse the canonical opaque JSON decoder for duplicate keys, spelling,
	// Unicode and depth. The wrapper conveys no call or authority.
	if _, err := appmodel.DecodeGatewayCall([]byte(`{"application":"schema","instance":"schema","tool":"schema","arguments":` + raw + `}`)); err != nil {
		return nil, err
	}
	d := json.NewDecoder(bytes.NewBufferString(raw))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		return nil, err
	}
	var extra any
	if err := d.Decode(&extra); err != io.EOF {
		return nil, errors.New("trailing JSON")
	}
	return v, nil
}
func Parse(raw string) (map[string]any, error) {
	if len(raw) > 65536 {
		return nil, errors.New("size")
	}
	v, err := JSON(raw)
	if err != nil {
		return nil, err
	}
	s, ok := v.(map[string]any)
	if !ok {
		return nil, errors.New("unsupported schema")
	}
	if keyword, ok := applicationSchemaRefusal(s, 0, ""); !ok {
		if keyword == "" {
			return nil, errors.New("unsupported schema")
		}
		return nil, &KeywordError{Keyword: keyword}
	}
	return s, nil
}

// Decimal exponents remain integers. Comparing 1e999999999 never allocates
// that many zeroes; all working storage stays bounded by the JSON spelling.
type applicationDecimal struct {
	sign   int
	digits string
	order  *big.Int
}

func (d *applicationDecimal) Sign() int { return d.sign }
func (d *applicationDecimal) IsInt() bool {
	return d.sign == 0 || d.order.Cmp(big.NewInt(int64(len(d.digits)))) >= 0
}
func (d *applicationDecimal) Cmp(other *applicationDecimal) int {
	if d.sign < other.sign {
		return -1
	}
	if d.sign > other.sign {
		return 1
	}
	if d.sign == 0 {
		return 0
	}
	if c := d.order.Cmp(other.order); c != 0 {
		return c * d.sign
	}
	n := max(len(d.digits), len(other.digits))
	for i := 0; i < n; i++ {
		a, b := byte('0'), byte('0')
		if i < len(d.digits) {
			a = d.digits[i]
		}
		if i < len(other.digits) {
			b = other.digits[i]
		}
		if a < b {
			return -d.sign
		}
		if a > b {
			return d.sign
		}
	}
	return 0
}
func applicationNumber(v any) (*applicationDecimal, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return nil, false
	}
	raw := string(n)
	sign := 1
	if strings.HasPrefix(raw, "-") {
		sign = -1
		raw = raw[1:]
	}
	mantissa, exponent, hasExponent := strings.Cut(raw, "e")
	if !hasExponent {
		mantissa, exponent, hasExponent = strings.Cut(raw, "E")
	}
	order := new(big.Int)
	if hasExponent {
		if _, ok := order.SetString(exponent, 10); !ok {
			return nil, false
		}
	}
	integer, fraction, _ := strings.Cut(mantissa, ".")
	digits := integer + fraction
	trimmed := strings.TrimLeft(digits, "0")
	leading := len(digits) - len(trimmed)
	if trimmed == "" {
		return &applicationDecimal{order: new(big.Int)}, true
	}
	order.Add(order, big.NewInt(int64(len(integer)-leading)))
	return &applicationDecimal{sign: sign, digits: strings.TrimRight(trimmed, "0"), order: order}, true
}
func applicationNonnegativeInteger(v any) bool {
	n, ok := applicationNumber(v)
	return ok && n.IsInt() && n.Sign() >= 0
}
func applicationSchemaType(t any) bool {
	s, ok := t.(string)
	if !ok {
		return false
	}
	switch s {
	case "object", "array", "string", "boolean", "null", "integer", "number":
		return true
	}
	return false
}
// KeywordError is a schema refused for one keyword outside the profile, or
// for a profile keyword with a value the profile refuses. Keyword is the first
// such keyword a depth-first walk meets, visiting each object's keys in byte
// order. Name gives the form a refusal word may carry.
type KeywordError struct{ Keyword string }

func (e *KeywordError) Error() string {
	return "unsupported schema keyword " + strconv.Quote(e.Keyword)
}

// Name is the keyword when it is 1..64 bytes of ASCII letters, digits, '$',
// '_' or '-', and empty otherwise. A refusal word appends only this form.
func (e *KeywordError) Name() string {
	if len(e.Keyword) == 0 || len(e.Keyword) > 64 {
		return ""
	}
	for _, b := range []byte(e.Keyword) {
		if !(b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '$' || b == '_' || b == '-') {
			return ""
		}
	}
	return e.Keyword
}

// RefusedKeyword returns the keyword a Parse error names, or "".
func RefusedKeyword(err error) string {
	var keyword *KeywordError
	if errors.As(err, &keyword) {
		return keyword.Name()
	}
	return ""
}

// applicationSchemaRefusal reports whether v is in the profile and, when it is
// not, the keyword that refused it. parent names the keyword holding a nested
// schema that is neither an object nor a boolean.
func applicationSchemaRefusal(v any, depth int, parent string) (string, bool) {
	if depth >= 1000 {
		return parent, false
	}
	if _, ok := v.(bool); ok {
		return "", true
	}
	s, ok := v.(map[string]any)
	if !ok {
		return parent, false
	}
	keys := make([]string, 0, len(s))
	for k := range s {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		x := s[k]
		switch k {
		case "type":
			if ts, ok := x.([]any); ok {
				if len(ts) == 0 {
					return k, false
				}
				for _, t := range ts {
					if !applicationSchemaType(t) {
						return k, false
					}
				}
			} else if !applicationSchemaType(x) {
				return k, false
			}
		case "enum":
			a, ok := x.([]any)
			if !ok || len(a) == 0 {
				return k, false
			}
		case "const":
		case "properties":
			p, ok := x.(map[string]any)
			if !ok {
				return k, false
			}
			names := make([]string, 0, len(p))
			for name := range p {
				names = append(names, name)
			}
			sort.Strings(names)
			for _, name := range names {
				if keyword, ok := applicationSchemaRefusal(p[name], depth+1, k); !ok {
					return keyword, false
				}
			}
		case "required":
			a, ok := x.([]any)
			if !ok {
				return k, false
			}
			seen := map[string]bool{}
			for _, r := range a {
				name, ok := r.(string)
				if !ok || seen[name] {
					return k, false
				}
				seen[name] = true
			}
		case "additionalProperties", "items":
			if keyword, ok := applicationSchemaRefusal(x, depth+1, k); !ok {
				return keyword, false
			}
		case "minimum", "maximum":
			if _, ok := applicationNumber(x); !ok {
				return k, false
			}
		case "minLength", "maxLength", "minItems", "maxItems":
			if !applicationNonnegativeInteger(x) {
				return k, false
			}
		case "title", "description":
			if _, ok := x.(string); !ok {
				return k, false
			}
		default:
			return k, false
		}
	}
	return "", true
}
func applicationSame(a, b any) bool {
	if x, ok := applicationNumber(a); ok {
		y, ok := applicationNumber(b)
		return ok && x.Cmp(y) == 0
	}
	switch x := a.(type) {
	case nil:
		return b == nil
	case bool:
		y, ok := b.(bool)
		return ok && x == y
	case string:
		y, ok := b.(string)
		return ok && x == y
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for i, v := range x {
			if !applicationSame(v, y[i]) {
				return false
			}
		}
		return true
	case map[string]any:
		y, ok := b.(map[string]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for k, v := range x {
			w, ok := y[k]
			if !ok || !applicationSame(v, w) {
				return false
			}
		}
		return true
	}
	return false
}
func applicationTyped(t string, v any) bool {
	switch t {
	case "object":
		_, ok := v.(map[string]any)
		return ok
	case "array":
		_, ok := v.([]any)
		return ok
	case "string":
		_, ok := v.(string)
		return ok
	case "boolean":
		_, ok := v.(bool)
		return ok
	case "null":
		return v == nil
	case "number":
		_, ok := applicationNumber(v)
		return ok
	case "integer":
		n, ok := applicationNumber(v)
		return ok && n.IsInt()
	}
	return false
}
func applicationSchemaConforms(schema, value any) bool {
	_, kind := applicationSchemaMismatch(schema, value, "")
	return kind == ""
}

// Mismatch reports the first place value departs from schema: the member
// path, dot-separated with [i] for an array element and empty for the value
// itself, and one of missing, unknown, type or bound. A conforming value
// reports an empty kind. Required members are checked in the schema's order
// before an object's members, which are checked in code-point order.
func Mismatch(schema map[string]any, value any) (path, kind string) {
	return applicationSchemaMismatch(schema, value, "")
}

func applicationSchemaMember(path, name string) string {
	if path == "" {
		return name
	}
	return path + "." + name
}

func applicationSchemaMismatch(schema, value any, path string) (string, string) {
	if b, ok := schema.(bool); ok {
		if b {
			return "", ""
		}
		return path, "type"
	}
	s, ok := schema.(map[string]any)
	if !ok {
		return path, "type"
	}
	if t, ok := s["type"]; ok {
		matched := false
		if ts, ok := t.([]any); ok {
			for _, t := range ts {
				matched = matched || applicationTyped(t.(string), value)
			}
		} else {
			matched = applicationTyped(t.(string), value)
		}
		if !matched {
			return path, "type"
		}
	}
	if e, ok := s["enum"].([]any); ok {
		matched := false
		for _, x := range e {
			matched = matched || applicationSame(x, value)
		}
		if !matched {
			return path, "bound"
		}
	}
	if c, ok := s["const"]; ok && !applicationSame(c, value) {
		return path, "bound"
	}
	if n, ok := applicationNumber(value); ok {
		if b, ok := s["minimum"]; ok {
			bound, _ := applicationNumber(b)
			if n.Cmp(bound) < 0 {
				return path, "bound"
			}
		}
		if b, ok := s["maximum"]; ok {
			bound, _ := applicationNumber(b)
			if n.Cmp(bound) > 0 {
				return path, "bound"
			}
		}
	}
	within := func(n int, low, high string) bool {
		size, _ := applicationNumber(json.Number(strconv.Itoa(n)))
		if x, ok := s[low]; ok {
			b, _ := applicationNumber(x)
			if size.Cmp(b) < 0 {
				return false
			}
		}
		if x, ok := s[high]; ok {
			b, _ := applicationNumber(x)
			if size.Cmp(b) > 0 {
				return false
			}
		}
		return true
	}
	switch v := value.(type) {
	case string:
		if !within(utf8.RuneCountInString(v), "minLength", "maxLength") {
			return path, "bound"
		}
	case []any:
		if !within(len(v), "minItems", "maxItems") {
			return path, "bound"
		}
		if item, ok := s["items"]; ok {
			for i, x := range v {
				if at, kind := applicationSchemaMismatch(item, x, path+"["+strconv.Itoa(i)+"]"); kind != "" {
					return at, kind
				}
			}
		}
	case map[string]any:
		if required, ok := s["required"].([]any); ok {
			for _, r := range required {
				if _, ok := v[r.(string)]; !ok {
					return applicationSchemaMember(path, r.(string)), "missing"
				}
			}
		}
		props, _ := s["properties"].(map[string]any)
		names := make([]string, 0, len(v))
		for k := range v {
			names = append(names, k)
		}
		sort.Strings(names)
		for _, k := range names {
			at := applicationSchemaMember(path, k)
			if p, ok := props[k]; ok {
				if at, kind := applicationSchemaMismatch(p, v[k], at); kind != "" {
					return at, kind
				}
			} else if p, ok := s["additionalProperties"]; ok {
				if b, ok := p.(bool); ok && !b {
					return at, "unknown"
				}
				if at, kind := applicationSchemaMismatch(p, v[k], at); kind != "" {
					return at, kind
				}
			}
		}
	}
	return "", ""
}
