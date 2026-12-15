package redacttest

import (
	"math/rand/v2"
	"strings"
)

// fuzzPieces build lines near every rule's edges.
var fuzzPieces = []string{
	"token", "TOKEN", "key", "secret", "password", "passwd", "passphrase", "credential", "signature", "cookie",
	"authorization", "auth", "pass", "pwd", "pw", "sig", "author", "bypass", "signal", "-", "--", "_", ".", " ",
	"  ", "\t", "=", "=>", ":", ">", `"`, `'`, `\"`, "\\", "is", "was", "are", " is ", " is: ", "x", "abc", "9",
	strings.Repeat("x", 60), strings.Repeat("y", 70), "\n", ",", "é",
	"Authorization", "proxy-", "set-", "Cookie", "bearer", "Bearer", "://", "@", "http", "a1+b", "/",
	"hf_", "sk-", "ghp_", "github_pat_", "glpat-", "xoxb-", "eyJ", "AKIA", "ASIA", "AIza", "Ab1",
	strings.Repeat("A1", 8), strings.Repeat("Q9z_", 9), "%", "+",
}

// RandomLines are n lines built from fuzzPieces, the same on every run.
func RandomLines(n int) []string {
	r := rand.New(rand.NewPCG(1, 2))
	lines := make([]string, n)
	for i := range lines {
		lines[i] = randomLine(r)
	}
	return lines
}

func randomLine(r *rand.Rand) string {
	var b strings.Builder
	for n := r.IntN(14) + 1; n > 0; n-- {
		b.WriteString(fuzzPieces[r.IntN(len(fuzzPieces))])
	}
	return b.String()
}
