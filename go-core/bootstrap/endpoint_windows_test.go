//go:build windows

package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	identity "github.com/openabstractions/abstraction-identity"
	"github.com/openabstractions/abstraction-identity/listen"
	"golang.org/x/sys/windows"
)

// This is an ordinary-token receiver. The explicit AppContainer ACE is checked
// on the actual pipe; creating a container or running a restricted token is a
// separate platform acceptance case.
func TestCanonicalEndpointAdmissionAndOrdinaryCaller(t *testing.T) {
	const container = "S-1-15-2-1-2-3-4-5-6-7"
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	// These explicit PID-unique fixture endpoints never name an installed service.
	name := listen.Endpoint(fmt.Sprintf("user-%s-st5-receiving-%d", user.User.Sid.String(), os.Getpid()))
	other := listen.Endpoint(fmt.Sprintf("user-%s-st5-unrelated-%d", user.User.Sid.String(), os.Getpid()))
	endpoints, containers := []string{name}, []string{container}
	release, err := listen.ConfigureAdmission(endpoints, containers)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	endpoints[0], containers[0] = other, "S-1-15-2-7-6-5-4-3-2-1"
	if releaseOverlap, err := listen.ConfigureAdmission([]string{other, name}, []string{container}); err == nil {
		releaseOverlap()
		t.Fatal("an overlapping owner replaced admission")
	}
	checkDoor := func(endpoint string, admitted bool) listen.Listener {
		t.Helper()
		listener, err := listen.Listen(endpoint)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { listener.Close() })
		h, err := windows.CreateFile(windows.StringToUTF16Ptr(endpoint), windows.READ_CONTROL, 0, nil, windows.OPEN_EXISTING, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		sd, err := windows.GetSecurityInfo(h, windows.SE_KERNEL_OBJECT, windows.DACL_SECURITY_INFORMATION)
		windows.CloseHandle(h)
		if err != nil {
			t.Fatal(err)
		}
		want := "D:P(A;;FA;;;" + user.User.Sid.String() + ")"
		if admitted {
			want += "(A;;0x0012019B;;;" + container + ")"
		}
		expected, err := windows.SecurityDescriptorFromString(want)
		if err != nil || sd.String() != expected.String() {
			t.Fatalf("actual pipe admission = %s, want %s: %v", sd.String(), want, err)
		}
		return listener
	}
	checkDoor(name, true).Close()
	unrelated := checkDoor(other, false)
	unrelated.Close()
	// Reading the pipe descriptor opens its pending instance as a client.
	// Recreate it before the real framed client, with the same admission owner.
	listener, err := listen.Listen(name)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			done <- err
			return
		}
		call, err := listen.ReceiveFramed(ctx, conn, identity.Need{User: identity.ProofKernel, Process: identity.ProofPID, Path: identity.ProofPID}, 64)
		if err != nil {
			done <- err
			return
		}
		defer call.Close()
		if !call.Caller.Bound || !strings.Contains(call.Caller.User, user.User.Sid.String()) || string(call.Frame) != "ordinary caller" {
			done <- fmt.Errorf("ordinary account binding or frame mismatch: %+v", call.Caller)
			return
		}
		done <- call.Reply([]byte("owned pipe reply"))
	}()
	client := listen.FrameClient{Endpoint: name, Timeout: 5 * time.Second, MaxFrame: 64}
	reply, exchangeErr := client.ExchangeFrame([]byte("ordinary caller"))
	listener.Close()
	serverErr := <-done
	if exchangeErr != nil || serverErr != nil || string(reply) != "owned pipe reply" {
		t.Fatalf("ordinary native exchange: reply=%q client=%v server=%v", reply, exchangeErr, serverErr)
	}
	release()
	checkDoor(name, false).Close()
}

func TestUserNamespacesAndIdentityFailure(t *testing.T) {
	const firstSID = "S-1-5-21-100-200-300-1001"
	const secondSID = "S-1-5-21-100-200-300-1002"
	first, err := endpoint("runtime-v1", func() (string, error) { return firstSID, nil })
	if err != nil {
		t.Fatal(err)
	}
	second, err := endpoint("runtime-v1", func() (string, error) { return secondSID, nil })
	if err != nil {
		t.Fatal(err)
	}
	if first != `\\.\pipe\openabstractions-user-`+firstSID+`-runtime-v1` || first == second {
		t.Fatalf("namespaces: %q %q", first, second)
	}
	broken := errors.New("token unavailable")
	if value, err := endpoint("runtime-v1", func() (string, error) { return "", broken }); value != "" || !errors.Is(err, broken) {
		t.Fatalf("identity failure: %q %v", value, err)
	}
	for _, sid := range []string{"", `other\pipe`, "not-a-sid"} {
		if _, err := endpoint("runtime-v1", func() (string, error) { return sid, nil }); err == nil {
			t.Fatalf("accepted invalid SID %q", sid)
		}
	}
	if listen.Endpoint("runtime-v1") != `\\.\pipe\openabstractions-runtime-v1` {
		t.Fatal("legacy transport convention changed")
	}
}

func TestProcessSIDIgnoresUserEnvironment(t *testing.T) {
	before, err := EndpointNameFingerprintForTest("runtime-v1", false)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"USER", "USERNAME", "USERDOMAIN", "SID", "USER_SID"} {
		t.Setenv(name, "untrusted-identity-claim")
	}
	after, err := EndpointNameFingerprintForTest("runtime-v1", false)
	if err != nil || after != before {
		t.Fatalf("environment changed process namespace: %q %q %v", before, after, err)
	}
}

func TestBootstrapProcessChild(t *testing.T) {
	if os.Getenv("OA_BOOTSTRAP_CHILD") != "1" {
		return
	}
	value, err := EndpointNameFingerprintForTest("runtime-v1", false)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Printf("OA_BOOTSTRAP=%x\n", value)
}

func TestCurrentUserBootstrapMatchesAcrossProcesses(t *testing.T) {
	expected, err := EndpointNameFingerprintForTest("runtime-v1", false)
	if err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestBootstrapProcessChild$")
	cmd.Env = append(os.Environ(), "OA_BOOTSTRAP_CHILD=1")
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("child: %v %s", err, output)
	}
	if !strings.Contains(string(output), fmt.Sprintf("OA_BOOTSTRAP=%x\n", expected)) {
		t.Fatalf("child namespace differs: %s", output)
	}
}
