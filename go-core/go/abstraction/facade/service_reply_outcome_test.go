package facade

import "testing"

func TestServiceReplyOutcomeReadsEnvelope(t *testing.T) {
	request := &oaServiceFrame{Version: 1, Service: "abstraction.facade/applications@3", Method: "Observe"}
	cases := []struct {
		name    string
		payload Raw
		err     error
		word    string
		refused bool
	}{
		{"ok page", `{"applications":[{"name":"a"}],"outcome":"page"}`, nil, "page", false},
		{"ok forbidden", `{"note":{"x":[1,2]},"outcome":"forbidden"}`, nil, "forbidden", true},
		{"error reply", "", &ServiceError{Code: ServiceErrorCodeHandlerError}, string(ServiceErrorCodeHandlerError), true},
		{"dispatch error", "", DispatchError(string(ServiceErrorCodeUnknownMethod)), string(ServiceErrorCodeUnknownMethod), true},
	}
	for _, c := range cases {
		frame, err := serviceReply(request, c.payload, c.err)
		if err != nil {
			t.Fatalf("%s: build reply: %v", c.name, err)
		}
		service, method, word, refused := ServiceReplyOutcome(frame)
		if service != request.Service || method != request.Method || word != c.word || refused != c.refused {
			t.Fatalf("%s: got %q %q %q %v", c.name, service, method, word, refused)
		}
	}
	if s, m, w, r := ServiceReplyOutcome([]byte("not a reply")); s != "" || m != "" || w != "" || r {
		t.Fatalf("a non-envelope read as %q %q %q %v", s, m, w, r)
	}
}
