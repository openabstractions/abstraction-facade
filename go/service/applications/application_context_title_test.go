package applications

import (
	"strings"
	"testing"
)

func TestNormalizeChatTitleSharesNativeScalarAndByteBounds(t *testing.T) {
	for _, value := range []string{"", strings.Repeat("é", 200), strings.Repeat("😀", 200), "Review\u202e\n plan"} {
		got, ok := NormalizeChatTitle(value)
		if !ok {
			t.Fatal(value)
		}
		want := value
		if value == "Review\u202e\n plan" {
			want = "Review plan"
		}
		if got != want {
			t.Fatal(got, want)
		}
	}
	for _, value := range []string{strings.Repeat("a", 201), strings.Repeat("é", 201), string([]byte{0xff})} {
		if _, ok := NormalizeChatTitle(value); ok {
			t.Fatal("invalid native title accepted")
		}
	}
}
