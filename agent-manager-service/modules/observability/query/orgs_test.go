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
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store/memory"
)

// planeOrgs is a plane.orgs message numbered seq, listing orgs.
func planeOrgs(seq int64, orgs ...string) obsproto.Message {
	body, _ := json.Marshal(obsproto.PlaneOrgs{Orgs: orgs})
	return obsproto.Message{ID: uuid.NewString(), Kind: obsproto.KindPlaneOrgs, Seq: seq, Body: body}
}

// TestOrgsAreKeptAcrossRestarts: the plane serves none until amp-api says, then exactly the listed organizations, in any
// case, or every one for the shared plane; an older list never replaces a newer one, and the list outlives a restart.
func TestOrgsAreKeptAcrossRestarts(t *testing.T) {
	file := filepath.Join(t.TempDir(), "plane-orgs.json")
	ctx := context.Background()
	o, err := LoadOrgs(file, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if o.Known() || o.Serves("org-a") {
		t.Fatal("a plane that was never told serves an organization")
	}
	if err := copyOrgs(ctx, o, 5, json.RawMessage(`{"orgs":["ORG-A","org-b"]}`)); err != nil {
		t.Fatal(err)
	}
	for org, want := range map[string]bool{"org-a": true, "Org-B": true, "org-c": false, "": false} {
		if o.Serves(org) != want {
			t.Errorf("serves %q = %v, want %v", org, !want, want)
		}
	}
	info, err := os.Stat(file)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("the kept list: %v, %v; want it readable by its owner only", info, err)
	}

	if err := o.Changed(ctx, planeOrgs(4, "org-c")); err != nil || o.Serves("org-c") || !o.Serves("org-a") {
		t.Errorf("a list older than the copy replaced it: %v", err)
	}
	if err := o.Changed(ctx, planeOrgs(6, "org-a", "org-c")); err != nil || !o.Serves("org-c") || o.Serves("org-b") {
		t.Errorf("a newer list didn't replace it: %v", err)
	}
	restarted, err := LoadOrgs(file, slog.New(slog.DiscardHandler))
	if err != nil || !restarted.Known() || !restarted.Serves("org-c") || restarted.Serves("org-b") {
		t.Fatalf("after a restart: %v; want the newest list", err)
	}
	if err := copyOrgs(ctx, restarted, 2, json.RawMessage(`{"all":true}`)); err != nil || !restarted.Serves("any-org") {
		t.Errorf("a copy, whatever its number, replaces the list: %v", err)
	}
	if err := copyOrgs(ctx, restarted, 3, nil); err == nil {
		t.Error("a copy with no list was taken")
	}
	if err := os.WriteFile(file, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadOrgs(file, slog.New(slog.DiscardHandler)); err == nil {
		t.Error("an unreadable kept list was taken")
	}
}

// TestOrgsInAReadOnlyFolderAreHeldInMemory: a list whose file can't be written is held all the same and a warning is
// logged, so neither the full copy nor a plane.orgs message fails.
func TestOrgsInAReadOnlyFolderAreHeldInMemory(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes to a read-only folder")
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	var logs strings.Builder
	o, err := LoadOrgs(filepath.Join(dir, "plane-orgs.json"), slog.New(slog.NewTextHandler(&logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := copyOrgs(ctx, o, 1, json.RawMessage(`{"orgs":["org-a"]}`)); err != nil || !o.Serves("org-a") {
		t.Fatalf("the full copy's list: %v; want it held", err)
	}
	if err := o.Changed(ctx, planeOrgs(2, "org-b")); err != nil || !o.Serves("org-b") || o.Serves("org-a") {
		t.Fatalf("a plane.orgs message: %v; want its list held", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "plane-orgs.json")); err == nil {
		t.Error("a file was written in a read-only folder")
	}
	if !strings.Contains(logs.String(), "level=WARN") || !strings.Contains(logs.String(), "held in memory") {
		t.Errorf("no warning: %s", logs.String())
	}
}

// TestChannelHandlesTheOrgListBeforeTheNextMessage: a plane.orgs message takes effect before the message after it is
// handled, so a key request for an organization that just joined is signed.
func TestChannelHandlesTheOrgListBeforeTheNextMessage(t *testing.T) {
	f, c, _ := newFakeAmp(t)
	f.copy = obsproto.Copy{Plane: "p", Seq: 1, Parts: map[string]json.RawMessage{obsproto.PartOrgs: json.RawMessage(`{"orgs":["org-a"]}`)}}
	orgs, err := LoadOrgs(filepath.Join(t.TempDir(), "plane-orgs.json"), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	c.HandleCopy(obsproto.PartOrgs, orgs)
	c.HandleNow(obsproto.KindPlaneOrgs, orgs.Changed)
	served := make(chan bool, 1)
	c.Handle("test.work", func(context.Context, obsproto.Message) error {
		served <- orgs.Serves("org-b")
		return nil
	})
	run(t, c)
	ws := f.accepted(t)
	joined := planeOrgs(2, "org-a", "org-b")
	for _, msg := range []obsproto.Message{joined, work(uuid.NewString())} {
		if err := ws.WriteJSON(msg); err != nil {
			t.Fatal(err)
		}
	}
	if !<-served {
		t.Error("the message after the list was handled before the list")
	}
	if got := f.sent(t); got.Kind != obsproto.KindConfirm || got.ID != joined.ID {
		t.Errorf("got %s %s, want the list confirmed", got.Kind, got.ID)
	}
}

// TestAPlaneServesOnlyItsOrganizations: reads wait until the plane knows its organizations and then serve only theirs;
// key requests and deletes for another organization are dropped, and its gateway keys can still be cancelled.
func TestAPlaneServesOnlyItsOrganizations(t *testing.T) {
	ctx := context.Background()
	orgs, err := LoadOrgs(filepath.Join(t.TempDir(), "plane-orgs.json"), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	srv, core, _ := testServer(t)
	srv.ServeOnly(orgs)
	acme, other := userToken(t, core, "acme"), userToken(t, core, "other")
	if w := get(srv, "/traces?"+bot+"&"+testWindow, acme); w.Code != http.StatusServiceUnavailable {
		t.Errorf("before the plane knows its organizations: %d, want 503", w.Code)
	}
	if err := copyOrgs(ctx, orgs, 1, json.RawMessage(`{"orgs":["acme-id"]}`)); err != nil {
		t.Fatal(err)
	}
	if got := listed(t, get(srv, "/traces?"+bot+"&"+testWindow, acme)); !slices.Equal(got, []string{"acme-bot"}) {
		t.Errorf("its organization listed %v", got)
	}
	if w := get(srv, "/traces?"+bot+"&"+testWindow, other); w.Code != http.StatusForbidden || strings.Contains(w.Body.String(), "other-bot") {
		t.Errorf("another organization: %d %s, want 403", w.Code, w.Body.String())
	}

	cleaner := &failingCleaner{Store: memory.New()}
	cleaner.Add(store.Scope{OrgID: "other-id", AgentID: "x"}, store.Trace{TraceID: "t"}, store.SpanDetails{SpanID: "s"})
	log, logs := jsonLog()
	d := NewDeleter(cleaner, log).ServeOnly(orgs)
	if err := d.AgentDeleted(ctx, agentDeleted("m1", "other-id", "x")); err != nil || len(cleaner.calls) != 0 {
		t.Errorf("another organization's delete: %v, deleted %v; want it dropped", err, cleaner.calls)
	}
	if err := d.AgentDeleted(ctx, agentDeleted("m2", "ACME-ID", "x")); err != nil || !slices.Equal(cleaner.calls, []string{"ACME-ID/x"}) {
		t.Errorf("its organization's delete: %v, deleted %v", err, cleaner.calls)
	}

	_, c, _ := newFakeAmp(t)
	signer, _ := newSigner(t)
	k := NewKeySigner(c, signer, log).ServeOnly(orgs)
	pair, err := obsproto.NewSealPair()
	if err != nil {
		t.Fatal(err)
	}
	theirs := gatewaySign(uuid.NewString(), pair)
	if err := k.Sign(ctx, theirs); err != nil {
		t.Fatal(err)
	}
	if keys, err := signer.gatewayKeys(ctx); err != nil || len(keys) != 0 {
		t.Errorf("signed %d keys for an organization the plane doesn't serve (%v)", len(keys), err)
	}
	if !strings.Contains(logs.String(), "doesn't serve") {
		t.Errorf("the refusal is not logged:\n%s", logs.String())
	}
	left := GatewayKey{ID: uuid.NewString(), OrgID: gwOrg, GatewayID: gwOne}
	key := signGateway(t, signer, left)
	body, _ := json.Marshal(obsproto.KeyCancel{OrgID: gwOrg})
	if err := k.Cancel(ctx, obsproto.Message{ID: "c1", Kind: obsproto.KindKeyCancel, Body: body}); err != nil {
		t.Fatal(err)
	}
	if verifiesAtKeysURL(t, signer, key) {
		t.Error("an organization that left the plane keeps its gateway keys")
	}
}

// copyOrgs hands o a full copy read at seq whose one piece is list.
func copyOrgs(ctx context.Context, o *Orgs, seq int64, list json.RawMessage) error {
	if err := o.BeginCopy(ctx, seq); err != nil {
		return err
	}
	if err := o.CopyPiece(ctx, list); err != nil {
		return err
	}
	return o.EndCopy(ctx)
}
