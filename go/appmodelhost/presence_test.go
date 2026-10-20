package appmodelhost

import (
	"context"
	"errors"
	"io"
	"net"
	"reflect"
	"strings"
	"testing"
	"time"

	wire "github.com/openabstractions/abstraction-facade/go/abstraction/facade"
	"github.com/openabstractions/abstraction-identity/listen"
)

func TestServiceIssuedInstanceAndWithdrawal(t *testing.T) {
	lib := library(t)
	announced, withdrawn := 0, 0
	calls := presenceCalls{
		announce: func(ctx context.Context, key string, p wire.ApplicationPresence) (wire.ApplicationChange, error) {
			announced++
			if !strings.HasPrefix(key, "a3.") || p.Instance != "" || p.Application != "fixture" || p.LeaseMs != 30000 {
				t.Fatalf("announcement %+v", p)
			}
			return wire.ApplicationChange{Outcome: wire.ApplicationOutcomeApplied, Instance: "service-issued-fixture"}, nil
		},
		withdraw: func(ctx context.Context, app, instance string) error {
			withdrawn++
			if app != "fixture" || instance != "service-issued-fixture" {
				t.Fatal("wrong native instance withdrawn")
			}
			return nil
		},
	}
	out := &output{}
	err := servePresence(context.Background(), calls, nil, lib, "fixture", "0", nil, io.NopCloser(strings.NewReader("{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"tools/list\"}\n")), out)
	if err != nil {
		t.Fatal(err)
	}
	if announced != 1 || withdrawn != 1 || out.Len() == 0 {
		t.Fatal("native lifetime incomplete")
	}
}

func TestUncertainOrRefusedAnnouncementDoesNotCreateHost(t *testing.T) {
	for _, uncertain := range []bool{false, true} {
		count := 0
		sentinel := errors.New("lost initial reply")
		calls := presenceCalls{announce: func(context.Context, string, wire.ApplicationPresence) (wire.ApplicationChange, error) {
			count++
			if uncertain {
				return wire.ApplicationChange{}, sentinel
			}
			return wire.ApplicationChange{Outcome: wire.ApplicationOutcomeForbidden, Reason: "proof"}, nil
		}, withdraw: func(context.Context, string, string) error { t.Fatal("unadmitted instance withdrawn"); return nil }}
		out := &output{}
		err := servePresence(context.Background(), calls, nil, "never-loaded-relative.dll", "fixture", "0", nil, io.NopCloser(strings.NewReader("")), out)
		if err == nil || count != 1 || out.Len() != 0 {
			t.Fatal("announcement refusal was bypassed or replayed")
		}
		if uncertain && !errors.Is(err, sentinel) {
			t.Fatal("uncertainty hidden")
		}
	}
}

func TestRenewalRequiresCurrentServiceInstance(t *testing.T) {
	for _, current := range []wire.ApplicationChange{{Outcome: wire.ApplicationOutcomeApplied, Instance: "kept"}, {Outcome: wire.ApplicationOutcomeApplied, Instance: "replacement"}, {Outcome: wire.ApplicationOutcomeForbidden, Reason: "proof"}} {
		calls := presenceCalls{announce: func(ctx context.Context, key string, p wire.ApplicationPresence) (wire.ApplicationChange, error) {
			if p.Instance != "kept" || p.Application != "fixture" || p.LeaseMs != 30000 || !strings.HasPrefix(key, "a3.") {
				t.Fatal("renewal lost its owner binding")
			}
			return current, nil
		}}
		err := renewPresence(context.Background(), calls, "fixture", "kept")
		if (err == nil) != (current.Outcome == wire.ApplicationOutcomeApplied && current.Instance == "kept") {
			t.Fatal("stale/refused renewal accepted")
		}
	}
}

func TestOwnedPresenceReopensHoldWithoutReplacingCore(t *testing.T) {
	lib := library(t)
	const instance = "kept-instance"
	applied := wire.ApplicationChange{Outcome: wire.ApplicationOutcomeApplied, Instance: instance}
	stale := wire.ApplicationChange{Outcome: wire.ApplicationOutcomeStale}
	forbidden := wire.ApplicationChange{Outcome: wire.ApplicationOutcomeForbidden, Reason: "rights"}
	for _, tc := range []struct {
		name     string
		hold     wire.ApplicationChange
		holdErr  error
		announce wire.ApplicationChange
		want     []string
	}{
		{name: "session retirement", holdErr: net.ErrClosed, announce: applied, want: []string{"resolve", "announce", "reopen"}},
		{name: "stale Hold", hold: stale, announce: applied, want: []string{"resolve", "announce", "reopen"}},
		{name: "instance gone", holdErr: io.EOF, announce: stale, want: []string{"resolve", "announce"}},
		{name: "replacement", holdErr: io.EOF, announce: wire.ApplicationChange{Outcome: wire.ApplicationOutcomeApplied, Instance: "different"}, want: []string{"resolve", "announce"}},
		{name: "Announce rights refused", holdErr: io.EOF, announce: forbidden, want: []string{"resolve", "announce"}},
		{name: "Hold rights refused", hold: forbidden},
		{name: "proof refusal with closing error", holdErr: errors.Join(listen.ErrCallerProofUnmet, net.ErrClosed)},
		{name: "deadline with closing error", holdErr: errors.Join(context.DeadlineExceeded, net.ErrClosed)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			if deadline, ok := t.Deadline(); ok {
				bounded, cancel := context.WithDeadline(ctx, deadline)
				defer cancel()
				ctx = bounded
			}
			input, writer := io.Pipe()
			defer writer.Close()
			out := &output{}
			var events []string
			var initialKey string
			var lifetime context.Context
			var declarations, withdrawals int
			var freshWithdrawal bool
			checkInstance := func(p wire.ApplicationPresence) {
				if p.Application != "fixture" || p.Instance != instance || p.LeaseMs != 30000 || len(p.Interfaces) != 0 || len(p.Contexts) != 0 {
					t.Errorf("invalid same-instance presence %+v", p)
				}
			}
			withdraw := func(_ context.Context, app, id string) error {
				withdrawals++
				if app != "fixture" || id != instance {
					t.Errorf("withdrew %s %s", app, id)
				}
				return nil
			}
			calls := presenceCalls{
				announce: func(_ context.Context, key string, presence wire.ApplicationPresence) (wire.ApplicationChange, error) {
					if initialKey != "" || !strings.HasPrefix(key, "a3.") || presence.Instance != "" {
						t.Error("initial binding was repeated")
						return stale, nil
					}
					initialKey = key
					return applied, nil
				},
				hold: func(ctx context.Context, presence wire.ApplicationPresence) (time.Time, wire.ApplicationChange, error) {
					checkInstance(presence)
					lifetime = ctx
					return time.Time{}, tc.hold, tc.holdErr
				},
				withdraw: withdraw,
			}
			resolve := func(readmit context.Context) (presenceCalls, error) {
				events = append(events, "resolve")
				if _, ok := readmit.Deadline(); !ok || readmit == lifetime {
					t.Error("readmission lacked its scoped announcement deadline")
				}
				return presenceCalls{
					announce: func(ctx context.Context, key string, presence wire.ApplicationPresence) (wire.ApplicationChange, error) {
						events = append(events, "announce")
						checkInstance(presence)
						if ctx != readmit || !strings.HasPrefix(key, "a3.") || key == initialKey {
							t.Errorf("readmission did not use a fresh scoped key %q", key)
						}
						return tc.announce, nil
					},
					hold: func(ctx context.Context, presence wire.ApplicationPresence) (time.Time, wire.ApplicationChange, error) {
						events = append(events, "reopen")
						checkInstance(presence)
						if ctx != lifetime || readmit.Err() == nil {
							t.Error("reopened Hold did not use the Core lifetime")
						}
						_, err := io.WriteString(writer, "{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"tools/list\"}\n")
						if err != nil {
							t.Errorf("reopened Core could not receive a frame: %v", err)
						}
						_ = writer.Close()
						<-ctx.Done()
						return time.Time{}, wire.ApplicationChange{}, ctx.Err()
					},
					withdraw: func(ctx context.Context, app, id string) error {
						freshWithdrawal = true
						return withdraw(ctx, app, id)
					},
				}, nil
			}
			err := servePresence(ctx, calls, resolve, lib, "fixture", "0", func(*Registry) error {
				declarations++
				return nil
			}, input, out)
			wantCore := tc.announce.Outcome == wire.ApplicationOutcomeApplied && tc.announce.Instance == instance
			if !reflect.DeepEqual(events, tc.want) || declarations != 1 || withdrawals != 1 || freshWithdrawal != wantCore || !out.closed {
				t.Fatalf("events %v, want %v. Declarations %d, withdrawals %d, fresh binding %v, stream closed %v", events, tc.want, declarations, withdrawals, freshWithdrawal, out.closed)
			}
			if wantCore && (err != nil || !strings.Contains(out.String(), `"result"`)) {
				t.Fatalf("same Core did not answer after reopen: %v %q", err, out.String())
			}
			if !wantCore && (!errors.Is(err, context.Canceled) || out.Len() != 0) {
				t.Fatalf("refusal did not retire the Core: %v %q", err, out.String())
			}
		})
	}
}
