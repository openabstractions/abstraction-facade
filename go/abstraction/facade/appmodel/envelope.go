package appmodel

import "reflect"

// WordMemberCount is the refusal of an Envelope document that carries no
// member or more than one (CONTRACT.md FAC-M33). The generated codec accepts
// both, because the definition language has no union (idl/LANGUAGE.md
// DEF-F2), so the check runs after the codec.
const WordMemberCount = "member_count"

// members counts the members present in env.
func members(env *Envelope) int {
	if env == nil {
		return 0
	}
	value := reflect.ValueOf(env).Elem()
	n := 0
	for i := 0; i < value.NumField(); i++ {
		if !value.Field(i).IsNil() {
			n++
		}
	}
	return n
}

// DecodeOne decodes an Envelope document as Decode does and refuses it with
// WordMemberCount at byte 0 unless exactly one member is present.
func DecodeOne(in []byte) (*Envelope, error) {
	env, err := Decode(in)
	if err != nil {
		return nil, err
	}
	if members(env) != 1 {
		return nil, &Refusal{Word: WordMemberCount, Offset: 0}
	}
	return env, nil
}
