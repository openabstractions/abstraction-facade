package runtime_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	client "github.com/openabstractions/abstraction-facade/go/client"
	"github.com/openabstractions/abstraction-facade/go/grants"
	host "github.com/openabstractions/abstraction-facade/go/runtime"
	identity "github.com/openabstractions/abstraction-identity"
	"github.com/openabstractions/abstraction-identity/listen"

	logwire "github.com/openabstractions/abstraction-logging/go/abstraction/logging"
	logservice "github.com/openabstractions/abstraction-logging/go/service"
	logstore "github.com/openabstractions/abstraction-logging/go/service/store"
	rights "github.com/openabstractions/abstraction-rights/go"
	rwire "github.com/openabstractions/abstraction-rights/go/abstraction/rights/api"
	"github.com/openabstractions/abstraction-rights/go/service/enforce"
)

// LOG-P11 through the runtime's composition: the tiered store at its WARN
// default, the shipped rights catalogue and decision policy, and two native
// programs. An INFO record that stays in memory only is read back by its own
// program with no rule; another program is refused it; the person's viewer
// holding the whole-history rule reads every program's memory; a waiting read
// returns a record admitted during the wait.
func TestMemoryReadServesOwnAppAndRefusesOthers(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("current Program proof limitation")
	}
	root := t.TempDir()
	other := filepath.Join(root, "ring-reader.exe")
	if out, err := exec.Command("go", "build", "-buildvcs=false", "-o", other, "./testdata/ringreader").CombinedOutput(); err != nil {
		t.Fatalf("build the second application: %v: %s", err, out)
	}
	catalog, err := grants.SelectorPermissionDefinitions(grants.SelectorServices{ApplicationLogs: true})
	if err != nil {
		t.Fatal(err)
	}
	policy, err := rights.LoadDecisionPolicyWithDefinitions(filepath.Join(root, "rights.json"), []string{host.LogHistoryAction}, catalog)
	if err != nil {
		t.Fatal(err)
	}
	sink, err := logstore.OpenTieredFileSink(filepath.Join(root, "logging", "records.jsonl"), logstore.ResolvedLogsRetention{}, logstore.TierPolicy{
		BatchInterval: time.Hour, Report: func(err error) { t.Errorf("store: %v", err) },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer sink.Close()
	captured := make(chan rwire.Subject, 64)
	p := host.ApplicationHistoryPolicyFromRights(policy)
	legacy := host.HistoryPolicyFromRights(policy)
	image, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	id := fmt.Sprintf("%d-%d", os.Getpid(), time.Now().UnixNano()%100000)
	options := host.Options{Endpoint: listen.Endpoint("lm-r-" + id), LogEndpoint: listen.Endpoint("lm-l-" + id), ConfigEndpoint: listen.Endpoint("lm-c-" + id), Sink: sink,
		LogHistoryPolicy: host.HistoryPolicyFromRights(policy),
		LogApplicationHistoryPolicy: logservice.ApplicationHistoryPolicy{Fits: p.Fits, Check: func(ctx context.Context, peer *identity.Peer, q logservice.ApplicationHistoryQuery) ([]bool, error) {
			if subject, e := enforce.SubjectFromPeer(peer); e == nil {
				select {
				case captured <- subject:
				default:
				}
			}
			return p.Check(ctx, peer, q)
		},
			// The composition names the person's log viewer; this test program
			// stands in for the Panel, which also holds the whole-history rule.
			Person: func(ctx context.Context, peer *identity.Peer) error {
				subject, err := enforce.SubjectFromPeer(peer)
				if err != nil || !identity.SameSubjectProgram(subject.Program, image) {
					return errors.New("not the person's viewer")
				}
				return legacy(ctx, peer)
			}},
	}
	h, err := host.Listen(options)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- h.Serve(ctx) }()
	defer func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(5 * time.Second):
			t.Error("runtime did not stop")
		}
	}()
	machine := client.New(options.Endpoint)
	log, err := machine.ResolveLoggingSink(ctx, client.Requirements{})
	if err != nil {
		t.Fatal(err)
	}
	reader, err := machine.ResolveLoggingReaderV2(ctx, client.Requirements{})
	if err != nil {
		t.Fatal(err)
	}
	self := logwire.ApplicationLogTarget{Selection: logwire.ApplicationLogSelectionOneApp, Program: identity.NormalizeSubjectProgram(image)}
	all := logwire.ApplicationLogTarget{Selection: logwire.ApplicationLogSelectionAllApps}

	// 1. Its own INFO record, held in memory only, read back with no rule.
	if err := log.WithContext(ctx).Write(logRecord(int64(logstore.LevelInfo), "held in memory", map[string]string{"marker": "own-" + id})); err != nil {
		t.Fatal(err)
	}
	findMarker := func(target logwire.ApplicationLogTarget, cursor, marker string, wait int64) (logwire.ApplicationMemoryPage, bool) {
		t.Helper()
		for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); {
			page, err := reader.WithContext(ctx).ReadMemory(target, cursor, 64, 65536, false, wait)
			if err != nil || page.Outcome != logwire.HistoryPageOutcomePage {
				t.Fatalf("memory read: %+v %v", page.Outcome, err)
			}
			for _, record := range page.Records {
				if record.Attrs["marker"] == marker {
					return page, true
				}
			}
			cursor = page.Next
			if page.AtEnd && wait == 0 {
				time.Sleep(10 * time.Millisecond)
			}
		}
		return logwire.ApplicationMemoryPage{}, false
	}
	if _, ok := findMarker(self, "", "own-"+id, 0); !ok {
		t.Fatal("own INFO record was not readable from memory")
	}
	sink.Flush()
	scan, err := sink.ScanApplicationHistory("")
	if err != nil || scan.Outcome != logwire.PageOutcomePage {
		t.Fatalf("scan: %+v %v", scan.Outcome, err)
	}
	for _, row := range scan.Rows {
		if row.Record.Attrs["marker"] == "own-"+id {
			t.Fatal("the INFO record reached the disk at the WARN default")
		}
	}

	// 2. Another program reads its own ring and is refused this one's and
	// every program's.
	out, err := exec.CommandContext(ctx, other, options.Endpoint, self.Program, "other-"+id).CombinedOutput()
	if err != nil {
		t.Fatalf("second app: %v\n%s", err, out)
	}
	lines := strings.Fields(strings.ReplaceAll(string(out), "\r", ""))
	if want := []string{"own=found", "other=not_permitted", "records=0", "all=not_permitted", "records=0"}; strings.Join(lines, " ") != strings.Join(want, " ") {
		t.Fatalf("second app saw %q, want %q", lines, want)
	}

	// 3. The person's viewer with its whole-history rule (the Panel's
	// installation rule) reads every program's memory; without the rule the
	// same read is refused, and the other program was refused above.
	page, err := reader.WithContext(ctx).ReadMemory(all, "", 64, 65536, true, 0)
	if err != nil || page.Outcome != logwire.HistoryPageOutcomeNotPermitted {
		t.Fatalf("ungranted all-app memory read: %+v %v", page.Outcome, err)
	}
	var subject rwire.Subject
	for !identity.SameSubjectProgram(subject.Program, self.Program) {
		select {
		case subject = <-captured:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	if err := policy.Set(subject, host.LogHistoryAction, host.LogHistoryResource, true); err != nil {
		t.Fatal(err)
	}
	if _, ok := findMarker(all, "", "other-"+id, 0); !ok {
		t.Fatal("the whole-history reader did not see the other program's memory")
	}

	// 4. A read waiting at the end returns a record admitted during the wait.
	end, err := reader.WithContext(ctx).ReadMemory(self, "end", 64, 65536, false, 0)
	if err != nil || end.Outcome != logwire.HistoryPageOutcomePage || len(end.Records) != 0 || !end.AtEnd {
		t.Fatalf("end: %+v %v", end, err)
	}
	go func() {
		time.Sleep(100 * time.Millisecond)
		_ = log.WithContext(ctx).Write(logRecord(int64(logstore.LevelDebug), "late", map[string]string{"marker": "late-" + id}))
	}()
	started := time.Now()
	page, err = reader.WithContext(ctx).ReadMemory(self, end.Next, 64, 65536, false, 10000)
	if err != nil || page.Outcome != logwire.HistoryPageOutcomePage || len(page.Records) != 1 || page.Records[0].Attrs["marker"] != "late-"+id || time.Since(started) > 5*time.Second {
		t.Fatalf("waiting read: %+v %v after %v", page, err, time.Since(started))
	}
	// A memory cursor is refused by the disk read, and the reverse.
	if disk, err := reader.WithContext(ctx).Read(self, page.Next, 8, 65536); err != nil || disk.Outcome != logwire.HistoryPageOutcomeGap {
		t.Fatalf("disk read accepted a memory cursor: %+v %v", disk.Outcome, err)
	}
}
