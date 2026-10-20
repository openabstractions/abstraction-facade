package runtime_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/openabstractions/abstraction-facade/go/client"
	"github.com/openabstractions/abstraction-facade/go/grants"
	host "github.com/openabstractions/abstraction-facade/go/runtime"
	identity "github.com/openabstractions/abstraction-identity"
	"github.com/openabstractions/abstraction-identity/listen"

	logwire "github.com/openabstractions/abstraction-logging/go/abstraction/logging"
	logservice "github.com/openabstractions/abstraction-logging/go/service"
	logstore "github.com/openabstractions/abstraction-logging/go/service/store"
	rights "github.com/openabstractions/abstraction-rights/go"
	rwire "github.com/openabstractions/abstraction-rights/go/abstraction/rights/api"
	rightsservice "github.com/openabstractions/abstraction-rights/go/authorization"
	rightsclient "github.com/openabstractions/abstraction-rights/go/client"
	"github.com/openabstractions/abstraction-rights/go/service/enforce"
)

// ipcRights decides through the IPC decision services: Require with
// enforce.Require over authorization@1, and the selector checks over the
// generated authorization@2 client.
type ipcRights struct {
	c *rightsclient.Client
	s *rwire.SelectorAuthorizationClient
}

func (d ipcRights) Require(ctx context.Context, peer *identity.Peer, action, resource string) error {
	return enforce.Require(ctx, d.c, peer, action, resource)
}

func (d ipcRights) CheckBatchForContext(ctx context.Context, subject rwire.Subject, request rwire.CheckBatchRequest) (rwire.BatchDecision, error) {
	return d.s.WithContext(ctx).CheckBatchFor(subject, request)
}

func (d ipcRights) CheckLegacyOperationForContext(ctx context.Context, subject rwire.Subject, request rwire.LegacyOperationRequest) (rwire.Decision, error) {
	return d.s.WithContext(ctx).CheckLegacyOperationFor(subject, request)
}

func applicationServiceCode(err error) string {
	var service *logwire.ServiceError
	if errors.As(err, &service) {
		return string(service.Code)
	}
	return fmt.Sprint(err)
}

// Use the production owner catalog for both receiving paths. A separately
// constructed test equivalence table could conceal a composition bypass.
func TestApplicationLogSharedRightsBlocksAndLegacyBoundary(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("native XPC runtime candidate supplies Program proof on macOS")
	}
	for _, mode := range []string{"in-process", "ipc"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			catalog, err := grants.SelectorPermissionDefinitions(grants.SelectorServices{ApplicationLogs: true})
			if err != nil {
				t.Fatal(err)
			}
			policy, err := rights.LoadDecisionPolicyWithDefinitions(filepath.Join(t.TempDir(), "rights.json"), []string{host.LogHistoryAction}, catalog)
			if err != nil {
				t.Fatal(err)
			}
			name := fmt.Sprintf("app-shared-rights-%d-%d", os.Getpid(), time.Now().UnixNano())
			o := host.Options{Endpoint: listen.Endpoint(name + "-runtime"), LogEndpoint: listen.Endpoint(name + "-log"), ConfigEndpoint: listen.Endpoint(name + "-config")}
			var decider host.Decider = policy
			key := rwire.PermissionKey{Action: logstore.ApplicationLogReadAction, ResourceProfile: logstore.ApplicationLogResourceProfile}
			if mode == "ipc" {
				endpoint := o.LogEndpoint + "-rights"
				h, e := rightsservice.Listen(endpoint, policy, func(_ context.Context, peer *identity.Peer, action, resource string) bool {
					process, e := peer.Process.AtLeast(listen.Program.Process)
					return e == nil && process.PID == os.Getpid() && action == host.LogHistoryAction && resource == host.LogHistoryResource
				})
				if e != nil {
					t.Fatal(e)
				}
				if e = h.EnableSelectorEnforcer(func(_ context.Context, peer *identity.Peer, selection rwire.PermissionSelection) bool {
					process, e := peer.Process.AtLeast(listen.Program.Process)
					return e == nil && process.PID == os.Getpid() && selection.Permission == key && catalog.ValidStoredSelection(selection)
				}); e != nil {
					t.Fatal(e)
				}
				done := make(chan error, 1)
				go func() { done <- h.Serve(ctx) }()
				t.Cleanup(func() {
					h.Close()
					select {
					case err := <-done:
						if err != nil {
							t.Error(err)
						}
					case <-time.After(3 * time.Second):
						t.Error("typed Rights host did not drain")
					}
				})
				decider = ipcRights{rightsclient.NewWithTransport(listen.FrameClient{Endpoint: endpoint}), rwire.NewSelectorAuthorizationClient(listen.FrameClient{Endpoint: endpoint})}
			}
			out, err := logstore.OpenRetainedFileSink(filepath.Join(t.TempDir(), "rows"), logstore.LogsRetention{MaxUse: 1 << 20})
			if err != nil {
				t.Fatal(err)
			}
			defer out.Close()
			o.Sink = out
			account, err := user.Current()
			if err != nil {
				t.Fatal(err)
			}
			programs := []string{filepath.Join(t.TempDir(), "a"), filepath.Join(t.TempDir(), "b")}
			for i, program := range programs {
				if err := os.WriteFile(program, []byte{byte(i)}, 0600); err != nil {
					t.Fatal(err)
				}
				r := logstore.Record{Schema: 1, Time: logstore.Timestamp{Time: time.Now().UTC()}, Msg: filepath.Base(program)}
				if err := out.WriteAttributed(r, logstore.Emitter{Version: 1, Account: account.Uid, Program: program, Key: identity.ProgramKey(program)}); err != nil {
					t.Fatal(err)
				}
			}
			captured := make(chan rwire.Subject, 8)
			p := host.ApplicationHistoryPolicyFromRights(decider)
			o.LogApplicationHistoryPolicy = logservice.ApplicationHistoryPolicy{Fits: p.Fits, Check: func(ctx context.Context, peer *identity.Peer, query logservice.ApplicationHistoryQuery) ([]bool, error) {
				if subject, e := enforce.SubjectFromPeer(peer); e == nil {
					select {
					case captured <- subject:
					default:
					}
				}
				return p.Check(ctx, peer, query)
			}}
			o.LogHistoryPolicy = host.HistoryPolicyFromRights(decider)
			service, err := host.Listen(o)
			if err != nil {
				t.Fatal(err)
			}
			run, stop := context.WithCancel(ctx)
			done := make(chan error, 1)
			go func() { done <- service.Serve(run) }()
			defer func() {
				stop()
				service.Close()
				select {
				case err := <-done:
					if err != nil {
						t.Error(err)
					}
				case <-time.After(3 * time.Second):
					t.Error("application facade did not drain")
				}
			}()
			machine := client.New(o.Endpoint)
			reader, err := machine.ResolveLoggingReaderV2(ctx, client.Requirements{})
			if err != nil {
				t.Fatal(err)
			}
			legacy, err := machine.ResolveLoggingReader(ctx, client.Requirements{})
			if err != nil {
				t.Fatal(err)
			}
			all := logwire.ApplicationLogTarget{Selection: logwire.ApplicationLogSelectionAllApps}
			read := func(target logwire.ApplicationLogTarget) (logwire.ApplicationLogPage, error) {
				return reader.WithContext(ctx).Read(target, "", 8, 65536)
			}
			if page, err := read(all); err != nil || page.Outcome != logwire.HistoryPageOutcomeNotPermitted || len(page.Records) != 0 || page.Next != "" {
				t.Fatalf("ungranted typed read: %+v %v", page, err)
			}
			var subject rwire.Subject
			select {
			case subject = <-captured:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			if err := policy.Set(subject, host.LogHistoryAction, host.LogHistoryResource, true); err != nil {
				t.Fatal(err)
			}
			if _, err := legacy.WithContext(ctx).Read("", 8, 65536); err != nil {
				t.Fatal("legacy permit", err)
			}
			if page, err := read(all); err != nil || page.Outcome != logwire.HistoryPageOutcomeNotPermitted || len(page.Records) != 0 || page.Next != "" {
				t.Fatalf("legacy permit migrated to typed authority: %+v %v", page, err)
			}
			edit := func(selection rwire.PermissionSelection, permit bool) {
				t.Helper()
				revision, _, e := policy.SelectorSnapshotContext(ctx)
				if e != nil {
					t.Fatal(e)
				}
				result, e := policy.SetSelectorRuleContext(ctx, revision, rwire.SelectorRule{Subject: subject, Selection: selection, Permit: permit}, rights.RuleEdit{By: subject, Why: "receiving regression"}, func() error { return nil })
				if e != nil || result.Outcome != rwire.PolicyEditOutcomeApplied {
					t.Fatalf("selector edit: %+v %v", result, e)
				}
			}
			edit(rwire.PermissionSelection{Permission: key, Selector: rwire.ResourceSelector{Kind: rwire.ResourceSelectorKindAll}}, true)
			if err := policy.Set(subject, host.LogHistoryAction, host.LogSourceResource("windows/application"), false); err != nil {
				t.Fatal(err)
			}
			page, err := read(all)
			if err != nil || page.Outcome != logwire.HistoryPageOutcomePage || len(page.Records) != 2 || !page.AtEnd {
				t.Fatalf("exact native-source block entered app collection: %+v %v", page, err)
			}
			requested := logwire.EncodeApplicationLogResource(&logwire.ApplicationLogResource{Program: programs[1]})
			edit(rwire.PermissionSelection{Permission: key, Selector: rwire.ResourceSelector{Kind: rwire.ResourceSelectorKindOne, Target: requested}}, false)
			page, err = read(all)
			if err != nil || page.Outcome != logwire.HistoryPageOutcomePage || len(page.Records) != 1 || page.Records[0].Msg != "a" || !page.AtEnd {
				t.Fatalf("typed block did not filter all-app batch: %+v %v", page, err)
			}
			if page, err := read(logwire.ApplicationLogTarget{Selection: logwire.ApplicationLogSelectionOneApp, Program: programs[1]}); err != nil || page.Outcome != logwire.HistoryPageOutcomeNotPermitted || len(page.Records) != 0 || page.Next != "" {
				t.Fatalf("blocked selected application: %+v %v", page, err)
			}
			checkCompleteLogWithReplacedImage(t, reader.WithContext(ctx), out, account.Uid, programs[0], func(alias string) {
				requested := logwire.EncodeApplicationLogResource(&logwire.ApplicationLogResource{Program: alias})
				edit(rwire.PermissionSelection{Permission: key, Selector: rwire.ResourceSelector{Kind: rwire.ResourceSelectorKindOne, Target: requested}}, false)
			})
			if _, err := legacy.WithContext(ctx).Read("", 8, 65536); applicationServiceCode(err) != "forbidden" {
				t.Fatalf("coarse history escaped typed block: %v", err)
			}
			if err := policy.Set(subject, host.LogHistoryAction, host.LogHistoryResource, false); err != nil {
				t.Fatal(err)
			}
			if page, err := read(all); err != nil || page.Outcome != logwire.HistoryPageOutcomeNotPermitted || len(page.Records) != 0 || page.Next != "" {
				t.Fatalf("legacy explicit block escaped typed all selection: %+v %v", page, err)
			}
			if page, err := read(logwire.ApplicationLogTarget{Selection: logwire.ApplicationLogSelectionOneApp, Program: programs[0]}); err != nil || page.Outcome != logwire.HistoryPageOutcomeNotPermitted || len(page.Records) != 0 || page.Next != "" {
				t.Fatalf("legacy explicit block escaped typed concrete target: %+v %v", page, err)
			}
		})
	}
}

func checkCompleteLogWithReplacedImage(t *testing.T, reader *logwire.ApplicationHistoryReaderClient, sink *logstore.FileSink, account, program string, blockAlias func(string)) {
	t.Helper()
	alias := filepath.Join(filepath.Dir(program), "old-image-alias")
	if err := os.Link(program, alias); err != nil {
		t.Fatal(err)
	}
	oldKey := identity.ProgramKey(program)
	if aliasKey := identity.ProgramKey(alias); oldKey == "" || aliasKey != oldKey {
		t.Fatal("hard link did not retain the previous file identity")
	}
	if err := os.Remove(program); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(program, []byte("replacement"), 0600); err != nil {
		t.Fatal(err)
	}
	newKey := identity.ProgramKey(program)
	if newKey == "" || newKey == oldKey {
		t.Fatal("replacement did not change the captured file identity")
	}
	write := func(key, msg string) {
		t.Helper()
		row := logstore.Record{Schema: 1, Time: logstore.Timestamp{Time: time.Now().UTC()}, Msg: msg,
			Attrs: map[string]string{"public": "visible", "note.private": "private"}}
		if err := sink.WriteAttributed(row, logstore.Emitter{Version: 1, Account: account, Program: program, Key: key}); err != nil {
			t.Fatal(err)
		}
	}
	write(newKey, "replacement")
	write(oldKey, "buffered old image")
	target := logwire.ApplicationLogTarget{Selection: logwire.ApplicationLogSelectionOneApp, Program: program}
	first, err := reader.ReadComplete(target, "", 1, 65536)
	if err != nil || first.Outcome != logwire.CompleteLogOutcomePage || first.AtEnd || first.Next == "" || len(first.Records) != 1 || first.Records[0].Msg != "a" {
		t.Fatalf("first complete page: %+v %v", first, err)
	}
	end, err := reader.ReadComplete(target, first.Next, 8, 65536)
	if err != nil || end.Outcome != logwire.CompleteLogOutcomePage || !end.AtEnd || len(end.Records) != 2 ||
		end.Records[0].Msg != "replacement" || end.Records[1].Msg != "buffered old image" {
		t.Fatalf("complete end with no withheld rows: %+v %v", end, err)
	}
	for _, row := range end.Records {
		if _, leaked := row.Attrs["note.private"]; leaked || row.Attrs["public"] != "visible" {
			t.Fatalf("unexpected complete history projection: %+v", row.Attrs)
		}
	}
	blockAlias(alias)
	legacy, err := reader.Read(target, "", 8, 65536)
	if err != nil || legacy.Outcome != logwire.HistoryPageOutcomePage || !legacy.AtEnd || len(legacy.Records) != 1 || legacy.Records[0].Msg != "replacement" {
		t.Fatalf("Read no longer filters captured rows under the alias block: %+v %v", legacy, err)
	}
	for _, cursor := range []string{"", first.Next} {
		page, err := reader.ReadComplete(target, cursor, 8, 65536)
		if err != nil || page.Outcome != logwire.CompleteLogOutcomeIncomplete || len(page.Records) != 0 || page.AtEnd || page.Next != cursor {
			t.Fatalf("withheld rows failed to refuse the complete page: %+v %v", page, err)
		}
	}
	page, err := reader.ReadComplete(target, legacy.Next, 8, 65536)
	if err != nil || page.Outcome != logwire.CompleteLogOutcomeGap || len(page.Records) != 0 || page.AtEnd || page.Next != legacy.Next {
		t.Fatalf("legacy continuation certified an already-filtered prefix: %+v %v", page, err)
	}
}
