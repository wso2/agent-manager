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

package observability

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/spankeyv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

// gateway1 is a gateway of organization A.
const gateway1 = "91000000-0000-4000-8000-000000000000"

// signGateway is the gateway key ask asks for, named after request id, with claims changed by gatewayClaims.
func (p *fakePlane) signGateway(id string, ask obsproto.KeySign) (string, error) {
	now := time.Now()
	claims := jwt.MapClaims{
		"iss": obsproto.KeyIssuer, "aud": obsproto.GatewayKeyAudience, "sub": ask.GatewayID, "org_id": ask.OrgID,
		"jti": id, "iat": now.Unix(), "nbf": now.Unix(), "exp": now.Add(time.Hour).Unix(),
	}
	if p.gatewayClaims != nil {
		p.gatewayClaims(claims)
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodES256, claims)
	tok.Header["kid"] = id
	signed, err := tok.SignedString(p.key)
	if err != nil {
		return "", err
	}
	p.mu.Lock()
	p.signed = append(p.signed, signed)
	p.mu.Unlock()
	return signed, nil
}

// cancel keeps msg's cancel and confirms it.
func (p *fakePlane) cancel(ws *websocket.Conn, msg obsproto.Message) error {
	var c obsproto.KeyCancel
	if err := json.Unmarshal(msg.Body, &c); err != nil {
		return err
	}
	p.mu.Lock()
	p.cancels = append(p.cancels, c)
	p.mu.Unlock()
	return ws.WriteJSON(obsproto.Message{ID: msg.ID, Kind: obsproto.KindConfirm})
}

// cancelled are the cancels the plane got so far.
func (p *fakePlane) cancelled() []obsproto.KeyCancel {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]obsproto.KeyCancel(nil), p.cancels...)
}

// cancelsWaiting are the bodies of the key.cancel messages that wait for plane, in order.
func cancelsWaiting(t *testing.T, db *gorm.DB, plane string) []obsproto.KeyCancel {
	t.Helper()
	var rows []planeMessage
	require.NoError(t, db.Where("plane_id = ? AND kind = ?", plane, obsproto.KindKeyCancel).Order("seq").Find(&rows).Error)
	out := []obsproto.KeyCancel{}
	for _, row := range rows {
		var c obsproto.KeyCancel
		require.NoError(t, json.Unmarshal([]byte(row.Body), &c))
		out = append(out, c)
	}
	return out
}

// TestGatewayKeyComesBackNamedAfterItsRequest: through another amp-api copy, the waiting call gets a gateway key for its gateway and organization, with the gateway issuer and audience, whose ID and key ID are the request's; nothing is left, nothing is cancelled, and the key is in no log.
func TestGatewayKeyComesBackNamedAfterItsRequest(t *testing.T) {
	db := queueDB(t)
	core := &fakeCore{}
	var logs lockedBuffer
	k, h := keysOn(t, db, core, 5*time.Second, slog.New(slog.NewJSONHandler(&logs, nil)))
	_, other := keysOn(t, db, core, 5*time.Second, slog.New(slog.DiscardHandler))
	plane := newFakePlane(t)
	plane.serve(t, other, core.newCredential(ControllerWorkload, ""))

	key, err := k.GatewayKey(context.Background(), spankeyv1.GatewayKeyRequest{OrgID: orgA, GatewayID: gateway1})
	require.NoError(t, err)
	require.Len(t, plane.keys(), 1)
	assert.Equal(t, plane.keys()[0], key.Token)
	claims := jwt.MapClaims{}
	parsed, err := jwt.ParseWithClaims(key.Token, claims, func(*jwt.Token) (any, error) { return &plane.key.PublicKey, nil },
		jwt.WithValidMethods([]string{"ES256"}), jwt.WithIssuer(obsproto.KeyIssuer), jwt.WithAudience(obsproto.GatewayKeyAudience))
	require.NoError(t, err)
	assert.Equal(t, gateway1, claims["sub"])
	assert.Equal(t, orgA, claims["org_id"])
	assert.Equal(t, key.ID, claims["jti"])
	assert.Equal(t, key.ID, parsed.Header["kid"])
	assert.Equal(t, []string{key.ID}, plane.requests(), "the key's ID is its request's")
	assert.WithinDuration(t, time.Now(), key.IssuedAt, 5*time.Second)
	nothingLeft(t, db)
	assert.Empty(t, plane.cancelled())
	for _, out := range []string{logs.String(), h.logs.String(), other.logs.String()} {
		for _, part := range strings.Split(key.Token, ".") {
			assert.NotContains(t, out, part, "a part of the gateway key is logged")
		}
	}
}

// TestGatewayKeyFromAPlaneTheOrganizationLeftIsCancelledThere: a key signed by the shared plane after the organization
// moved to its own plane is refused, and its cancel goes to the shared plane, which holds its public half.
func TestGatewayKeyFromAPlaneTheOrganizationLeftIsCancelledThere(t *testing.T) {
	db := queueDB(t)
	core := &fakeCore{}
	k, h := keysOn(t, db, core, 5*time.Second, slog.New(slog.DiscardHandler))
	own, _ := addPlane(t, db, core, orgA)
	plane := newFakePlane(t)
	plane.gatewayClaims = func(jwt.MapClaims) {
		assert.NoError(t, db.Create(&planeOrg{OrgID: orgA, PlaneID: own, JoinedAt: dbx.Now()}).Error)
	}
	plane.serve(t, h, core.newCredential(ControllerWorkload, ""))

	_, err := k.GatewayKey(context.Background(), spankeyv1.GatewayKeyRequest{OrgID: orgA, GatewayID: gateway1})
	require.Error(t, err)
	require.Len(t, plane.requests(), 1)
	want := obsproto.KeyCancel{OrgID: orgA, GatewayID: gateway1, KeyID: plane.requests()[0]}
	require.Eventually(t, func() bool { return slices.Contains(plane.cancelled(), want) }, 5*time.Second, 10*time.Millisecond)
	assert.Empty(t, cancelsWaiting(t, db, own), "the plane the organization is on now never had the key")
}

// TestGatewayKeyThatNamesAnythingElseIsRefusedAndCancelled: a key with another gateway, organization, issuer, audience or ID is refused, and the plane gets a cancel of the key the request named, since it kept its public half.
func TestGatewayKeyThatNamesAnythingElseIsRefusedAndCancelled(t *testing.T) {
	for name, edit := range map[string]func(jwt.MapClaims){
		"another gateway":      func(c jwt.MapClaims) { c["sub"] = uuid.NewString() },
		"another organization": func(c jwt.MapClaims) { c["org_id"] = orgB },
		"another issuer":       func(c jwt.MapClaims) { c["iss"] = "another-issuer" },
		"the agent audience":   func(c jwt.MapClaims) { c["aud"] = obsproto.AgentKeyAudience },
		"no audience":          func(c jwt.MapClaims) { delete(c, "aud") },
		"another ID":           func(c jwt.MapClaims) { c["jti"] = uuid.NewString() },
	} {
		t.Run(name, func(t *testing.T) {
			db := queueDB(t)
			core := &fakeCore{}
			k, h := keysOn(t, db, core, 5*time.Second, slog.New(slog.DiscardHandler))
			plane := newFakePlane(t)
			plane.gatewayClaims = edit
			plane.serve(t, h, core.newCredential(ControllerWorkload, ""))
			_, err := k.GatewayKey(context.Background(), spankeyv1.GatewayKeyRequest{OrgID: orgA, GatewayID: gateway1})
			require.Error(t, err)
			assert.NotErrorIs(t, err, spankeyv1.ErrNoAnswer)
			require.Eventually(t, func() bool { return len(plane.cancelled()) == 1 }, 5*time.Second, 10*time.Millisecond)
			assert.Equal(t, obsproto.KeyCancel{OrgID: orgA, GatewayID: gateway1, KeyID: plane.requests()[0]}, plane.cancelled()[0])
			require.Eventually(t, func() bool { return len(waiting(t, db, obsproto.SharedPlane)) == 0 }, 5*time.Second, 10*time.Millisecond)
			nothingLeft(t, db)
		})
	}
}

// TestGatewayKeyWithNoPlaneLeavesNothing: with the plane away the call gets "didn't answer" within the wait and leaves no request, no message and no cancel, and a plane that connects later is asked for nothing.
func TestGatewayKeyWithNoPlaneLeavesNothing(t *testing.T) {
	db := queueDB(t)
	core := &fakeCore{}
	k, h := keysOn(t, db, core, 300*time.Millisecond, slog.New(slog.DiscardHandler))
	start := time.Now()
	_, err := k.GatewayKey(context.Background(), spankeyv1.GatewayKeyRequest{OrgID: orgA, GatewayID: gateway1})
	assert.ErrorIs(t, err, spankeyv1.ErrNoAnswer)
	assert.Less(t, time.Since(start), 2*time.Second)
	nothingLeft(t, db)

	conn := h.connect(t, core.newCredential(ControllerWorkload, ""), "q-0", true)
	conn.fullCopy()
	conn.quiet("no call waits for a gateway key")
}

// TestGatewayKeyNotReadIsCancelled: a request a connected plane got but answered too late is cancelled by the key's ID, so the plane drops the public half it may keep.
func TestGatewayKeyNotReadIsCancelled(t *testing.T) {
	db := queueDB(t)
	core := &fakeCore{}
	k, h := keysOn(t, db, core, 300*time.Millisecond, slog.New(slog.DiscardHandler))
	conn := h.connect(t, core.newCredential(ControllerWorkload, ""), "q-0", true)
	conn.fullCopy()
	require.Eventually(t, func() bool {
		connected, err := seenConnected(context.Background(), h.db(), obsproto.SharedPlane, dbx.Now())
		return connected && err == nil
	}, 5*time.Second, 10*time.Millisecond)

	_, err := k.GatewayKey(context.Background(), spankeyv1.GatewayKeyRequest{OrgID: orgA, GatewayID: gateway1})
	assert.ErrorIs(t, err, spankeyv1.ErrNoAnswer)
	asked := conn.next()
	require.Equal(t, obsproto.KindKeySign, asked.Kind)
	cancel := conn.next()
	require.Equal(t, obsproto.KindKeyCancel, cancel.Kind)
	var body obsproto.KeyCancel
	require.NoError(t, json.Unmarshal(cancel.Body, &body))
	assert.Equal(t, obsproto.KeyCancel{OrgID: orgA, GatewayID: gateway1, KeyID: asked.ID}, body)
	assert.Zero(t, countKeyRequests(t, db), "a key request is left")
	conn.confirm(cancel.ID)
	require.Eventually(t, func() bool { return len(waiting(t, db, obsproto.SharedPlane)) == 0 }, 5*time.Second, 10*time.Millisecond)
}

// TestGatewayKeyCancelsWaitForAPlane: cancels made while the plane is away, alone or in a transaction, wait for it with no expiry and arrive in order once it connects, and again after a reconnect until confirmed; a rolled back transaction queues none, and a cancel or request that names no proper IDs is refused.
func TestGatewayKeyCancelsWaitForAPlane(t *testing.T) {
	db := queueDB(t)
	core := &fakeCore{}
	k, h := keysOn(t, db, core, 50*time.Millisecond, slog.New(slog.DiscardHandler))
	ctx := context.Background()
	key := uuid.NewString()
	require.NoError(t, k.CancelGatewayKeys(ctx, nil, spankeyv1.GatewayKeyCancel{OrgID: orgA, GatewayID: gateway1, KeyID: key}))
	require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
		return k.CancelGatewayKeys(ctx, tx, spankeyv1.GatewayKeyCancel{OrgID: orgA, GatewayID: gateway1})
	}))
	rolledBack := errors.New("rolled back")
	err := db.Transaction(func(tx *gorm.DB) error {
		require.NoError(t, k.CancelGatewayKeys(ctx, tx, spankeyv1.GatewayKeyCancel{OrgID: orgB, GatewayID: gateway1}))
		return rolledBack
	})
	require.ErrorIs(t, err, rolledBack)
	for name, c := range map[string]spankeyv1.GatewayKeyCancel{
		"no organization": {GatewayID: gateway1}, "no gateway": {OrgID: orgA}, "a key that is no ID": {OrgID: orgA, GatewayID: gateway1, KeyID: "k"},
	} {
		assert.ErrorIs(t, k.CancelGatewayKeys(ctx, nil, c), spankeyv1.ErrInvalid, name)
	}
	_, err = k.GatewayKey(ctx, spankeyv1.GatewayKeyRequest{OrgID: orgA, GatewayID: "gw"})
	assert.ErrorIs(t, err, spankeyv1.ErrInvalid)

	want := []obsproto.KeyCancel{{OrgID: orgA, GatewayID: gateway1, KeyID: key}, {OrgID: orgA, GatewayID: gateway1}}
	assert.Equal(t, want, cancelsWaiting(t, db, obsproto.SharedPlane), "the cancels wait, and the rolled back one is not queued")
	var expiring int64
	require.NoError(t, db.Model(&planeMessage{}).Where("kind = ? AND expires_at IS NOT NULL", obsproto.KindKeyCancel).Count(&expiring).Error)
	assert.Zero(t, expiring, "a cancel expires")

	credential := core.newCredential(ControllerWorkload, "")
	got := func(conn *testPlane) []obsproto.Message {
		conn.fullCopy()
		msgs := []obsproto.Message{conn.next(), conn.next()}
		for i, msg := range msgs {
			require.Equal(t, obsproto.KindKeyCancel, msg.Kind)
			var body obsproto.KeyCancel
			require.NoError(t, json.Unmarshal(msg.Body, &body))
			assert.Equal(t, want[i], body)
		}
		return msgs
	}
	first := h.connect(t, credential, "q-0", true)
	unconfirmed := got(first)
	require.NoError(t, first.ws.Close())
	again := got(h.connect(t, credential, "q-0", true))
	assert.Equal(t, []string{unconfirmed[0].ID, unconfirmed[1].ID}, []string{again[0].ID, again[1].ID}, "an unconfirmed cancel is sent again")
}

// TestGatewayKeyMessagesGoToTheGatewaysPlane: a gateway key request and a cancel go to the plane that serves the gateway's organization, name that organization, and reach no other plane.
func TestGatewayKeyMessagesGoToTheGatewaysPlane(t *testing.T) {
	db := queueDB(t)
	core := &fakeCore{}
	k := newKeyRequests(db, 300*time.Millisecond, slog.New(slog.DiscardHandler))
	h := startHub(t, db, core, func(h *hub) {
		k.hub = h
		h.on(obsproto.KindKeySigned, k.signed)
	})
	shared := h.connect(t, core.newCredential(ControllerWorkload, ""), "q-1", true)
	shared.fullCopy()
	planeB, credential := addPlane(t, db, core, orgB)
	own := h.connect(t, credential, "q-0", true)
	assert.Equal(t, planeB, own.fullCopy().Plane)
	assert.Equal(t, obsproto.KindPlaneOrgs, own.next().Kind, "the plane's organizations changed as its owner moved onto it")
	moved := shared.next()
	assert.Equal(t, obsproto.KindKeyCancel, moved.Kind, "the shared plane cancels the gateway keys of the organization that left it")
	assert.JSONEq(t, `{"orgId":"`+orgB+`"}`, string(moved.Body))
	require.Eventually(t, func() bool {
		connected, err := seenConnected(context.Background(), h.db(), obsproto.SharedPlane, dbx.Now())
		return connected && err == nil
	}, 5*time.Second, 10*time.Millisecond)

	ctx := context.Background()
	_, err := k.GatewayKey(ctx, spankeyv1.GatewayKeyRequest{OrgID: orgA, GatewayID: gateway1})
	assert.ErrorIs(t, err, spankeyv1.ErrNoAnswer)
	require.NoError(t, k.CancelGatewayKeys(ctx, nil, spankeyv1.GatewayKeyCancel{OrgID: orgA, GatewayID: gateway1, KeyID: uuid.NewString()}))
	for _, kind := range []string{obsproto.KindKeySign, obsproto.KindKeyCancel, obsproto.KindKeyCancel} {
		msg := shared.next()
		assert.Equal(t, kind, msg.Kind)
		var named struct {
			OrgID string `json:"orgId"`
		}
		require.NoError(t, json.Unmarshal(msg.Body, &named))
		assert.Equal(t, orgA, named.OrgID, "a message doesn't name its organization")
	}
	own.quiet("another plane got a message about organization A's gateway")
	var kinds []string
	require.NoError(t, db.Model(&planeMessage{}).Where("plane_id = ?", planeB).Pluck("kind", &kinds).Error)
	assert.Equal(t, []string{obsproto.KindPlaneOrgs}, kinds)
}
