// Command tierwriter is the second application of the logging flood test
// (log_tiers_test.go): it resolves the logging sink at a runtime endpoint and
// writes three warnings.
//
//	tierwriter ENDPOINT MESSAGE
package main

import (
	"context"
	"fmt"
	logwire "github.com/openabstractions/abstraction-logging/go/abstraction/logging"
	"os"
	"time"

	client "github.com/openabstractions/abstraction-facade/go/client"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: tierwriter ENDPOINT MESSAGE")
		os.Exit(2)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	log, err := client.New(os.Args[1]).ResolveLoggingSink(ctx, client.Requirements{})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	for i := 0; i < 3; i++ {
		// Letters, not digits: digit runs are masked when repeats collapse.
		if err := log.WithContext(ctx).Write(logRecord(4, fmt.Sprintf("%s %c", os.Args[2], 'a'+i), nil)); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
}

// logRecord is one record as a writer sends it to sink@1, with the writer's
// unverified self claim.
func logRecord(level int64, msg string, attrs map[string]string) logwire.Record {
	return logwire.Record{Schema: 1, Time: logwire.FormatTimestamp(time.Now()), Level: level, Msg: msg, Attrs: attrs,
		Identity: []logwire.Attestation{{By: "self", UID: -1, GID: -1, PID: -1}}}
}
