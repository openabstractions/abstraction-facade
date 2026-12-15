package runtime_test

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	client "github.com/openabstractions/abstraction-facade/go/client"
	host "github.com/openabstractions/abstraction-facade/go/runtime"
	identity "github.com/openabstractions/abstraction-identity"
	"github.com/openabstractions/abstraction-identity/listen"

	logwire "github.com/openabstractions/abstraction-logging/go/abstraction/logging"
	logstore "github.com/openabstractions/abstraction-logging/go/service/store"
)

type tierTestClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *tierTestClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.now }
func (c *tierTestClock) Add(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

// The L1 acceptance flood (designs/0.9.0/logging.md §4), scaled for CI: one
// application writes an INFO flood, a repeated ERROR flood and a unique ERROR
// flood through the resolved logging client into a running runtime, while a
// second program writes warnings before and after. Bytes are what the store
// reports writing and what its folder holds.
func TestTieredLoggingAbsorbsFloodsAndKeepsOtherAppsHistory(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("current Program proof limitation")
	}
	root := t.TempDir()
	// The second application is its own program, built from testdata.
	second := filepath.Join(root, "second-app.exe")
	if out, err := exec.Command("go", "build", "-buildvcs=false", "-o", second, "./testdata/tierwriter").CombinedOutput(); err != nil {
		t.Fatalf("build the second application: %v: %s", err, out)
	}
	for _, key := range []string{"HOME", "APPDATA", "XDG_CONFIG_HOME", "ProgramData"} {
		t.Setenv(key, root)
	}
	const budget = 96 << 10
	clock := &tierTestClock{now: time.Date(2026, 11, 23, 9, 0, 0, 0, time.UTC)}
	maxUse := int64(64 << 20)
	path := filepath.Join(root, "logging", "records.jsonl")
	sink, err := logstore.OpenTieredFileSink(path, logstore.ResolvedLogsRetention{MaxUse: &maxUse}, logstore.TierPolicy{
		Now: clock.Now, BatchInterval: time.Hour, Rate: 50, Burst: 100, ApplicationDailyBudget: budget,
		Report: func(err error) { t.Errorf("store: %v", err) },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer sink.Close()
	id := fmt.Sprintf("%d-%d", os.Getpid(), time.Now().UnixNano()%100000)
	options := host.Options{Endpoint: listen.Endpoint("lt-r-" + id), LogEndpoint: listen.Endpoint("lt-l-" + id), ConfigEndpoint: listen.Endpoint("lt-c-" + id), Sink: sink}
	h, err := host.Listen(options)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := testContext(t)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- h.Serve(ctx) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	machine := client.New(options.Endpoint)
	log, err := machine.ResolveLoggingSink(ctx, client.Requirements{})
	if err != nil {
		t.Fatal(err)
	}
	reader, err := machine.ResolveLoggingReader(ctx, client.Requirements{})
	if err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	secondApp := func(message string) {
		t.Helper()
		if out, err := exec.CommandContext(ctx, second, options.Endpoint, message).CombinedOutput(); err != nil {
			t.Fatalf("second app: %v\n%s", err, out)
		}
	}
	programOf := func(image string) string {
		for program := range sink.TierStats().Applications {
			if identity.SameSubjectProgram(program, image) {
				return program
			}
		}
		return ""
	}
	waitAdmitted := func(image string, n int64) {
		t.Helper()
		for {
			if program := programOf(image); program != "" && sink.TierStats().Applications[program].Admitted >= n {
				return
			}
			if ctx.Err() != nil {
				t.Fatalf("records from %s did not arrive: %+v", image, sink.TierStats())
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	// flood writes n records, message(i) at level, from several writers at
	// once. Each record is one call, and on a loaded computer each call
	// waits for its turn; the order within a flood is not what the test
	// checks.
	const writers = 8
	flood := func(n int, level logstore.Level, message func(int) string) {
		t.Helper()
		var next atomic.Int64
		var failed atomic.Pointer[error]
		var wg sync.WaitGroup
		for range writers {
			wg.Go(func() {
				for i := int(next.Add(1)) - 1; i < n && failed.Load() == nil; i = int(next.Add(1)) - 1 {
					if err := log.WithContext(ctx).Write(logRecord(int64(level), message(i), map[string]string{"flood": "yes"})); err != nil {
						failed.CompareAndSwap(nil, &err)
					}
				}
			})
		}
		wg.Wait()
		if err := failed.Load(); err != nil {
			t.Fatal(*err)
		}
	}

	secondApp("before the flood")
	waitAdmitted(second, 3)
	var sent int64
	// 1. An INFO flood stays in memory.
	flood(2000, logstore.LevelInfo, func(i int) string { return fmt.Sprintf("progress %d of the batch", i) })
	sent += 2000
	waitAdmitted(self, sent)
	sink.Flush()
	clock.Add(time.Minute)
	// 2. A repeated ERROR collapses into one counted record.
	flood(2000, logstore.LevelError, func(i int) string { return fmt.Sprintf("connection %d refused", 40000+i) })
	sent += 2000
	waitAdmitted(self, sent)
	clock.Add(11 * time.Second)
	sink.Flush()
	// 3. A unique ERROR flood meets the rate limit, then the daily budget. A
	// pending row reserves its estimated size, program paths included, and the
	// flood runs until the budget holds a whole chunk in memory.
	for chunk := 0; ; chunk++ {
		if chunk == 300 {
			t.Fatalf("the daily budget never held the flood: %+v", sink.TierStats().Applications[programOf(self)])
		}
		held := sink.TierStats().Applications[programOf(self)].MemoryOnly
		flood(100, logstore.LevelError, func(i int) string { return "failure " + letters(chunk*100+i) })
		sent += 100
		waitAdmitted(self, sent)
		clock.Add(time.Second)
		sink.Flush()
		if sink.TierStats().Applications[programOf(self)].MemoryOnly-held == 100 {
			break
		}
	}
	secondApp("after the flood")
	waitAdmitted(second, 6)
	clock.Add(time.Hour)
	sink.Flush()

	stats := sink.TierStats()
	flooder := stats.Applications[programOf(self)]
	if flooder.WrittenToday > budget+4096 {
		t.Fatalf("flooding app wrote %d bytes, budget %d", flooder.WrittenToday, budget)
	}
	if flooder.MemoryOnly < 2000+1000 || flooder.Collapsed != 1999 {
		t.Fatalf("flooding app: %+v", flooder)
	}
	var onDisk int64
	filepath.WalkDir(path+".history", func(_ string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() && entry.Name() != "writer.lock" {
			info, _ := entry.Info()
			onDisk += info.Size()
		}
		return nil
	})
	if onDisk == 0 || onDisk > stats.Written || stats.Written > budget+32<<10 {
		t.Fatalf("store wrote %d, folder holds %d", stats.Written, onDisk)
	}

	// Everything else is read back through the resolved reader.
	var collapsed, limited, budgetNotice bool
	secondRows := map[string]bool{}
	cursor := ""
	for {
		page, err := reader.WithContext(ctx).Read(cursor, 256, 65536)
		if err != nil || page.Outcome != logwire.PageOutcomePage {
			t.Fatalf("read: %+v %v", page.Outcome, err)
		}
		for _, record := range page.Records {
			switch {
			case strings.HasPrefix(record.Msg, "progress"):
				t.Fatalf("INFO reached the disk: %+v", record)
			case strings.HasPrefix(record.Msg, "before the flood"), strings.HasPrefix(record.Msg, "after the flood"):
				secondRows[record.Msg] = true
			case record.Attrs[logstore.AttrRepeatCount] == "1999" && strings.HasPrefix(record.Msg, "connection"):
				collapsed = true
			case record.Attrs[logstore.AttrLimitedDropped] != "":
				limited = limited || strings.Contains(record.Attrs[logstore.AttrLimitedReason], "rate")
				budgetNotice = budgetNotice || strings.Contains(record.Attrs[logstore.AttrLimitedReason], "daily_budget")
			}
		}
		if page.AtEnd {
			break
		}
		cursor = page.Next
	}
	if len(secondRows) != 6 {
		t.Fatalf("second app's history: %v", secondRows)
	}
	if !collapsed || !limited || !budgetNotice {
		t.Fatalf("collapsed %v, rate notice %v, budget notice %v; %+v", collapsed, limited, budgetNotice, flooder)
	}
}

func letters(n int) string {
	var b strings.Builder
	for n++; n > 0; n /= 26 {
		b.WriteByte(byte('a' + n%26))
	}
	return b.String() + " while " + strings.Repeat(b.String(), 4)
}
