//go:build oa_identitytest

package runtime

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	asksservice "github.com/openabstractions/abstraction-asks/go/application"
	identity "github.com/openabstractions/abstraction-identity"
	"github.com/openabstractions/abstraction-identity/identitytest"
	api "github.com/openabstractions/abstraction-job/go/abstraction/job/acceptance"
	"github.com/openabstractions/abstraction-job/go/acceptanceprovider"
)

func TestNotificationOperationOwnerCanonicalNativeVersions(t *testing.T) {
	packageRoot := t.TempDir()
	paths := []string{}
	for _, name := range []string{"version1", "version2", "other"} {
		dir := filepath.Join(packageRoot, name)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "app.exe")
		if err := os.WriteFile(path, []byte("inert native identity fixture"), 0600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, path)
	}
	peers := identitytest.New(t,
		identitytest.Facts{User: identity.User{Kind: "windows", SID: "owner"}, Path: paths[0], Package: "SubjectFixture_1.0.0.0_x64__pzs8sxrjxfjjc", PackageRoot: packageRoot},
		identitytest.Facts{User: identity.User{Kind: "windows", SID: "owner"}, Path: paths[1], Package: "SubjectFixture_1.0.0.0_x64__pzs8sxrjxfjjc", PackageRoot: packageRoot},
		identitytest.Facts{User: identity.User{Kind: "windows", SID: "other-owner"}, Path: paths[1], Package: "SubjectFixture_1.0.0.0_x64__pzs8sxrjxfjjc", PackageRoot: packageRoot},
		identitytest.Facts{User: identity.User{Kind: "windows", SID: "owner"}, Path: paths[2], Package: "OtherFixture_1.0.0.0_x64__pzs8sxrjxfjjc", PackageRoot: packageRoot})
	root := t.TempDir()
	lease, err := acceptanceprovider.AcquireHost(root)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	p, err := acceptanceprovider.Open(root, "owner")
	if err != nil {
		t.Fatal(err)
	}
	h := &jobHost{provider: p, owner: "owner"}
	binding, err := h.authorizeBinding(peers[0])
	if err != nil {
		t.Fatal(err)
	}
	window, err := p.BindBinding(binding).GetHistoryWindow()
	if err != nil {
		t.Fatal(err)
	}
	submit := func(key string, b acceptanceprovider.Binding) string {
		t.Helper()
		r, e := p.BindBinding(b).Submit(api.Submission{Identity: api.RequestIdentity{Key: key, HistoryEpoch: window.HistoryEpoch}, Kind: "fixture", Spec: []byte(`{}`)})
		if e != nil || r.Outcome != api.AcceptanceOutcomeAccepted {
			t.Fatal(r, e)
		}
		return r.Receipt.OperationID
	}
	oldID := submit("retained-path-receipt", binding)
	if err = p.EnableCanonicalSubjects(); err != nil {
		t.Fatal(err)
	}
	next, err := h.authorizeBinding(peers[1])
	if err != nil {
		t.Fatal(err)
	}
	newID := submit("canonical-receipt", next)
	for _, id := range []string{oldID, newID} {
		if err = h.operationOwner(context.Background(), peers[1], id); err != nil {
			t.Fatal("same canonical app version lost operation", err)
		}
		for _, peer := range []*identity.Peer{peers[2], peers[3]} {
			if err = h.operationOwner(context.Background(), peer, id); !errors.Is(err, asksservice.ErrOperationNotOwned) {
				t.Fatal("another owner/program accepted", err)
			}
		}
	}
	if err = h.operationOwner(context.Background(), peers[1], "no-such-operation"); !errors.Is(err, asksservice.ErrOperationNotOwned) {
		t.Fatal(err)
	}
	h.policy = func(*identity.Peer) bool { return false }
	if err = h.operationOwner(context.Background(), peers[1], newID); !errors.Is(err, asksservice.ErrOperationNotOwned) {
		t.Fatal("policy refused but owned", err)
	}
	h.policy = nil
	files, err := filepath.Glob(filepath.Join(root, "acceptance", "requests", "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range files {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(raw, []byte(newID)) {
			continue
		}
		if err = os.WriteFile(path, []byte("{"), 0600); err != nil {
			t.Fatal(err)
		}
		err = h.operationOwner(context.Background(), peers[1], newID)
		if err == nil || errors.Is(err, asksservice.ErrOperationNotOwned) {
			t.Fatal("unavailable evidence collapsed into not-owned", err)
		}
		if err = os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
		return
	}
	t.Fatal("selected journal missing")
}
