// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs LLC licenses this file to you under the Apache License,
// Version 2.0 (the "License"); you may not use this file except
// in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing,
// software distributed under the License is distributed on an
// "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
// KIND, either express or implied.  See the License for the
// specific language governing permissions and limitations
// under the License.

package query

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store/memory"
)

// ownPlane is a session whose heartbeat names org, beaten once.
func ownPlane(t *testing.T, org string) (*fakeCore, *Session) {
	t.Helper()
	f, s, _ := newFakeCore(t)
	f.org = org
	if err := s.beat(context.Background()); err != nil {
		t.Fatal(err)
	}
	return f, s
}

// TestSessionLearnsWhichOrganizationItServes: a session serves no
// organization before its first heartbeat, then the one its token names, or
// every one when the token names none; it keeps that across a restart, and a
// heartbeat whose token isn't a JWT fails.
func TestSessionLearnsWhichOrganizationItServes(t *testing.T) {
	f, s, _ := newFakeCore(t)
	file := filepath.Join(t.TempDir(), "plane-org.json")
	s.KeepOrgIn(file)
	if _, known := s.Org(); known || s.Serves("acme-id") {
		t.Fatal("a session serves an organization before its first heartbeat")
	}
	f.org = "acme-id"
	if err := s.beat(context.Background()); err != nil {
		t.Fatal(err)
	}
	if org, known := s.Org(); !known || org != "acme-id" {
		t.Errorf("Org() = %q, %v; want acme-id", org, known)
	}
	if !s.Serves("acme-id") || s.Serves("other-id") || s.Serves("") {
		t.Error("an organization's plane serves another organization, or none")
	}
	info, err := os.Stat(file)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("the saved organization: %v, %v; want a file only its owner reads", info, err)
	}

	_, restarted, _ := newFakeCore(t)
	restarted.KeepOrgIn(file)
	if org, known := restarted.Org(); !known || org != "acme-id" {
		t.Errorf("after a restart, Org() = %q, %v; want acme-id before any heartbeat", org, known)
	}

	f.org = ""
	if err := s.beat(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !s.Serves("acme-id") || !s.Serves("other-id") {
		t.Error("the shared plane refuses an organization")
	}
	_, again, _ := newFakeCore(t)
	if again.KeepOrgIn(file); !again.Serves("other-id") {
		t.Error("the shared plane's saved organization wasn't kept")
	}

	if err := os.WriteFile(file, []byte(`{"orgId":`), 0o600); err != nil {
		t.Fatal(err)
	}
	_, bad, _ := newFakeCore(t)
	if _, known := bad.KeepOrgIn(file).Org(); known {
		t.Error("a saved organization that can't be read was taken")
	}

	f.mu.Lock()
	f.opaque = true
	f.mu.Unlock()
	if err := s.beat(context.Background()); err == nil {
		t.Error("a heartbeat whose token isn't a JWT succeeded")
	}
}

// TestAnOrganizationsPlaneReadsOnlyItsOrganization: a plane that serves an
// organization refuses another one's user token, the shared plane reads
// every one's, and a plane that doesn't know yet reads none.
func TestAnOrganizationsPlaneReadsOnlyItsOrganization(t *testing.T) {
	srv, core, _ := testServer(t)
	acme, other := userToken(t, core, "acme"), userToken(t, core, "other")
	_, own := ownPlane(t, "acme-id")
	srv.ServeOrgOf(own)
	if got := listed(t, get(srv, "/traces?"+bot+"&"+testWindow, acme)); !slices.Equal(got, []string{"acme-bot"}) {
		t.Errorf("its own organization listed %v, want acme-bot", got)
	}
	for route, target := range routes("other", "bot") {
		if w := get(srv, target, other); w.Code != http.StatusForbidden {
			t.Errorf("%s with another organization's token: %d %s, want 403", route, w.Code, w.Body.String())
		}
	}

	_, shared := ownPlane(t, "")
	srv.ServeOrgOf(shared)
	if got := listed(t, get(srv, "/traces?"+bot+"&"+testWindow, other)); !slices.Equal(got, []string{"other-bot"}) {
		t.Errorf("the shared plane listed %v for other, want other-bot", got)
	}

	_, unknown, _ := newFakeCore(t)
	srv.ServeOrgOf(unknown)
	if w := get(srv, "/traces?"+bot+"&"+testWindow, acme); w.Code != http.StatusServiceUnavailable {
		t.Errorf("a plane that doesn't know its organization: %d, want 503", w.Code)
	}
}

// TestAnOrganizationsPlaneSignsOnlyItsOrganizationsKeys: leased agent keys,
// gateway keys and cancels of another organization get no answer; its own
// organization's key names it.
func TestAnOrganizationsPlaneSignsOnlyItsOrganizationsKeys(t *testing.T) {
	f, s := ownPlane(t, "org-b")
	signer, _ := newSigner(t)
	pair, err := obsproto.NewSealPair()
	if err != nil {
		t.Fatal(err)
	}
	lease := time.Now().Add(time.Minute)
	k := NewKeySigner(s, signer, slog.New(slog.DiscardHandler))
	gw := gatewayTask("g1", pair, lease)
	f.keyLeases = []obsproto.KeyLeaseResponse{{Tasks: []obsproto.KeyTask{
		keyTask("a1", pair, lease), gw, cancelTask("c1", "", lease),
	}}}
	k.once(context.Background())
	if len(f.keysDone) != 0 {
		t.Fatalf("answered %+v for another organization, want nothing", f.keysDone)
	}
	own := keyTask("a2", pair, lease)
	own.OrgID = "org-b"
	f.keyLeases = []obsproto.KeyLeaseResponse{{Tasks: []obsproto.KeyTask{own}}}
	k.once(context.Background())
	if len(f.keysDone) != 1 {
		t.Fatalf("answered %+v, want its own organization's request", f.keysDone)
	}
	key, err := pair.Open("a2", f.keysDone[0].SealedKey)
	if err != nil {
		t.Fatal(err)
	}
	_, body := keysURL(t, signer)
	claims, err := verifyAgentKey(string(key), publicKeys(t, body))
	if err != nil || claims["org_id"] != "org-b" {
		t.Errorf("the key's org_id = %v (%v), want org-b", claims["org_id"], err)
	}
}

// TestAnOrganizationsPlaneDeletesOnlyItsOrganizationsSpans: a leased delete of
// another organization's agent deletes nothing and isn't marked done.
func TestAnOrganizationsPlaneDeletesOnlyItsOrganizationsSpans(t *testing.T) {
	f, s := ownPlane(t, "org-b")
	traces := memory.New()
	traces.Add(store.Scope{OrgID: "org-a", AgentID: "x"}, store.Trace{TraceID: "tx"}, store.SpanDetails{SpanID: "s"})
	cleaner := &failingCleaner{Store: traces}
	lease := time.Now().Add(time.Minute)
	f.leases = []obsproto.LeaseResponse{{Tasks: []obsproto.DeleteTask{
		{ID: "t1", OrgID: "org-a", AgentID: "x", LeaseID: "l1", LeaseExpires: lease},
		{ID: "t2", OrgID: "org-b", AgentID: "y", LeaseID: "l2", LeaseExpires: lease},
	}}}
	NewDeleter(s, cleaner, slog.New(slog.DiscardHandler)).once(context.Background())
	if !slices.Equal(cleaner.calls, []string{"org-b/y"}) {
		t.Errorf("deleted %v, want only its own organization's agent", cleaner.calls)
	}
	if !slices.Equal(f.done, []obsproto.DoneRequest{{ID: "t2", LeaseID: "l2"}}) {
		t.Errorf("done = %v, want only t2", f.done)
	}
}
