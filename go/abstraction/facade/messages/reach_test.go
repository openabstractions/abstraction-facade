package messages

import (
	"bytes"
	"errors"
	"testing"
)

// Every reach word survives the generated codec, an inbox without reach
// omits the field, and an unknown reach word is refused.
func TestInboxReachRoundTrip(t *testing.T) {
	for _, reach := range InboxReachValues() {
		in := InboxPage{Outcome: OutcomePage, Inboxes: []Inbox{{Program: "app:receiver", Context: "context", Revision: "r", LastSeenUnixMs: 1, Reach: new(reach)}}}
		raw := EncodeInboxPage(&in)
		if !bytes.Contains(raw, []byte(`"reach": "`+reach.String()+`"`)) {
			t.Fatalf("%s not on the wire: %s", reach, raw)
		}
		out, err := DecodeInboxPage(raw)
		if err != nil || len(out.Inboxes) != 1 || out.Inboxes[0].Reach == nil || *out.Inboxes[0].Reach != reach {
			t.Fatalf("%s round trip: %+v %v", reach, out, err)
		}
		if !bytes.Equal(EncodeInboxPage(out), raw) {
			t.Fatalf("%s re-encoding changed the document", reach)
		}
	}
	if got := []string{InboxReachOpen.String(), InboxReachQueued.String(), InboxReachStartsOnQuestion.String()}; got[0] != "open" || got[1] != "queued" || got[2] != "starts_on_question" {
		t.Fatal(got)
	}
	absent := EncodeInboxPage(&InboxPage{Outcome: OutcomePage, Inboxes: []Inbox{{Program: "app:receiver", Context: "context", Revision: "r"}}})
	if bytes.Contains(absent, []byte(`"reach"`)) {
		t.Fatalf("absent reach was written: %s", absent)
	}
	if out, err := DecodeInboxPage(absent); err != nil || out.Inboxes[0].Reach != nil {
		t.Fatalf("absent reach: %+v %v", out, err)
	}
	unknown := bytes.Replace(EncodeInboxPage(&InboxPage{Outcome: OutcomePage, Inboxes: []Inbox{{Program: "app:receiver", Context: "context", Revision: "r", Reach: new(InboxReachQueued)}}}), []byte(`"queued"`), []byte(`"sleeping"`), 1)
	var refusal *Refusal
	if _, err := DecodeInboxPage(unknown); !errors.As(err, &refusal) || refusal.Word != "bad_enum" {
		t.Fatalf("unknown reach word accepted: %v", err)
	}
}
