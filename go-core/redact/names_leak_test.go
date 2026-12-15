package redact

import "testing"

// Names an earlier list hid (the logging store, the popup log or the log
// sources) whose value is a secret: camelCase, a secret part before a
// value-like last part, and plurals of key and cookie.
func TestSecretNameKeepsWhatEarlierListsHid(t *testing.T) {
	for _, name := range []string{
		"accessToken", "refreshToken", "idToken", "sessionToken", "ApiToken", "HFToken", "RegistrationToken",
		"api_key_value", "api_key_pem", "api_key_b64", "apiKeyValue", "api_keys",
		"private_key_pem", "private_key_value", "privateKeyPem",
		"accessKey", "StorageAccessKey", "access_key_value", "access_keys",
		"authorization_header", "authorization_value", "authorizationValue", "proxy_authorization",
		"cookie_value", "cookieValue", "cookies", "cookie_header",
		"signing_key_b64",
	} {
		if !SecretName(name) {
			t.Errorf("%s reads as no secret", name)
		}
	}
	for _, name := range []string{
		"max_tokens", "input_tokens", "completion_tokens_details", "tokenizer", "TokensOut", "token_count", "token_id",
		"credential", "gen_ai.server.time_to_first_token", "cookie_name", "authorization_id",
	} {
		if SecretName(name) {
			t.Errorf("%s reads as a secret", name)
		}
	}
}
