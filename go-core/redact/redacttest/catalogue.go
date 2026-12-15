package redacttest

import "strings"

// GoogleKey is a built Google API key shape: AIza and 35 characters, with
// - and _ less than 16 characters apart so no long-run rule finds it.
var GoogleKey = "AIza" + "Sy" + strings.Repeat("EXAMPLE-0_", 3) + "abc"

// NameValue is the value SecretNames rows carry.
const NameValue = "Nam3dTok3nValue"

// SecretNames is the union of the secret names OA's redaction catalogue,
// the logging store's attribute list and the popup log's slot list knew.
// A value under each name is a secret wherever it is written: as a log
// attribute, a question slot, or name=value in text.
var SecretNames = []string{
	// logging's attribute words and endings
	"password", "db_passwd", "passphrase", "client_secret", "access_token", "token", "authorization",
	"auth", "x-auth", "cookie", "set-cookie", "api_key", "apikey", "aws.access_key", "secret_key",
	"private_key", "signing_key", "credentials",
	// the popup log's slot words
	"db_credential_value", "privatekey", "api_token",
	// go-core's own name words
	"signature", "db_pwd", "pw", "sig", "pass",
	// token as a whole part, digits after it allowed
	"token_value", "token2", "access_token_old",
	// camel case, as platform logs and JSON name fields
	"accessToken", "refreshToken", "XAuthToken", "HFToken", "setCookie", "ProxyAuthorization",
	"AccessKey", "apiKey", "APIKeys", "clientSecret", "dbPassword",
	// digits, upper case and mixed forms
	"oauth2Token", "OPENAI_API_KEY", "openaiApiKey", "x-amz-security-token",
	// a secret part followed by another part, plurals, and more camel case
	"idToken", "sessionToken", "ApiToken", "RegistrationToken",
	"api_key_value", "api_key_pem", "api_key_b64", "apiKeyValue", "api_keys",
	"private_key_pem", "private_key_value", "privateKeyPem",
	"accessKey", "StorageAccessKey", "access_key_value", "access_keys",
	"authorization_header", "authorization_value", "authorizationValue", "proxy_authorization",
	"cookie_value", "cookieValue", "cookies", "cookie_header", "signing_key_b64",
	// a name marked private is judged by the name it marks
	"pw.private", "db_pass.PRIVATE",
	// every dotted part counts
	"x.password.value", "private.key", "db.api_key.current", "Auth.Token.Value",
	// details can hold the token itself
	"output_token_details", "token_details",
}

// OrdinaryNames hold values that are no secret and stay readable as log
// attributes and question slots.
var OrdinaryNames = []string{
	"question.key", "request.key", "request_ref.key", "max_tokens", "input_tokens", "tokens_per_day",
	"tokenizer", "gen_ai.server.time_to_first_token", "author", "bypass", "signal", "program", "command",
	"keyboard", "monkey",
	// credential alone names which credential: "huggingface".
	"credential", "secret.name", "token.type", "x.password.id",
	// a last part that describes a secret: its id, its count, its file
	"x-api-token-id", "token_timestamps", "token-file", "token_count", "token_id",
	"completion_tokens_details", "TokensOut", "cookie_name", "authorization_id",
	"maxTokens", "inputTokens", "tokenCount", "accessTokenId",
}

// NamedLines are SecretNames written as name=value and as "name": "value"
// in text.
func NamedLines() []string {
	var out []string
	for _, name := range SecretNames {
		out = append(out, name+"="+NameValue, `{"`+name+`": "`+NameValue+`"}`)
	}
	return out
}

// Shapes are secrets with no name before them, one per shape any of the
// three catalogues knew, each in a short line.
func Shapes() []string {
	return []string{
		"upstream refused " + GoogleKey + " today",
		"pull with hf_AbCdEf0123456789EXAMPLE now",
		"OPENAI sk-proj-abc_123 refused",
		"push ghp_0123456789abcdefghijABCDEFGHIJEXAMPLE done",
		"aws AKIAIOSFODNN7EXAMPLE denied",
		"jwt eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.c2ln end",
		"fetch https://user:pa55word@example.com/x",
		"Authorization: Bearer abc.DEF-1",
	}
}
