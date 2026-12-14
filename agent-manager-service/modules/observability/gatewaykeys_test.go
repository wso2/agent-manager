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
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/spankeyv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

// gateway1 is a gateway of organization A.
const gateway1 = "91000000-0000-4000-8000-000000000000"

// signGateway is the gateway key task asks for, named after it, with claims
// changed by edit.
func (p *fakePlane) signGateway(t *testing.T, task obsproto.KeyTask, edit func(jwt.MapClaims)) string {
	t.Helper()
	now := time.Now()
	claims := jwt.MapClaims{
		"iss": obsproto.GatewayKeyIssuer, "aud": obsproto.GatewayKeyAudience, "sub": task.GatewayID, "org_id": task.OrgID,
		"jti": task.ID, "iat": now.Unix(), "nbf": now.Unix(), "exp": now.Add(time.Hour).Unix(),
	}
	if edit != nil {
		edit(claims)
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodES256, claims)
	tok.Header["kid"] = task.ID
	signed, err := tok.SignedString(p.key)
	require.NoError(t, err)
	p.mu.Lock()
	p.signed = append(p.signed, signed)
	p.mu.Unlock()
	return signed
}

// answerGateways leases through k and answers each task once: a gateway key
// signed with edit's claims, or a cancel confirmed; it returns the cancels.
func (p *fakePlane) answerGateways(t *testing.T, k keyRequests, edit func(jwt.MapClaims)) []obsproto.KeyTask {
	t.Helper()
	var cancels []obsproto.KeyTask
	for _, task := range leasedKeys(t, callKeys(k.lease, QueryWorkload, obsproto.LeaseRequest{Max: 10})) {
		done := obsproto.KeyDoneRequest{ID: task.ID, LeaseID: task.LeaseID}
		if task.Kind == obsproto.KeyKindGatewayCancel {
			cancels = append(cancels, task)
		} else {
			sealed, err := obsproto.Seal(task.SealKey, task.ID, []byte(p.signGateway(t, task, edit)))
			require.NoError(t, err)
			done.SealedKey = sealed
		}
		w := callKeys(k.done, QueryWorkload, done)
		require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
	}
	return cancels
}

// serveGateways answers k's gateway key requests with edit's claims until the test ends.
func (p *fakePlane) serveGateways(t *testing.T, k keyRequests, edit func(jwt.MapClaims)) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		for ctx.Err() == nil {
			p.answerGateways(t, k, edit)
			time.Sleep(10 * time.Millisecond)
		}
	}()
	t.Cleanup(func() { cancel(); <-done })
}

// keyRows are the table's rows, oldest first.
func keyRows(t *testing.T, db *gorm.DB) []keyRequest {
	t.Helper()
	var rows []keyRequest
	require.NoError(t, db.Order("created_at, id").Find(&rows).Error)
	return rows
}

// TestGatewayKeyComesBackNamedAfterItsRequest: the waiting call gets a
// gateway key for its gateway and organization, with the gateway issuer and
// audience, whose ID and key ID are the request's; the row is gone and
// nothing is cancelled.
func TestGatewayKeyComesBackNamedAfterItsRequest(t *testing.T) {
	db := queueDB(t)
	var logs bytes.Buffer
	k := newKeyRequests(db, 5*time.Second, slog.New(slog.NewJSONHandler(&logs, nil)))
	plane := newFakePlane(t)
	plane.serveGateways(t, newKeyRequests(db, 5*time.Second, slog.New(slog.DiscardHandler)), nil)

	key, err := k.GatewayKey(context.Background(), spankeyv1.GatewayKeyRequest{OrgID: orgA, GatewayID: gateway1})
	require.NoError(t, err)
	require.Len(t, plane.keys(), 1)
	assert.Equal(t, plane.keys()[0], key.Token)
	claims := jwt.MapClaims{}
	parsed, err := jwt.ParseWithClaims(key.Token, claims, func(*jwt.Token) (any, error) { return &plane.key.PublicKey, nil },
		jwt.WithValidMethods([]string{"ES256"}), jwt.WithIssuer(obsproto.GatewayKeyIssuer), jwt.WithAudience(obsproto.GatewayKeyAudience))
	require.NoError(t, err)
	assert.Equal(t, gateway1, claims["sub"])
	assert.Equal(t, orgA, claims["org_id"])
	assert.Equal(t, key.ID, claims["jti"])
	assert.Equal(t, key.ID, parsed.Header["kid"])
	assert.WithinDuration(t, time.Now(), key.IssuedAt, 5*time.Second)
	assert.Empty(t, keyRows(t, db), "the row is deleted once the key is read")
	assert.NotContains(t, logs.String(), strings.Split(key.Token, ".")[2], "the key is logged")
}

// TestGatewayKeyThatNamesAnythingElseIsRefusedAndCancelled: a key with
// another gateway, organization, issuer, audience or ID is refused, and a
// cancel of the key the request named is queued, since the plane kept its
// public half.
func TestGatewayKeyThatNamesAnythingElseIsRefusedAndCancelled(t *testing.T) {
	for name, edit := range map[string]func(jwt.MapClaims){
		"another gateway":      func(c jwt.MapClaims) { c["sub"] = uuid.NewString() },
		"another organization": func(c jwt.MapClaims) { c["org_id"] = orgB },
		"the agent issuer":     func(c jwt.MapClaims) { c["iss"] = obsproto.AgentKeyIssuer },
		"no audience":          func(c jwt.MapClaims) { delete(c, "aud") },
		"another ID":           func(c jwt.MapClaims) { c["jti"] = uuid.NewString() },
	} {
		t.Run(name, func(t *testing.T) {
			db := queueDB(t)
			k := newKeyRequests(db, 5*time.Second, slog.New(slog.DiscardHandler))
			plane := newFakePlane(t)
			plane.serveGateways(t, k, edit)
			_, err := k.GatewayKey(context.Background(), spankeyv1.GatewayKeyRequest{OrgID: orgA, GatewayID: gateway1})
			require.Error(t, err)
			assert.NotErrorIs(t, err, spankeyv1.ErrNoAnswer)
			rows := keyRows(t, db)
			require.Len(t, rows, 1, "the request is gone and one cancel is queued")
			assert.Equal(t, obsproto.KeyKindGatewayCancel, rows[0].Kind)
			assert.Equal(t, orgA, rows[0].OrgID)
			assert.Equal(t, gateway1, string(rows[0].GatewayID))
		})
	}
}

// TestGatewayKeyWithNoPlaneLeavesNothing: with no plane the call gets "didn't
// answer" and leaves no row: a request never leased has no key to cancel.
func TestGatewayKeyWithNoPlaneLeavesNothing(t *testing.T) {
	db := queueDB(t)
	k := newKeyRequests(db, 300*time.Millisecond, slog.New(slog.DiscardHandler))
	_, err := k.GatewayKey(context.Background(), spankeyv1.GatewayKeyRequest{OrgID: orgA, GatewayID: gateway1})
	assert.ErrorIs(t, err, spankeyv1.ErrNoAnswer)
	assert.Empty(t, keyRows(t, db))
}

// TestGatewayKeyLeasedButNotReadIsCancelled: a request the plane leased but
// whose key nobody read, because the wait ran out first, is replaced by a
// cancel of the key it named, which stays past the minute requests are kept.
func TestGatewayKeyLeasedButNotReadIsCancelled(t *testing.T) {
	db := queueDB(t)
	k := newKeyRequests(db, 300*time.Millisecond, slog.New(slog.DiscardHandler))
	leased := make(chan []obsproto.KeyTask, 1)
	go func() {
		for {
			tasks := leasedKeys(t, callKeys(k.lease, QueryWorkload, obsproto.LeaseRequest{Max: 10}))
			if len(tasks) > 0 {
				leased <- tasks
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	_, err := k.GatewayKey(context.Background(), spankeyv1.GatewayKeyRequest{OrgID: orgA, GatewayID: gateway1})
	assert.ErrorIs(t, err, spankeyv1.ErrNoAnswer)
	tasks := <-leased
	require.Len(t, tasks, 1)
	assert.Equal(t, obsproto.KeyKindGateway, tasks[0].Kind)

	rows := keyRows(t, db)
	require.Len(t, rows, 1)
	assert.Equal(t, obsproto.KeyKindGatewayCancel, rows[0].Kind)
	assert.Equal(t, tasks[0].ID, string(rows[0].KeyID), "the cancel names the key the request would have made")
	require.NoError(t, db.Model(&keyRequest{}).Where("id = ?", rows[0].ID).Update("created_at", dbx.Now().Add(-time.Hour)).Error)
	cancels := leasedKeys(t, callKeys(k.lease, QueryWorkload, obsproto.LeaseRequest{Max: 10}))
	require.Len(t, cancels, 1, "an hour-old cancel is still leased")
	assert.Equal(t, tasks[0].ID, cancels[0].KeyID)
}

// TestGatewayKeyCancelsWaitForAPlane: cancels are leased with their gateway
// and key, stay until a plane confirms them, aren't capped and take no
// waiting request's slot; a confirm with a key, or a key returned without
// one, is refused; and a cancel in a transaction that rolls back is never
// queued.
func TestGatewayKeyCancelsWaitForAPlane(t *testing.T) {
	db := queueDB(t)
	k := newKeyRequests(db, 50*time.Millisecond, slog.New(slog.DiscardHandler))
	ctx := context.Background()
	key := uuid.NewString()
	require.NoError(t, k.CancelGatewayKeys(ctx, nil, spankeyv1.GatewayKeyCancel{OrgID: orgA, GatewayID: gateway1, KeyID: key}))
	for range maxWaitingKeyRequests + 5 {
		require.NoError(t, k.CancelGatewayKeys(ctx, nil, spankeyv1.GatewayKeyCancel{OrgID: orgA, GatewayID: gateway1}))
	}
	rolledBack := errors.New("rolled back")
	err := db.Transaction(func(tx *gorm.DB) error {
		require.NoError(t, k.CancelGatewayKeys(ctx, tx, spankeyv1.GatewayKeyCancel{OrgID: orgB, GatewayID: gateway1}))
		return rolledBack
	})
	require.ErrorIs(t, err, rolledBack)
	for _, row := range keyRows(t, db) {
		assert.Equal(t, orgA, row.OrgID, "a rolled back cancel is queued")
		assert.GreaterOrEqual(t, row.Slot, maxWaitingKeyRequests)
	}
	require.NoError(t, k.insert(ctx, waitingRow(orgA, dbx.Now())), "cancels take no waiting request's slot")
	require.NoError(t, db.Model(&keyRequest{}).Where("kind = ?", obsproto.KeyKindGatewayCancel).
		Update("created_at", dbx.Now().Add(-time.Hour)).Error)

	for name, c := range map[string]spankeyv1.GatewayKeyCancel{
		"no organization": {GatewayID: gateway1}, "no gateway": {OrgID: orgA}, "a key that is no ID": {OrgID: orgA, GatewayID: gateway1, KeyID: "k"},
	} {
		assert.ErrorIs(t, k.CancelGatewayKeys(ctx, nil, c), spankeyv1.ErrInvalid, name)
	}
	_, err = k.GatewayKey(ctx, spankeyv1.GatewayKeyRequest{OrgID: orgA, GatewayID: "gw"})
	assert.ErrorIs(t, err, spankeyv1.ErrInvalid)

	var cancels, agents []obsproto.KeyTask
	for {
		tasks := leasedKeys(t, callKeys(k.lease, QueryWorkload, obsproto.LeaseRequest{Max: 10}))
		if len(tasks) == 0 {
			break
		}
		for _, task := range tasks {
			if task.Kind == obsproto.KeyKindGatewayCancel {
				cancels = append(cancels, task)
			} else {
				agents = append(agents, task)
			}
		}
	}
	require.Len(t, cancels, maxWaitingKeyRequests+6, "every cancel, however old")
	require.Len(t, agents, 1)
	named := 0
	for _, c := range cancels {
		assert.Equal(t, []string{orgA, gateway1}, []string{c.OrgID, c.GatewayID})
		assert.Empty(t, c.SealKey+c.AgentID+c.ProjectID+c.EnvironmentID)
		if c.KeyID != "" {
			assert.Equal(t, key, c.KeyID)
			named++
		}
	}
	assert.Equal(t, 1, named, "one cancel names its key; the others cancel all the gateway's keys")

	assert.Equal(t, http.StatusConflict, callKeys(k.done, QueryWorkload,
		obsproto.KeyDoneRequest{ID: cancels[0].ID, LeaseID: cancels[0].LeaseID, SealedKey: "AA"}).Code, "a key for a cancel")
	assert.Equal(t, http.StatusConflict, callKeys(k.done, QueryWorkload,
		obsproto.KeyDoneRequest{ID: agents[0].ID, LeaseID: agents[0].LeaseID}).Code, "a waiting request confirmed with no key")
	for _, c := range cancels {
		assert.Equal(t, http.StatusNoContent, callKeys(k.done, QueryWorkload, obsproto.KeyDoneRequest{ID: c.ID, LeaseID: c.LeaseID}).Code)
	}
	assert.Equal(t, http.StatusConflict, callKeys(k.done, QueryWorkload,
		obsproto.KeyDoneRequest{ID: cancels[0].ID, LeaseID: cancels[0].LeaseID}).Code, "confirmed twice")
	rows := keyRows(t, db)
	require.Len(t, rows, 1, "only the waiting request is left")
	assert.Equal(t, obsproto.KeyKindAgent, rows[0].Kind)
}

// TestCancelledGatewayKeyLeaseRunsOut: a cancel whose lease ran out is not
// confirmed, and is leased again.
func TestCancelledGatewayKeyLeaseRunsOut(t *testing.T) {
	db := queueDB(t)
	k := newKeyRequests(db, 50*time.Millisecond, slog.New(slog.DiscardHandler))
	require.NoError(t, k.CancelGatewayKeys(context.Background(), nil, spankeyv1.GatewayKeyCancel{OrgID: orgA, GatewayID: gateway1}))
	first := leasedKeys(t, callKeys(k.lease, QueryWorkload, obsproto.LeaseRequest{Max: 10}))
	require.Len(t, first, 1)
	require.NoError(t, db.Model(&keyRequest{}).Where("id = ?", first[0].ID).Update("claimed_until", time.Now().UTC().Add(-time.Second)).Error)
	assert.Equal(t, http.StatusConflict, callKeys(k.done, QueryWorkload, obsproto.KeyDoneRequest{ID: first[0].ID, LeaseID: first[0].LeaseID}).Code)
	again := leasedKeys(t, callKeys(k.lease, QueryWorkload, obsproto.LeaseRequest{Max: 10}))
	require.Len(t, again, 1)
	assert.Equal(t, first[0].ID, again[0].ID)
	assert.Equal(t, http.StatusNoContent, callKeys(k.done, QueryWorkload, obsproto.KeyDoneRequest{ID: again[0].ID, LeaseID: again[0].LeaseID}).Code)
	assert.Empty(t, keyRows(t, db))
}
