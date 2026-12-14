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
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
)

// keyTask is a leased request for organization acme's agent bot, sealed to pair.
func keyTask(id string, pair obsproto.SealPair, lease time.Time) obsproto.KeyTask {
	return obsproto.KeyTask{
		ID: id, LeaseID: "l-" + id, Kind: obsproto.KeyKindAgent,
		OrgID: "org-id", ProjectID: "project-id", AgentID: "agent-id", EnvironmentID: "env-id",
		Organization: "acme", Project: "shop", Agent: "bot", LifetimeSeconds: 3600,
		SealKey: pair.Public(), LeaseExpires: lease,
	}
}

// TestKeySignerSignsSealsAndReturns: a leased request gets a key the keys URL
// verifies, sealed so only its waiting call opens it; a request whose lease
// passed, of an unknown kind or asking over 10 years gets none; no key is
// logged.
func TestKeySignerSignsSealsAndReturns(t *testing.T) {
	f, s, logs := newFakeCore(t)
	signer, _ := newSigner(t)
	pair, err := obsproto.NewSealPair()
	if err != nil {
		t.Fatal(err)
	}
	lease := time.Now().Add(time.Minute)
	good := keyTask("r1", pair, lease)
	passed := keyTask("r2", pair, time.Now().Add(-time.Second))
	unknown := keyTask("r3", pair, lease)
	unknown.Kind = "user"
	long := keyTask("r4", pair, lease)
	long.LifetimeSeconds = int64(11 * 365 * 24 * time.Hour / time.Second)
	f.keyLeases = []obsproto.KeyLeaseResponse{{Tasks: []obsproto.KeyTask{good, passed, unknown, long}}}
	ctx := context.Background()
	if err := s.beat(ctx); err != nil {
		t.Fatal(err)
	}
	k := NewKeySigner(s, signer, slog.New(slog.NewJSONHandler(logs, nil)))
	if more := k.once(ctx); more {
		t.Error("a lease of four said more were waiting")
	}
	if len(f.keysDone) != 1 || f.keysDone[0].ID != "r1" || f.keysDone[0].LeaseID != "l-r1" {
		t.Fatalf("returned %+v, want r1 alone under its lease", f.keysDone)
	}
	sealed := f.keysDone[0].SealedKey
	key, err := pair.Open("r1", sealed)
	if err != nil {
		t.Fatal(err)
	}
	_, body := keysURL(t, signer)
	claims, err := verifyAgentKey(string(key), publicKeys(t, body))
	if err != nil {
		t.Fatalf("the returned key doesn't verify against the keys URL: %v", err)
	}
	for claim, want := range map[string]string{
		"org_id": "org-id", "project_uid": "project-id", "component_uid": "agent-id", "environment_uid": "env-id",
		"organization": "acme", "project": "shop", "agent": "bot", "sub": "bot",
	} {
		if claims[claim] != want {
			t.Errorf("claim %s = %v, want %s", claim, claims[claim], want)
		}
	}
	if exp, _ := claims.GetExpirationTime(); exp == nil || time.Until(exp.Time) > time.Hour || time.Until(exp.Time) < 59*time.Minute {
		t.Errorf("exp = %v, want an hour from now", exp)
	}
	for _, part := range strings.Split(string(key), ".") {
		if strings.Contains(logs.String(), part) {
			t.Errorf("a part of the key is logged:\n%s", logs.String())
		}
	}
	if strings.Contains(logs.String(), sealed) {
		t.Error("the sealed key is logged")
	}

	full := make([]obsproto.KeyTask, obsproto.MaxKeyLease)
	for i := range full {
		full[i] = keyTask("f", pair, lease)
	}
	f.keyLeases = []obsproto.KeyLeaseResponse{{Tasks: full}}
	if more := k.once(ctx); !more {
		t.Error("a full lease said none were waiting")
	}
}

// gatewayTask is a leased request for a key for gateway gw-1 of org-id,
// sealed to pair.
func gatewayTask(id string, pair obsproto.SealPair, lease time.Time) obsproto.KeyTask {
	return obsproto.KeyTask{
		ID: id, LeaseID: "l-" + id, Kind: obsproto.KeyKindGateway, OrgID: "org-id", GatewayID: "gw-1",
		SealKey: pair.Public(), LeaseExpires: lease,
	}
}

// cancelTask is a leased cancel of gateway gw-1's key keyID, or of all its
// keys when keyID is empty.
func cancelTask(id, keyID string, lease time.Time) obsproto.KeyTask {
	return obsproto.KeyTask{
		ID: id, LeaseID: "l-" + id, Kind: obsproto.KeyKindGatewayCancel, OrgID: "org-id", GatewayID: "gw-1", KeyID: keyID,
		LeaseExpires: lease,
	}
}

// TestKeySignerSignsAndCancelsGatewayKeys: a gateway key request gets a key
// the keys URL verifies, named after its request; a cancel removes the key
// from the keys URL and is confirmed with no key; a cancel whose lease passed
// is neither carried out nor confirmed.
func TestKeySignerSignsAndCancelsGatewayKeys(t *testing.T) {
	f, s, logs := newFakeCore(t)
	signer, _ := newSigner(t)
	pair, err := obsproto.NewSealPair()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := s.beat(ctx); err != nil {
		t.Fatal(err)
	}
	k := NewKeySigner(s, signer, slog.New(slog.NewJSONHandler(logs, nil)))
	lease := time.Now().Add(time.Minute)
	task := gatewayTask(uuid.NewString(), pair, lease)
	f.keyLeases = []obsproto.KeyLeaseResponse{{Tasks: []obsproto.KeyTask{task}}}
	k.once(ctx)
	if len(f.keysDone) != 1 || f.keysDone[0].ID != task.ID {
		t.Fatalf("returned %+v, want the gateway key", f.keysDone)
	}
	key, err := pair.Open(task.ID, f.keysDone[0].SealedKey)
	if err != nil {
		t.Fatal(err)
	}
	_, body := keysURL(t, signer)
	claims, err := verifyGatewayKey(string(key), publicKeys(t, body))
	if err != nil {
		t.Fatalf("the returned gateway key doesn't verify: %v", err)
	}
	if claims["sub"] != "gw-1" || claims["org_id"] != "org-id" || claims["jti"] != task.ID {
		t.Errorf("claims = %v", claims)
	}

	f.keysDone = nil
	f.keyLeases = []obsproto.KeyLeaseResponse{{Tasks: []obsproto.KeyTask{
		cancelTask("c1", task.ID, time.Now().Add(-time.Second)),
	}}}
	k.once(ctx)
	_, body = keysURL(t, signer)
	if _, err := verifyGatewayKey(string(key), publicKeys(t, body)); err != nil || len(f.keysDone) != 0 {
		t.Errorf("a cancel whose lease passed was carried out: %v, %+v", err, f.keysDone)
	}
	f.keyLeases = []obsproto.KeyLeaseResponse{{Tasks: []obsproto.KeyTask{cancelTask("c2", task.ID, lease)}}}
	k.once(ctx)
	if len(f.keysDone) != 1 || f.keysDone[0] != (obsproto.KeyDoneRequest{ID: "c2", LeaseID: "l-c2"}) {
		t.Fatalf("confirmed %+v, want c2 with no key", f.keysDone)
	}
	_, body = keysURL(t, signer)
	if _, err := verifyGatewayKey(string(key), publicKeys(t, body)); err == nil {
		t.Error("a cancelled gateway key still verifies")
	}
}

// TestKeySignerSignsNothingWhileStandingBy: with no session, no lease is
// asked for and nothing is signed.
func TestKeySignerSignsNothingWhileStandingBy(t *testing.T) {
	f, s, logs := newFakeCore(t)
	signer, _ := newSigner(t)
	pair, err := obsproto.NewSealPair()
	if err != nil {
		t.Fatal(err)
	}
	f.keyLeases = []obsproto.KeyLeaseResponse{{Tasks: []obsproto.KeyTask{keyTask("r1", pair, time.Now().Add(time.Minute))}}}
	k := NewKeySigner(s, signer, slog.New(slog.NewJSONHandler(logs, nil)))
	k.once(context.Background())
	if len(f.keysDone) != 0 || len(f.keyLeases) != 1 {
		t.Errorf("signed with no session: done %v", f.keysDone)
	}
}
