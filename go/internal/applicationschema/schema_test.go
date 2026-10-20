package applicationschema

import "testing"

func TestApplicationSchemaSharedNativeReceiver(t *testing.T) {
	schema := []byte(`{"type":"object","properties":{"name":{"type":"string","minLength":1,"maxLength":2},"n":{"type":"integer","minimum":0,"maximum":2},"items":{"type":"array","items":{"enum":["a","b"]},"maxItems":2}},"required":["name"],"additionalProperties":false}`)
	if err := ValidateApplicationSchema(schema, nil); err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{`{"name":"é","n":2,"items":["a"]}`, `{"name":"<"}`, `{"name":"好🙂"}`} {
		if err := ValidateApplicationSchema(schema, []byte(value)); err != nil {
			t.Fatalf("valid %s: %v", value, err)
		}
	}
	for _, value := range []string{`null`, `[]`, `{}`, `{"name":""}`, `{"name":"abc"}`, `{"name":"a","n":2.5}`, `{"name":"a","items":["c"]}`, `{"name":"a","other":1}`, `{"name":"a","name":"b"}`} {
		if err := ValidateApplicationSchema(schema, []byte(value)); err == nil {
			t.Fatalf("accepted invalid %s", value)
		}
	}
	for _, schema := range []string{`{"$ref":"https://example.invalid/schema"}`, `{"pattern":".*"}`, `{"oneOf":[{}]}`, `{"properties":{"x":{"unknown":true}}}`, `{"type":"object","type":"string"}`} {
		if err := ValidateApplicationSchema([]byte(schema), nil); err == nil {
			t.Fatalf("accepted unsupported %s", schema)
		}
	}
	if err := ValidateApplicationSchema([]byte(`{"type":["string","null"]}`), []byte(`null`)); err != nil {
		t.Fatal(err)
	}
	if err := ValidateApplicationSchema([]byte(`{"type":"string"}`), []byte{}); err == nil {
		t.Fatal("empty nonnil value treated as schema-only")
	}
}

func TestApplicationSchemaCoreVocabulary(t *testing.T) {
	// The closed command-input schema in both existing cores' registration
	// cases: node/steps/cfg, required node, no additional properties.
	const input = `{"type":"object","properties":{"node":{"type":"string"},"steps":{"type":"integer"},"cfg":{"type":"integer"}},"required":["node"],"additionalProperties":false}`
	cases := []struct {
		schema, value string
		want          bool
	}{
		{input, `{"node":"5","steps":30}`, true},
		{input, `{"steps":30}`, false},
		{input, `{"node":"5","steps":true}`, false},
		{input, `{"node":"5","extra":1}`, false},
		{`{"type":"array","items":{"type":"number","minimum":1,"maximum":3}}`, `[1,2.5,3]`, true},
		{`{"type":"array","items":{"type":"number","minimum":1,"maximum":3}}`, `[1,4]`, false},
		{`{"enum":[{"a":1,"b":2}]}`, `{"b":2,"a":1.0}`, true},
		{`{"type":["string","null"]}`, `null`, true},
		{`{"const":{"x":[1,2]}}`, `{"x":[1,3]}`, false},
		{`{"type":"string","minLength":2,"maxLength":2}`, `"😀a"`, true},
		{`{"type":"string","minLength":2}`, `"😀"`, false},
		{`{"type":"array","minItems":1,"maxItems":2,"items":false}`, `[]`, false},
		{`{"type":"object","additionalProperties":{"type":"integer"}}`, `{"n":1}`, true},
		{`{"type":"object","additionalProperties":{"type":"integer"}}`, `{"n":false}`, false},
		{`{"minimum":9007199254740993}`, `9007199254740992`, false},
		{`{"minimum":1e999999999999999999999999}`, `1`, false},
		{`{"minimum":-1e999999999999999999999999}`, `0`, true},
	}
	for _, c := range cases {
		t.Run(c.value+"/"+c.schema, func(t *testing.T) {
			s, err := Parse(c.schema)
			if err != nil {
				t.Fatal(err)
			}
			v, err := JSON(c.value)
			if err != nil {
				t.Fatal(err)
			}
			if got := applicationSchemaConforms(s, v); got != c.want {
				t.Fatalf("conforms=%v want%v", got, c.want)
			}
		})
	}
}

func TestApplicationSchemaRefusesUnsupportedSemantics(t *testing.T) {
	for _, raw := range []string{
		`{"$ref":"https://example.invalid/schema"}`, `{"$schema":"unknown-dialect"}`, `{"pattern":".*"}`, `{"oneOf":[{}]}`, `{"type":"unknown"}`, `{"type":[]}`, `{"enum":[]}`, `{"minimum":"1"}`, `{"minLength":-1}`, `{"required":["x","x"]}`, `{"items":[]}`, `{"type":"object","type":"string"}`, `{"properties":{"x":{"format":"email"}}}`, `[]`,
	} {
		t.Run(raw, func(t *testing.T) {
			if _, err := Parse(raw); err == nil {
				t.Fatal("unsupported schema accepted")
			}
		})
	}
	for _, raw := range []string{`{"x":1,"x":2}`, `{"x":"\ud800"}`, `{"x":01}`, `{} {}`} {
		if _, err := JSON(raw); err == nil {
			t.Errorf("malformed JSON accepted: %s", raw)
		}
	}
}

// FAC-M29: a refused schema names the keyword that refused it, so a pydantic
// or zod schema says which keyword to drop.
func TestApplicationSchemaRefusalNamesTheKeyword(t *testing.T) {
	for _, tc := range []struct{ schema, keyword string }{
		{`{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"object"}`, "$schema"},
		{`{"type":"object","properties":{"when":{"type":"string","format":"date-time"}}}`, "format"},
		{`{"properties":{"a":{"anyOf":[{}]},"b":{"pattern":"x"}}}`, "anyOf"},
		{`{"type":"text"}`, "type"},
		{`{"items":7}`, "items"},
		{`{"default":1,"examples":[1]}`, "default"},
		{`{"bad key!":1}`, ""},
	} {
		_, err := Parse(tc.schema)
		if err == nil {
			t.Fatalf("accepted %s", tc.schema)
		}
		if got := RefusedKeyword(err); got != tc.keyword {
			t.Fatalf("%s: keyword %q, want %q (%v)", tc.schema, got, tc.keyword, err)
		}
	}
	if _, err := Parse(`[]`); err == nil || RefusedKeyword(err) != "" {
		t.Fatalf("non-object schema: %v", err)
	}
}
