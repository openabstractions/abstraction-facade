//go:build oa_xpctest && darwin && cgo

package xpctest

import (
	"context"
	"flag"
	"fmt"
	"html"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// keptEnvironment is what the job inherits besides every OA_ variable. The
// plist holds only these, so the shell's other variables stay out of files.
var keptEnvironment = []string{
	"HOME", "PATH", "TMPDIR", "USER", "LOGNAME", "SHELL", "LANG",
	"GOROOT", "GOPATH", "GOCACHE", "GOFLAGS", "GOTOOLCHAIN", "GOPROXY",
	"GOTRACEBACK", "GORACE", "GODEBUG", "CGO_ENABLED",
}

// runJob starts this test binary as a launchd job and relays its output. ok is
// false when no job could start; the reason is written to stderr.
func runJob() (code int, ok bool) {
	if !flag.Parsed() {
		flag.Parse()
	}
	name := "xt" + strconv.Itoa(os.Getpid())
	dir, err := os.MkdirTemp("", "oa-xpctest-")
	if err != nil {
		return unavailable(err)
	}
	defer os.RemoveAll(dir)
	// gotest.py runs the binary through scripts/macos_sign_exec.sh, which
	// signs it with the hardened runtime and library validation that program
	// proof over XPC requires. The job runs that same signed binary.
	program, err := os.Executable()
	if err != nil {
		return unavailable(err)
	}
	outPath := filepath.Join(dir, "out.sock")
	out, err := net.Listen("unix", outPath)
	if err != nil {
		return unavailable(err)
	}
	defer out.Close()
	statusPath := filepath.Join(dir, "status")
	label, plist, err := writePlist(dir, name, program, outPath, statusPath)
	if err != nil {
		return unavailable(err)
	}
	domain, err := bootstrapJob(plist)
	if err != nil {
		return unavailable(err)
	}
	defer exec.Command("/bin/launchctl", "bootout", domain+"/"+label).Run()
	// An interrupted caller still removes its job.
	interrupted := make(chan os.Signal, 1)
	signal.Notify(interrupted, unix.SIGINT, unix.SIGTERM, unix.SIGHUP)
	defer signal.Stop(interrupted)
	go func() {
		if _, ok := <-interrupted; ok {
			exec.Command("/bin/launchctl", "bootout", domain+"/"+label).Run()
			os.RemoveAll(dir)
			os.Exit(2)
		}
	}()

	// The job's lifetime is the caller's: the test binary's own -test.timeout.
	if deadline, set := testDeadline(); set {
		out.(*net.UnixListener).SetDeadline(deadline)
	}
	conn, err := out.Accept()
	if err != nil {
		fmt.Fprintf(os.Stderr, "xpctest: launchd job %s did not start: %v\n", label, err)
		return 1, true
	}
	io.Copy(os.Stdout, conn)
	conn.Close()
	status, err := os.ReadFile(statusPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "xpctest: launchd job %s ended without a status\n", label)
		return 1, true
	}
	code, err = strconv.Atoi(string(status))
	if err != nil {
		return 1, true
	}
	return code, true
}

func unavailable(err error) (int, bool) {
	fmt.Fprintf(os.Stderr, "xpctest: no launchd job, running over AF_UNIX: %v\n", err)
	return 0, false
}

func writePlist(dir, name, program, outPath, statusPath string) (label, path string, err error) {
	wd, err := os.Getwd()
	if err != nil {
		return "", "", err
	}
	label = "com.openabstractions.isolated." + name + ".tests"
	esc := html.EscapeString
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict>`)
	fmt.Fprintf(&b, `<key>Label</key><string>%s</string><key>RunAtLoad</key><true/>`, esc(label))
	fmt.Fprintf(&b, `<key>WorkingDirectory</key><string>%s</string><key>ProgramArguments</key><array>`, esc(wd))
	for _, arg := range append([]string{program}, os.Args[1:]...) {
		fmt.Fprintf(&b, `<string>%s</string>`, esc(arg))
	}
	b.WriteString(`</array><key>EnvironmentVariables</key><dict>`)
	env := map[string]string{}
	for _, key := range keptEnvironment {
		if value, ok := os.LookupEnv(key); ok {
			env[key] = value
		}
	}
	for _, line := range os.Environ() {
		if key, value, _ := strings.Cut(line, "="); strings.HasPrefix(key, "OA_") {
			env[key] = value
		}
	}
	// The job's temporary folder is the resolved path: macOS spells it under
	// /var, a link, and fixtures that pin folders refuse a path through one.
	if temp, err := filepath.EvalSymlinks(os.TempDir()); err == nil {
		env["TMPDIR"] = temp + "/"
	}
	// Set last: the job is always marked, and a job never starts another.
	env[nameEnv], env[outEnv], env[statusEnv] = name, outPath, statusPath
	env[callerEnv] = strconv.Itoa(os.Getpid())
	for key, value := range env {
		fmt.Fprintf(&b, `<key>%s</key><string>%s</string>`, esc(key), esc(value))
	}
	b.WriteString(`</dict><key>MachServices</key><dict>`)
	for _, namespace := range []string{name, second(name)} {
		for _, service := range Services {
			endpoint, ok := isolated(namespace, service)
			if !ok {
				return "", "", fmt.Errorf("service %q has no isolated XPC name", service)
			}
			fmt.Fprintf(&b, `<key>%s</key><true/>`, esc(strings.TrimPrefix(endpoint, "xpc:")))
		}
	}
	b.WriteString(`</dict></dict></plist>`)
	path = filepath.Join(dir, "job.plist")
	return label, path, os.WriteFile(path, []byte(b.String()), 0600)
}

func testDeadline() (time.Time, bool) {
	f := flag.Lookup("test.timeout")
	if f == nil {
		return time.Time{}, false
	}
	timeout, ok := f.Value.(flag.Getter).Get().(time.Duration)
	if !ok || timeout <= 0 {
		return time.Time{}, false
	}
	return time.Now().Add(timeout), true
}

// inJob sends the job's output to the caller's terminal and records run's
// exit status for it.
func inJob(run func() int) int {
	out, status := os.Getenv(outEnv), os.Getenv(statusEnv)
	if out == "" {
		return run()
	}
	// Processes the tests start inherit the job's namespace and keep their
	// own output and exit status: only the job itself reports to the caller.
	os.Unsetenv(outEnv)
	os.Unsetenv(statusEnv)
	if conn, err := (&net.Dialer{}).DialContext(context.Background(), "unix", out); err == nil {
		if f, err := conn.(*net.UnixConn).File(); err == nil {
			unix.Dup2(int(f.Fd()), 1)
			unix.Dup2(int(f.Fd()), 2)
			f.Close()
		}
		conn.Close()
	}
	endWithCaller()
	code := run()
	os.WriteFile(status, []byte(strconv.Itoa(code)), 0600)
	return code
}

// endWithCaller ends the job when the test binary that started it exits, as
// the kernel reports it (kqueue NOTE_EXIT), so an interrupted run leaves no job.
func endWithCaller() {
	caller, err := strconv.Atoi(os.Getenv(callerEnv))
	if err != nil {
		return
	}
	kq, err := unix.Kqueue()
	if err != nil {
		return
	}
	watch := []unix.Kevent_t{{Ident: uint64(caller), Filter: unix.EVFILT_PROC, Flags: unix.EV_ADD | unix.EV_ONESHOT, Fflags: unix.NOTE_EXIT}}
	if _, err := unix.Kevent(kq, watch, nil, nil); err != nil {
		os.Exit(2)
	}
	go func() {
		events := make([]unix.Kevent_t, 1)
		for {
			n, err := unix.Kevent(kq, nil, events, nil)
			if err == unix.EINTR {
				continue
			}
			if n > 0 || err != nil {
				os.Exit(2)
			}
		}
	}()
}

// bootstrapJob loads the job in the person's GUI domain, or in their user
// domain when the account has no GUI session (a login over ssh while another
// account holds the console), and names the domain it used.
func bootstrapJob(plist string) (string, error) {
	uid := strconv.Itoa(os.Getuid())
	var answers []string
	for _, domain := range []string{"gui/" + uid, "user/" + uid} {
		text, err := exec.Command("/bin/launchctl", "bootstrap", domain, plist).CombinedOutput()
		if err == nil {
			return domain, nil
		}
		answers = append(answers, fmt.Sprintf("%s: %v: %s", domain, err, strings.TrimSpace(string(text))))
	}
	return "", fmt.Errorf("launchctl bootstrap: %s", strings.Join(answers, "; "))
}
