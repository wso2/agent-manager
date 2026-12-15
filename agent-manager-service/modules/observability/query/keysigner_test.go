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
	"strings"
	"testing"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
)

// keySign is a key.sign message for organization acme's agent bot, sealed to pair.
func keySign(id string, pair obsproto.SealPair, change func(*obsproto.KeySign)) obsproto.Message {
	ask := obsproto.KeySign{
		Kind:  obsproto.KeyKindAgent,
		OrgID: "org-id", ProjectID: "project-id", AgentID: "agent-id", EnvironmentID: "env-id",
		Organization: "acme", Project: "shop", Agent: "bot", LifetimeSeconds: 3600,
		SealKey: pair.Public(),
	}
	if change != nil {
		change(&ask)
	}
	body, _ := json.Marshal(ask)
	return obsproto.Message{ID: id, Kind: obsproto.KindKeySign, Seq: 1, Body: body}
}

// TestKeySignerSignsSealsAndReturns: a request gets a key the keys URL verifies, sealed so only its waiting call opens it; one of an unknown kind or asking over 10 years gets none; no key is logged.
func TestKeySignerSignsSealsAndReturns(t *testing.T) {
	f, c, logs := newFakeAmp(t)
	signer, _ := newSigner(t)
	pair, err := obsproto.NewSealPair()
	if err != nil {
		t.Fatal(err)
	}
	c.Handle(obsproto.KindKeySign, NewKeySigner(c, signer, c.log).Sign)
	run(t, c)
	ws := f.accepted(t)
	for _, msg := range []obsproto.Message{
		keySign("r3", pair, func(k *obsproto.KeySign) { k.Kind = "gateway" }),
		keySign("r4", pair, func(k *obsproto.KeySign) { k.LifetimeSeconds = int64(11 * 365 * 24 * time.Hour / time.Second) }),
		keySign("r5", pair, func(k *obsproto.KeySign) { k.SealKey = "not a key" }),
		keySign("r1", pair, nil),
	} {
		if err := ws.WriteJSON(msg); err != nil {
			t.Fatal(err)
		}
	}
	var answers []obsproto.KeySigned
	confirmed := map[string]bool{}
	for range 5 {
		msg := f.sent(t)
		switch msg.Kind {
		case obsproto.KindConfirm:
			confirmed[msg.ID] = true
		case obsproto.KindKeySigned:
			var answer obsproto.KeySigned
			if err := json.Unmarshal(msg.Body, &answer); err != nil || msg.ID != "" {
				t.Fatalf("a key.signed of %s with ID %q: %v", msg.Body, msg.ID, err)
			}
			answers = append(answers, answer)
		default:
			t.Fatalf("the plane sent a %s", msg.Kind)
		}
	}
	f.silent(t, "one answer and four confirmations")
	if len(confirmed) != 4 {
		t.Errorf("confirmed %v, want every request, answered or skipped, so none is sent again", confirmed)
	}
	if len(answers) != 1 || answers[0].ID != "r1" {
		t.Fatalf("answered %+v, want r1 alone", answers)
	}
	sealed := answers[0].SealedKey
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

	// A repeat of an answered request is confirmed, not signed again.
	if err := ws.WriteJSON(keySign("r1", pair, nil)); err != nil {
		t.Fatal(err)
	}
	if msg := f.sent(t); msg.Kind != obsproto.KindConfirm || msg.ID != "r1" {
		t.Errorf("a repeat got %s %s, want its confirmation alone", msg.Kind, msg.ID)
	}
	f.silent(t, "a request is signed once")
}

// TestKeySignerAnswersNothingWithNoChannel: with the channel closed a request is skipped, not kept for later.
func TestKeySignerAnswersNothingWithNoChannel(t *testing.T) {
	_, c, logs := newFakeAmp(t)
	signer, _ := newSigner(t)
	pair, err := obsproto.NewSealPair()
	if err != nil {
		t.Fatal(err)
	}
	k := NewKeySigner(c, signer, c.log)
	if err := k.Sign(context.Background(), keySign("r1", pair, nil)); err != nil {
		t.Errorf("Sign = %v, want the request skipped", err)
	}
	if !strings.Contains(logs.String(), "returning a span key failed") {
		t.Errorf("a key that couldn't be returned was not logged:\n%s", logs.String())
	}
}
