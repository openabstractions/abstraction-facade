package redact

import (
	"strings"
	"unicode"
)

// SecretName reports whether a name's whole value is a secret: a log
// attribute key, a question slot or a form field. Case does not matter,
// - and . read as _ and a camel-case word starts a part (accessToken reads
// as access_token), so every dotted part counts (x.password.value,
// private.key). The name is secret when it holds a nameWords entry
// anywhere, also across _, holds a secretParts word as a whole part, or
// ends in a nameEndings entry, alone or after _. A dotted name whose last
// part is a tokenDescribers entry (secret.name) and measurementNames
// describe a secret or hold numbers, and stay readable. A name marked
// .private is judged by the name it marks.
func SecretName(name string) bool {
	if n := len(name) - len(".private"); n > 0 && strings.EqualFold(name[n:], ".private") {
		name = name[:n]
	}
	if measurementNames[strings.ToLower(name)] {
		return false
	}
	if i := strings.LastIndexByte(name, '.'); i >= 0 && tokenDescribers[strings.ToLower(name[i+1:])] {
		return false
	}
	if strings.IndexFunc(name, unicode.IsUpper) >= 0 {
		name = strings.ToLower(camelParts(name))
	}
	name = partJoiner.Replace(name)
	joined := strings.ReplaceAll(name, "_", "")
	for _, word := range nameWords {
		if strings.Contains(joined, word) {
			return true
		}
	}
	// credential alone names which credential; a longer name holding it
	// holds the credential's value.
	if name != "credential" && strings.Contains(name, "credential") {
		return true
	}
	if secretPart(name) {
		return true
	}
	for _, word := range nameEndings {
		if name == word || strings.HasSuffix(name, "_"+word) {
			return true
		}
	}
	return false
}

// camelParts puts _ before each camel-case word: accessToken becomes
// access_Token and HFToken HF_Token.
func camelParts(name string) string {
	runes := []rune(name)
	var b strings.Builder
	for i, r := range runes {
		if i > 0 && unicode.IsUpper(r) {
			prev := runes[i-1]
			nextLower := i+1 < len(runes) && unicode.IsLower(runes[i+1])
			if unicode.IsLower(prev) || unicode.IsDigit(prev) || (unicode.IsUpper(prev) && nextLower) {
				b.WriteByte('_')
			}
		}
		b.WriteRune(r)
	}
	return b.String()
}

// nameWords mark a secret anywhere in a name. They are matched with the
// name's _ removed, so api_key_value and privateKeyPem hold them.
var nameWords = []string{"password", "passwd", "passphrase", "secret", "signature", "apikey", "privatekey", "accesskey", "signingkey"}

// nameEndings mark a secret as a name's last part. A name that is
// credential alone names which credential and stays readable; SecretName
// treats credential inside a longer name as a secret.
var nameEndings = []string{"auth", "pass", "pwd", "pw", "sig"}

// measurementNames are whole names whose value is a measurement although
// their last part is a secret ending.
var measurementNames = map[string]bool{
	"gen_ai.server.time_to_first_token": true,
}

// secretPart reports a name with a secretParts word as a whole part, digits
// after it allowed (token_value, token2, access_token_old, cookie_header),
// whose last part does not say the value describes it (x_api_token_id,
// cookie_name). tokens, the plural, names counts.
func secretPart(name string) bool {
	parts := strings.Split(name, "_")
	for i, part := range parts {
		if !secretParts[strings.TrimRight(part, "0123456789")] {
			continue
		}
		if i == len(parts)-1 || !tokenDescribers[parts[len(parts)-1]] {
			return true
		}
	}
	return false
}

// secretParts are whole name parts whose value is a secret.
var secretParts = map[string]bool{"token": true, "authorization": true, "authorizations": true, "cookie": true, "cookies": true}

// tokenDescribers are last parts whose value describes a secret and holds
// none: its id, count, type, name, limit, timestamps, or the file or path
// it is kept in.
var tokenDescribers = map[string]bool{
	"id": true, "ids": true, "count": true, "type": true, "name": true, "limit": true,
	"timestamps": true, "file": true, "path": true,
}

// DescribedName reports a name in running text whose last part says its
// value describes a secret and holds none (token_id, cookie_name,
// authorization_id), when no nameWords entry or credential is in it.
func DescribedName(name string) bool {
	if strings.IndexFunc(name, unicode.IsUpper) >= 0 {
		name = strings.ToLower(camelParts(name))
	}
	name = partJoiner.Replace(name)
	i := strings.LastIndexByte(name, '_')
	if i < 0 || !tokenDescribers[name[i+1:]] {
		return false
	}
	joined := strings.ReplaceAll(name, "_", "")
	for _, word := range nameWords {
		if strings.Contains(joined, word) {
			return false
		}
	}
	return !strings.Contains(name, "credential")
}

// partJoiner reads - and . in a name as _.
var partJoiner = strings.NewReplacer("-", "_", ".", "_")
