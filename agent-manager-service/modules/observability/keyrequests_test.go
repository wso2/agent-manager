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
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/config"
	ampdb "github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/spankeyv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

// IDs of the fake core's project and environment of each organization.
const (
	projectA = "b1000000-0000-4000-8000-000000000000"
	envA     = "e1000000-0000-4000-8000-000000000000"
	envB     = "e2000000-0000-4000-8000-000000000000"
)

// keysCore is a core with organization A's agent "bot" in project "shop",
// organization B's agent "other" in its project "shop", and each
// organization's default environment.
type keysCore struct{ modkit.CoreAPI }

func (keysCore) GetOrg(_ context.Context, orgID string) (modkit.Org, error) {
	switch orgID {
	case orgA:
		return modkit.Org{ID: orgA, Handle: "acme"}, nil
	case orgB:
		return modkit.Org{ID: orgB, Handle: "globex"}, nil
	}
	return modkit.Org{}, modkit.ErrNotFound
}

func (keysCore) GetAgentByName(_ context.Context, orgID, project, name string) (modkit.Agent, error) {
	switch {
	case orgID == orgA && project == "shop" && name == "bot":
		return modkit.Agent{ID: agent1, OrgID: orgA, ProjectID: projectA, ProjectName: "shop", Name: "bot"}, nil
	case orgID == orgB && project == "shop" && name == "other":
		return modkit.Agent{ID: agent2, OrgID: orgB, ProjectID: projectA, ProjectName: "shop", Name: "other"}, nil
	}
	return modkit.Agent{}, modkit.ErrNotFound
}

func (keysCore) GetEnvironmentByName(_ context.Context, orgID, name string) (modkit.Environment, error) {
	if name != "default" {
		return modkit.Environment{}, modkit.ErrNotFound
	}
	switch orgID {
	case orgA:
		return modkit.Environment{ID: envA, OrgID: orgA, Name: name}, nil
	case orgB:
		return modkit.Environment{ID: envB, OrgID: orgB, Name: name}, nil
	}
	return modkit.Environment{}, modkit.ErrNotFound
}

// newKeyRequests is the module's key requests on db with no hub: for what writes no message.
func newKeyRequests(db *gorm.DB, wait time.Duration, log *slog.Logger) keyRequests {
	return keyRequests{db: func() *gorm.DB { return db }, core: keysCore{}, log: log, wait: wait, poll: 10 * time.Millisecond}
}

// keysOn is one amp-api copy on db: its hub, served, and its key requests, waiting up to wait.
func keysOn(t *testing.T, db *gorm.DB, core *fakeCore, wait time.Duration, log *slog.Logger) (keyRequests, *testHub) {
	t.Helper()
	k := newKeyRequests(db, wait, log)
	h := startHub(t, db, core, func(h *hub) {
		k.hub = h
		h.on(obsproto.KindKeySigned, k.signed)
	})
	return k, h
}

// fakePlane stands in for observability-controller: it signs what a key.sign asks for with a key of its own, as the signer does, and confirms each key.cancel.
type fakePlane struct {
	key *ecdsa.PrivateKey
	// gatewayClaims and agentClaims, when set, change the claims of each gateway key and span key it signs.
	gatewayClaims func(jwt.MapClaims)
	agentClaims   func(jwt.MapClaims)
	mu            sync.Mutex
	signed        []string
	asked         []string
	cancels       []obsproto.KeyCancel
}

func newFakePlane(t *testing.T) *fakePlane {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	return &fakePlane{key: key}
}

// sign is the span key ask asks for.
func (p *fakePlane) sign(ask obsproto.KeySign) (string, error) {
	now := time.Now()
	claims := jwt.MapClaims{
		"iss": obsproto.KeyIssuer, "aud": obsproto.AgentKeyAudience, "sub": ask.Agent, "jti": uuid.NewString(),
		"iat": now.Unix(), "nbf": now.Unix(), "exp": now.Add(time.Duration(ask.LifetimeSeconds) * time.Second).Unix(),
		"org_id": ask.OrgID, "project_uid": ask.ProjectID, "agent_uid": ask.AgentID, "environment_uid": ask.EnvironmentID,
		"organization": ask.Organization, "project": ask.Project, "agent": ask.Agent,
	}
	if p.agentClaims != nil {
		p.agentClaims(claims)
	}
	tok, err := jwt.NewWithClaims(jwt.SigningMethodES256, claims).SignedString(p.key)
	if err != nil {
		return "", err
	}
	p.mu.Lock()
	p.signed = append(p.signed, tok)
	p.mu.Unlock()
	return tok, nil
}

// answer returns msg's key, sealed to the waiting call, then confirms msg.
func (p *fakePlane) answer(ws *websocket.Conn, msg obsproto.Message) error {
	var ask obsproto.KeySign
	if err := json.Unmarshal(msg.Body, &ask); err != nil {
		return err
	}
	p.mu.Lock()
	p.asked = append(p.asked, msg.ID)
	p.mu.Unlock()
	var tok string
	var err error
	if ask.Kind == obsproto.KeyKindGateway {
		tok, err = p.signGateway(msg.ID, ask)
	} else {
		tok, err = p.sign(ask)
	}
	if err != nil {
		return err
	}
	sealed, err := obsproto.Seal(ask.SealKey, msg.ID, []byte(tok))
	if err != nil {
		return err
	}
	body, err := json.Marshal(obsproto.KeySigned{ID: msg.ID, SealedKey: sealed})
	if err != nil {
		return err
	}
	for _, out := range []obsproto.Message{{Kind: obsproto.KindKeySigned, Body: body}, {ID: msg.ID, Kind: obsproto.KindConfirm}} {
		if err := ws.WriteJSON(out); err != nil {
			return err
		}
	}
	return nil
}

// serve opens the channel to h and answers every key.sign until the test ends.
func (p *fakePlane) serve(t *testing.T, h *testHub, credential string) {
	t.Helper()
	conn := h.connect(t, credential, "q-0", true)
	conn.fullCopy()
	done := make(chan error, 1)
	go func() {
		var failed error
		for msg := range conn.msgs {
			switch {
			case failed != nil:
			case msg.Kind == obsproto.KindKeySign:
				failed = p.answer(conn.ws, msg)
			case msg.Kind == obsproto.KindKeyCancel:
				failed = p.cancel(conn.ws, msg)
			}
		}
		done <- failed
	}()
	t.Cleanup(func() {
		_ = conn.ws.Close()
		assert.NoError(t, <-done, "the fake plane could not answer")
	})
}

// keys are the keys the plane signed so far.
func (p *fakePlane) keys() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.signed...)
}

// requests are the IDs of the key.sign messages the plane got so far.
func (p *fakePlane) requests() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.asked...)
}

func countKeyRequests(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	require.NoError(t, db.Model(&keyRequest{}).Count(&n).Error)
	return n
}

// TestSpanKeyThatRanOutOnItsWayIsRefused: a span key whose lifetime ended before it reached the waiting call is
// refused as too short, not returned.
func TestSpanKeyThatRanOutOnItsWayIsRefused(t *testing.T) {
	db := queueDB(t)
	core := &fakeCore{}
	k, h := keysOn(t, db, core, 5*time.Second, slog.New(slog.DiscardHandler))
	plane := newFakePlane(t)
	plane.agentClaims = func(c jwt.MapClaims) { c["exp"] = time.Now().Add(-time.Second).Unix() }
	plane.serve(t, h, core.newCredential(ControllerWorkload, ""))

	_, err := k.AgentKey(context.Background(), spankeyv1.AgentKeyRequest{OrgID: orgA, Project: "shop", Agent: "bot", Lifetime: time.Second})
	require.ErrorIs(t, err, spankeyv1.ErrInvalid)
	assert.Contains(t, err.Error(), "longer lifetime")
	require.Len(t, plane.keys(), 1)
	nothingLeft(t, db)
}

// nothingLeft fails when a key request or a message for the plane is still in the database.
func nothingLeft(t *testing.T, db *gorm.DB) {
	t.Helper()
	assert.Zero(t, countKeyRequests(t, db), "a key request is left")
	assert.Empty(t, waiting(t, db, obsproto.SharedPlane), "a message is left")
}

// TestSpanKeyComesBackThroughAnotherCopy: one amp-api copy writes the request and waits; the plane, connected to another copy on the same database, gets it over the channel and answers there; the waiting call gets the key, which names its agent, and nothing is left.
func TestSpanKeyComesBackThroughAnotherCopy(t *testing.T) {
	db := queueDB(t)
	core := &fakeCore{}
	discard := slog.New(slog.DiscardHandler)
	waitingCopy, _ := keysOn(t, db, core, 5*time.Second, discard)
	_, other := keysOn(t, db, core, 5*time.Second, discard)
	plane := newFakePlane(t)
	plane.serve(t, other, core.newCredential(ControllerWorkload, ""))

	key, err := waitingCopy.AgentKey(context.Background(), spankeyv1.AgentKeyRequest{
		OrgID: orgA, Project: "shop", Agent: "bot", Lifetime: time.Hour,
	})
	require.NoError(t, err)
	require.Len(t, plane.keys(), 1)
	assert.Equal(t, plane.keys()[0], key.Token)
	assert.WithinDuration(t, key.IssuedAt.Add(time.Hour), key.ExpiresAt, time.Second)
	claims := jwt.MapClaims{}
	_, err = jwt.Parse(key.Token, func(*jwt.Token) (any, error) { return &plane.key.PublicKey, nil }, jwt.WithValidMethods([]string{"ES256"}))
	require.NoError(t, err)
	_, _, err = jwt.NewParser().ParseUnverified(key.Token, claims)
	require.NoError(t, err)
	assert.Equal(t, orgA, claims["org_id"])
	assert.Equal(t, agent1, claims["agent_uid"])
	assert.Equal(t, envA, claims["environment_uid"])
	assert.Equal(t, "acme", claims["organization"])
	nothingLeft(t, db)
}

// TestSealedKeyOpensOnlyForTheWaitingCall: mid-flow, neither the request's row nor its message holds the key or anything that opens it: only the waiting call's pair and request ID do.
func TestSealedKeyOpensOnlyForTheWaitingCall(t *testing.T) {
	db := queueDB(t)
	core := &fakeCore{}
	k, h := keysOn(t, db, core, time.Second, slog.New(slog.DiscardHandler))
	ctx := context.Background()
	pair, err := obsproto.NewSealPair()
	require.NoError(t, err)
	row := waitingRow(orgA, dbx.Now())
	require.NoError(t, k.insert(ctx, row))
	ask := obsproto.KeySign{
		Kind: obsproto.KeyKindAgent, OrgID: orgA, ProjectID: projectA, AgentID: agent1, EnvironmentID: envA,
		Organization: "acme", Project: "shop", Agent: "bot", LifetimeSeconds: 3600, SealKey: pair.Public(),
	}
	require.NoError(t, h.queue(ctx, row.PlaneID, outbound{ID: row.ID, Kind: obsproto.KindKeySign, Body: ask, Expires: dbx.Now().Add(time.Minute)}))

	// The plane answers, and its confirmation is held back so the message stays to be read.
	conn := h.connect(t, core.newCredential(ControllerWorkload, ""), "q-0", true)
	conn.fullCopy()
	msg := conn.next()
	require.Equal(t, obsproto.KindKeySign, msg.Kind)
	require.Equal(t, row.ID, msg.ID)
	plane := newFakePlane(t)
	token, err := plane.sign(ask)
	require.NoError(t, err)
	sealed, err := obsproto.Seal(ask.SealKey, msg.ID, []byte(token))
	require.NoError(t, err)
	body, err := json.Marshal(obsproto.KeySigned{ID: msg.ID, SealedKey: sealed})
	require.NoError(t, err)
	conn.send(obsproto.Message{Kind: obsproto.KindKeySigned, Body: body})

	var stored keyRequest
	require.Eventually(t, func() bool {
		return db.Where("id = ?", row.ID).Take(&stored).Error == nil && stored.SealedKey != nil
	}, 5*time.Second, 10*time.Millisecond, "the sealed key never reached the row")
	var message planeMessage
	require.NoError(t, db.Where("id = ?", row.ID).Take(&message).Error)
	for _, part := range strings.Split(token, ".") {
		assert.NotContains(t, *stored.SealedKey, part, "the row holds a part of the key")
		assert.NotContains(t, message.Body, part, "the message holds a part of the key")
	}
	_, _, err = jwt.NewParser().ParseUnverified(*stored.SealedKey, jwt.MapClaims{})
	assert.Error(t, err, "the row holds a readable key")
	opened, err := pair.Open(row.ID, *stored.SealedKey)
	require.NoError(t, err)
	assert.Equal(t, token, string(opened))
	other, err := obsproto.NewSealPair()
	require.NoError(t, err)
	_, err = other.Open(row.ID, *stored.SealedKey)
	assert.Error(t, err, "another key pair opens it")
	_, err = pair.Open(uuid.NewString(), *stored.SealedKey)
	assert.Error(t, err, "it opens for another request")

	k.drop(ctx, row.ID)
	nothingLeft(t, db)
}

// TestNoPlaneMeansNoAnswer: with no plane connected the caller gets "didn't answer" within the wait, nothing is left in any table, and a plane that connects later is asked for nothing.
func TestNoPlaneMeansNoAnswer(t *testing.T) {
	db := queueDB(t)
	core := &fakeCore{}
	k, h := keysOn(t, db, core, 300*time.Millisecond, slog.New(slog.DiscardHandler))
	start := time.Now()
	_, err := k.AgentKey(context.Background(), spankeyv1.AgentKeyRequest{OrgID: orgA, Project: "shop", Agent: "bot"})
	assert.ErrorIs(t, err, spankeyv1.ErrNoAnswer)
	assert.Less(t, time.Since(start), 2*time.Second)
	nothingLeft(t, db)

	// A caller that gives up first also leaves nothing.
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	long, _ := keysOn(t, db, core, time.Minute, slog.New(slog.DiscardHandler))
	_, err = long.AgentKey(ctx, spankeyv1.AgentKeyRequest{OrgID: orgA, Project: "shop", Agent: "bot"})
	assert.ErrorIs(t, err, spankeyv1.ErrNoAnswer)
	nothingLeft(t, db)

	conn := h.connect(t, core.newCredential(ControllerWorkload, ""), "q-0", true)
	conn.fullCopy()
	conn.quiet("no call waits for a key")
}

// TestKeyRequestsAreChecked: the agent must be in the caller's organization's project, and the lifetime from a second to 10 years; a refused request writes nothing.
func TestKeyRequestsAreChecked(t *testing.T) {
	db := queueDB(t)
	k, _ := keysOn(t, db, &fakeCore{}, 100*time.Millisecond, slog.New(slog.DiscardHandler))
	ctx := context.Background()
	for name, tc := range map[string]struct {
		req  spankeyv1.AgentKeyRequest
		want error
	}{
		"another organization's agent": {spankeyv1.AgentKeyRequest{OrgID: orgA, Project: "shop", Agent: "other"}, spankeyv1.ErrNotFound},
		"another project":              {spankeyv1.AgentKeyRequest{OrgID: orgA, Project: "else", Agent: "bot"}, spankeyv1.ErrNotFound},
		"100 years":                    {spankeyv1.AgentKeyRequest{OrgID: orgA, Project: "shop", Agent: "bot", Lifetime: 100 * 365 * 24 * time.Hour}, spankeyv1.ErrInvalid},
		"a negative lifetime":          {spankeyv1.AgentKeyRequest{OrgID: orgA, Project: "shop", Agent: "bot", Lifetime: -time.Hour}, spankeyv1.ErrInvalid},
		"no organization":              {spankeyv1.AgentKeyRequest{Project: "shop", Agent: "bot"}, spankeyv1.ErrInvalid},
		"an unknown organization":      {spankeyv1.AgentKeyRequest{OrgID: orgC, Project: "shop", Agent: "bot"}, spankeyv1.ErrNotFound},
	} {
		_, err := k.AgentKey(ctx, tc.req)
		assert.ErrorIs(t, err, tc.want, name)
	}
	nothingLeft(t, db)
}

// TestWaitingRequestsAreCapped: an organization with the most waiting requests is told to try again; others, and requests older than a minute, don't count.
func TestWaitingRequestsAreCapped(t *testing.T) {
	db := queueDB(t)
	k, _ := keysOn(t, db, &fakeCore{}, 50*time.Millisecond, slog.New(slog.DiscardHandler))
	ctx := context.Background()
	add := func(org string, age time.Duration) {
		require.NoError(t, k.insert(ctx, waitingRow(org, dbx.Now().Add(-age))))
	}
	for range maxWaitingKeyRequests - 1 {
		add(orgA, 0)
	}
	add(orgA, 2*keyRequestMaxAge)
	req := spankeyv1.AgentKeyRequest{OrgID: orgA, Project: "shop", Agent: "bot"}
	_, err := k.AgentKey(ctx, req)
	assert.ErrorIs(t, err, spankeyv1.ErrNoAnswer, "one under the cap, counting no old request")
	add(orgA, 0)
	_, err = k.AgentKey(ctx, req)
	assert.ErrorIs(t, err, spankeyv1.ErrBusy)
	_, err = k.AgentKey(ctx, spankeyv1.AgentKeyRequest{OrgID: orgB, Project: "shop", Agent: "other"})
	assert.ErrorIs(t, err, spankeyv1.ErrNoAnswer, "another organization isn't held back")
	assert.Empty(t, waiting(t, db, obsproto.SharedPlane), "a refused or unanswered request left its message")
}

// TestWaitingRequestsAreCappedUnderLoad: 100 calls at once, through two copies of amp-api on one database, each opened as amp-api opens it, write no more than the cap.
func TestWaitingRequestsAreCappedUnderLoad(t *testing.T) {
	path := filepath.Join(t.TempDir(), "amp.db")
	var copies []keyRequests
	for range 2 {
		db, err := ampdb.Open(config.DatabaseConfig{Driver: config.DBDriverSQLite, SQLitePath: path}, config.DBServer{})
		require.NoError(t, err)
		t.Cleanup(func() {
			if sqlDB, err := db.DB(); err == nil {
				_ = sqlDB.Close()
			}
		})
		copies = append(copies, newKeyRequests(db, time.Second, slog.New(slog.DiscardHandler)))
	}
	migrate(t, copies[0].db())
	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		written  int
		busy     int
		failures []error
	)
	start := make(chan struct{})
	for i := range 100 {
		wg.Go(func() {
			<-start
			err := copies[i%2].insert(context.Background(), waitingRow(orgA, dbx.Now()))
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				written++
			case errors.Is(err, spankeyv1.ErrBusy):
				busy++
			default:
				failures = append(failures, err)
			}
		})
	}
	close(start)
	wg.Wait()
	require.Empty(t, failures)
	assert.Equal(t, maxWaitingKeyRequests, written)
	assert.Equal(t, 100-maxWaitingKeyRequests, busy)
	assert.Equal(t, int64(maxWaitingKeyRequests), countKeyRequests(t, copies[1].db()))
}

// waitingRow is a request of org's, written at created, for the shared plane.
func waitingRow(org string, created time.Time) keyRequest {
	return keyRequest{ID: uuid.NewString(), OrgID: org, PlaneID: obsproto.SharedPlane, CreatedAt: created}
}

// TestSignedKeyIsKeptOnceFromItsOwnPlane: a request takes one sealed key, from the plane it was sent to only; anything else a plane sends as an answer is refused and changes no row.
func TestSignedKeyIsKeptOnceFromItsOwnPlane(t *testing.T) {
	db := queueDB(t)
	k := newKeyRequests(db, time.Second, slog.New(slog.DiscardHandler))
	ctx := context.Background()
	row := waitingRow(orgA, dbx.Now())
	require.NoError(t, k.insert(ctx, row))
	pair, err := obsproto.NewSealPair()
	require.NoError(t, err)
	seal := func(key string) string {
		sealed, err := obsproto.Seal(pair.Public(), row.ID, []byte(key))
		require.NoError(t, err)
		return sealed
	}
	answer := func(plane, id, sealed string) error {
		body, err := json.Marshal(obsproto.KeySigned{ID: id, SealedKey: sealed})
		require.NoError(t, err)
		return k.signed(ctx, &planeConn{plane: plane}, obsproto.Message{Kind: obsproto.KindKeySigned, Body: body})
	}
	stored := func() *string {
		var got keyRequest
		require.NoError(t, db.Where("id = ?", row.ID).Take(&got).Error)
		return got.SealedKey
	}

	assert.Error(t, answer(obsproto.SharedPlane, row.ID, ""), "no sealed key")
	assert.Error(t, answer(obsproto.SharedPlane, row.ID, "not base64url!"))
	assert.Error(t, answer(obsproto.SharedPlane, "not-an-id", seal("first")))
	assert.Error(t, k.signed(ctx, &planeConn{plane: obsproto.SharedPlane}, obsproto.Message{Kind: obsproto.KindKeySigned, Body: []byte(`"x"`)}))
	assert.NoError(t, answer(orgB, row.ID, seal("other")), "another plane's answer is dropped")
	assert.NoError(t, answer(obsproto.SharedPlane, uuid.NewString(), seal("unknown")), "an answer nobody waits for is dropped")
	assert.Nil(t, stored(), "an answer that is not the request's plane's was kept")

	require.NoError(t, answer(obsproto.SharedPlane, row.ID, seal("first")))
	require.NoError(t, answer(obsproto.SharedPlane, row.ID, seal("second")))
	sealed := stored()
	require.NotNil(t, sealed)
	opened, err := pair.Open(row.ID, *sealed)
	require.NoError(t, err)
	assert.Equal(t, "first", string(opened), "a second answer replaced the first")
}

// TestKeySignIsNotSentOnceItsCallGaveUp: a key.sign whose wait has ended is not counted as waiting, and is dropped unsent when the plane connects.
func TestKeySignIsNotSentOnceItsCallGaveUp(t *testing.T) {
	db := queueDB(t)
	core := &fakeCore{}
	_, h := keysOn(t, db, core, time.Second, slog.New(slog.DiscardHandler))
	ctx := context.Background()
	id := uuid.NewString()
	require.NoError(t, h.queue(ctx, obsproto.SharedPlane, outbound{
		ID: id, Kind: obsproto.KindKeySign, Body: obsproto.KeySign{Kind: obsproto.KeyKindAgent}, Expires: dbx.Now().Add(-time.Second),
	}))
	assert.Equal(t, channelNotConnected, channelHealth(ctx, db, time.Now()), "health counts no message whose wait has ended")
	conn := h.connect(t, core.newCredential(ControllerWorkload, ""), "q-0", true)
	conn.fullCopy()
	conn.quiet("the call's wait has ended")
	require.Eventually(t, func() bool { return len(waiting(t, db, obsproto.SharedPlane)) == 0 }, 5*time.Second, 10*time.Millisecond)
}

// spanKeyCall calls the span key route as organization org.
func spanKeyCall(k keyRequests, org, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	r.SetPathValue("agentName", strings.Split(strings.TrimPrefix(path, "/observability/agents/"), "/")[0])
	r = r.WithContext(modkit.WithOrgID(r.Context(), org))
	w := httptest.NewRecorder()
	k.createSpanKey(w, r)
	return w
}

// TestSpanKeyRoute: the route answers the key as the core's agent key route does, for the caller's organization only; the body names only the lifetime, errors say what to do, and no key or credential is logged.
func TestSpanKeyRoute(t *testing.T) {
	db := queueDB(t)
	core := &fakeCore{}
	var logs lockedBuffer
	k, h := keysOn(t, db, core, 300*time.Millisecond, slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))

	w := spanKeyCall(k, orgA, "/observability/agents/bot/span-key?project=shop", "")
	assert.Equal(t, http.StatusServiceUnavailable, w.Code, "no plane")
	assert.Contains(t, w.Body.String(), "didn't answer")
	assert.Equal(t, "5", w.Header().Get("Retry-After"))
	nothingLeft(t, db)

	plane := newFakePlane(t)
	credential := core.newCredential(ControllerWorkload, "")
	plane.serve(t, h, credential)
	w = spanKeyCall(k, orgA, "/observability/agents/bot/span-key?project=shop", `{"expires_in":"720h"}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var resp spanKeyResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, "Bearer", resp.TokenType)
	assert.Equal(t, int64(720*3600), resp.ExpiresAt-resp.IssuedAt)
	assert.Equal(t, "no-store", w.Header().Get("Cache-Control"))
	signed := plane.keys()
	require.Len(t, signed, 1)
	assert.Equal(t, signed[0], resp.Token)
	assert.Len(t, plane.requests(), 1, "the call that got no answer reached the plane later")

	for name, tc := range map[string]struct {
		org, path, body string
		want            int
	}{
		"no project":                   {orgA, "/observability/agents/bot/span-key", "", http.StatusBadRequest},
		"another organization's agent": {orgA, "/observability/agents/other/span-key?project=shop", "", http.StatusNotFound},
		"a body naming the organization": {
			orgA, "/observability/agents/bot/span-key?project=shop",
			`{"org_id":"` + orgB + `"}`, http.StatusBadRequest,
		},
		"a body naming a claim": {orgA, "/observability/agents/bot/span-key?project=shop", `{"agent_uid":"` + agent2 + `"}`, http.StatusBadRequest},
		"100 years":             {orgA, "/observability/agents/bot/span-key?project=shop", `{"expires_in":"876000h"}`, http.StatusBadRequest},
		"a bad lifetime":        {orgA, "/observability/agents/bot/span-key?project=shop", `{"expires_in":"soon"}`, http.StatusBadRequest},
		"an unknown organization": {
			"0d000000-0000-4000-8000-000000000000",
			"/observability/agents/bot/span-key?project=shop", "", http.StatusNotFound,
		},
	} {
		w := spanKeyCall(k, tc.org, tc.path, tc.body)
		assert.Equal(t, tc.want, w.Code, name+": "+w.Body.String())
	}
	nothingLeft(t, db)

	// An organization with every slot taken is told to try again.
	for range maxWaitingKeyRequests {
		require.NoError(t, k.insert(context.Background(), waitingRow(orgA, dbx.Now())))
	}
	w = spanKeyCall(k, orgA, "/observability/agents/bot/span-key?project=shop", "")
	assert.Equal(t, http.StatusTooManyRequests, w.Code, w.Body.String())
	assert.Equal(t, "5", w.Header().Get("Retry-After"))
	require.NoError(t, db.Where("org_id = ?", orgA).Delete(&keyRequest{}).Error)

	for _, out := range []string{logs.String(), h.logs.String()} {
		require.NotEmpty(t, out)
		assert.NotContains(t, out, resp.Token, "the key is logged")
		for _, part := range strings.Split(resp.Token, ".") {
			assert.NotContains(t, out, part, "a part of the key is logged")
		}
		assert.NotContains(t, out, credential, "the credential is logged")
		assert.NotContains(t, out, strings.Split(credential, ".")[1], "the credential's secret is logged")
	}
}
