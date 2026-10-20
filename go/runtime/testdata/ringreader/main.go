// Command ringreader is the second application of the memory read test
// (log_memory_read_test.go). It writes one INFO record, reads it back from its
// own memory ring, then tries another program's ring and every program's.
//
//	ringreader ENDPOINT OTHER_PROGRAM MARKER
//
// It prints own=found|missing, other=<outcome> and all=<outcome>.
package main

import (
	"context"
	"fmt"
	"os"
	"time"

	client "github.com/openabstractions/abstraction-facade/go/client"
	identity "github.com/openabstractions/abstraction-identity"
	logwire "github.com/openabstractions/abstraction-logging/go/abstraction/logging"
)

func main() {
	if len(os.Args) != 4 {
		fmt.Fprintln(os.Stderr, "usage: ringreader ENDPOINT OTHER_PROGRAM MARKER")
		os.Exit(2)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	machine := client.New(os.Args[1])
	log, err := machine.ResolveLoggingSink(ctx, client.Requirements{})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	reader, err := machine.ResolveLoggingReaderV2(ctx, client.Requirements{})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	self, err := os.Executable()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	own := logwire.ApplicationLogTarget{Selection: logwire.ApplicationLogSelectionOneApp, Program: identity.NormalizeSubjectProgram(self)}
	baseline, err := reader.WithContext(ctx).ReadMemory(own, "end", 64, 65536, false, 0)
	if err != nil || baseline.Outcome != logwire.HistoryPageOutcomePage {
		fmt.Fprintln(os.Stderr, "own baseline:", baseline.Outcome, err)
		os.Exit(1)
	}
	if err := log.WithContext(ctx).Write(logRecord(0, os.Args[3], map[string]string{"marker": os.Args[3]})); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	found := "missing"
	cursor := baseline.Next
	for found == "missing" && ctx.Err() == nil {
		page, err := reader.WithContext(ctx).ReadMemory(own, cursor, 64, 65536, false, 5000)
		if err != nil || page.Outcome != logwire.HistoryPageOutcomePage {
			fmt.Fprintln(os.Stderr, "own read:", page.Outcome, err)
			os.Exit(1)
		}
		for _, record := range page.Records {
			if record.Attrs["marker"] == os.Args[3] {
				found = "found"
			}
		}
		cursor = page.Next
	}
	fmt.Println("own=" + found)
	for _, item := range []struct {
		name   string
		target logwire.ApplicationLogTarget
	}{
		{"other", logwire.ApplicationLogTarget{Selection: logwire.ApplicationLogSelectionOneApp, Program: os.Args[2]}},
		{"all", logwire.ApplicationLogTarget{Selection: logwire.ApplicationLogSelectionAllApps}},
	} {
		page, err := reader.WithContext(ctx).ReadMemory(item.target, "", 64, 65536, false, 0)
		if err != nil {
			fmt.Fprintln(os.Stderr, item.name, err)
			os.Exit(1)
		}
		fmt.Printf("%s=%s records=%d\n", item.name, page.Outcome, len(page.Records))
	}
}

// logRecord is one record as a writer sends it to sink@1, with the writer's
// unverified self claim.
func logRecord(level int64, msg string, attrs map[string]string) logwire.Record {
	return logwire.Record{Schema: 1, Time: logwire.FormatTimestamp(time.Now()), Level: level, Msg: msg, Attrs: attrs,
		Identity: []logwire.Attestation{{By: "self", UID: -1, GID: -1, PID: -1}}}
}
