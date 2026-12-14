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

// newKeyRequests is the module's key requests on db, waiting up to wait.
func newKeyRequests(db *gorm.DB, wait time.Duration, log *slog.Logger) keyRequests {
	return keyRequests{db: func() *gorm.DB { return db }, core: keysCore{}, log: log, wait: wait, poll: 10 * time.Millisecond}
}

// callKeys runs h as observability-query, or as another caller when wl isn't it.
func callKeys(h http.HandlerFunc, wl string, body any) *httptest.ResponseRecorder {
	b, _ := json.Marshal(body)
	r := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(b))
	if wl != "-" {
		r = r.WithContext(modkit.WithWorkload(r.Context(), modkit.Workload{Module: Name, Name: wl, Scopes: []string{obsproto.ScopeKeysSign}}))
	}
	w := httptest.NewRecorder()
	h(w, r)
	return w
}

func leasedKeys(t *testing.T, w *httptest.ResponseRecorder) []obsproto.KeyTask {
	t.Helper()
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var resp obsproto.KeyLeaseResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	return resp.Tasks
}

// fakePlane stands in for observability-query: it signs what a task names
// with a key of its own, as the signer does.
type fakePlane struct {
	key    *ecdsa.PrivateKey
	mu     sync.Mutex
	signed []string
}

func newFakePlane(t *testing.T) *fakePlane {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	return &fakePlane{key: key}
}

// sign is the span key task asks for.
func (p *fakePlane) sign(t *testing.T, task obsproto.KeyTask) string {
	t.Helper()
	now := time.Now()
	tok, err := jwt.NewWithClaims(jwt.SigningMethodES256, jwt.MapClaims{
		"iss": obsproto.AgentKeyIssuer, "sub": task.Agent, "jti": uuid.NewString(),
		"iat": now.Unix(), "nbf": now.Unix(), "exp": now.Add(time.Duration(task.LifetimeSeconds) * time.Second).Unix(),
		"org_id": task.OrgID, "project_uid": task.ProjectID, "component_uid": task.AgentID, "environment_uid": task.EnvironmentID,
		"organization": task.Organization, "project": task.Project, "agent": task.Agent,
	}).SignedString(p.key)
	require.NoError(t, err)
	p.mu.Lock()
	p.signed = append(p.signed, tok)
	p.mu.Unlock()
	return tok
}

// answer leases through k and returns each task's key, sealed, once.
func (p *fakePlane) answer(t *testing.T, k keyRequests) int {
	t.Helper()
	tasks := leasedKeys(t, callKeys(k.lease, QueryWorkload, obsproto.LeaseRequest{Max: 10}))
	for _, task := range tasks {
		sealed, err := obsproto.Seal(task.SealKey, task.ID, []byte(p.sign(t, task)))
		require.NoError(t, err)
		w := callKeys(k.done, QueryWorkload, obsproto.KeyDoneRequest{ID: task.ID, LeaseID: task.LeaseID, SealedKey: sealed})
		require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
	}
	return len(tasks)
}

// serve answers k's key requests until the test ends.
func (p *fakePlane) serve(t *testing.T, k keyRequests) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		for ctx.Err() == nil {
			p.answer(t, k)
			time.Sleep(10 * time.Millisecond)
		}
	}()
	t.Cleanup(func() { cancel(); <-done })
}

// keys are the keys the plane signed so far.
func (p *fakePlane) keys() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.signed...)
}

func countKeyRequests(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	require.NoError(t, db.Model(&keyRequest{}).Count(&n).Error)
	return n
}

// TestSpanKeyComesBackThroughAnotherCopy: one copy of amp-api writes the
// request and waits; the plane leases it and returns the key through
// another copy on the same database; the waiting call gets the key, which
// names its agent and the organization handle the module looked up, and the
// row is gone.
func TestSpanKeyComesBackThroughAnotherCopy(t *testing.T) {
	db := queueDB(t)
	waiting := newKeyRequests(db, 5*time.Second, slog.New(slog.DiscardHandler))
	other := newKeyRequests(db, 5*time.Second, slog.New(slog.DiscardHandler))
	plane := newFakePlane(t)
	plane.serve(t, other)

	key, err := waiting.AgentKey(context.Background(), spankeyv1.AgentKeyRequest{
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
	assert.Equal(t, agent1, claims["component_uid"])
	assert.Equal(t, envA, claims["environment_uid"])
	assert.Equal(t, "acme", claims["organization"])
	assert.Zero(t, countKeyRequests(t, db), "the row is deleted once the key is read")
}

// TestSealedKeyOpensOnlyForTheWaitingCall: mid-flow, the row holds the key
// sealed: not the key, nor anything another key pair or request opens.
func TestSealedKeyOpensOnlyForTheWaitingCall(t *testing.T) {
	db := queueDB(t)
	k := newKeyRequests(db, time.Second, slog.New(slog.DiscardHandler))
	pair, err := obsproto.NewSealPair()
	require.NoError(t, err)
	row := keyRequest{
		ID: uuid.NewString(), Kind: obsproto.KeyKindAgent, OrgID: orgA, ProjectID: projectA, AgentID: agent1, EnvironmentID: envA,
		Organization: "acme", Project: "shop", Agent: "bot", LifetimeSeconds: 3600, SealKey: pair.Public(), CreatedAt: dbx.Now(),
	}
	require.NoError(t, k.insert(context.Background(), row))
	plane := newFakePlane(t)
	require.Equal(t, 1, plane.answer(t, k))

	var stored keyRequest
	require.NoError(t, db.Where("id = ?", row.ID).Take(&stored).Error)
	require.NotNil(t, stored.SealedKey)
	token := plane.keys()[0]
	for _, part := range strings.Split(token, ".") {
		assert.NotContains(t, *stored.SealedKey, part, "the row holds a part of the key")
	}
	opened, err := pair.Open(row.ID, *stored.SealedKey)
	require.NoError(t, err)
	assert.Equal(t, token, string(opened))
	other, err := obsproto.NewSealPair()
	require.NoError(t, err)
	_, err = other.Open(row.ID, *stored.SealedKey)
	assert.Error(t, err, "another key pair opens it")
	_, err = pair.Open(uuid.NewString(), *stored.SealedKey)
	assert.Error(t, err, "it opens for another request")
}

// TestNoPlaneMeansNoAnswer: with no plane leasing, the caller gets "didn't
// answer" within the wait, and the row is gone.
func TestNoPlaneMeansNoAnswer(t *testing.T) {
	db := queueDB(t)
	k := newKeyRequests(db, 300*time.Millisecond, slog.New(slog.DiscardHandler))
	start := time.Now()
	_, err := k.AgentKey(context.Background(), spankeyv1.AgentKeyRequest{OrgID: orgA, Project: "shop", Agent: "bot"})
	assert.ErrorIs(t, err, spankeyv1.ErrNoAnswer)
	assert.Less(t, time.Since(start), 2*time.Second)
	assert.Zero(t, countKeyRequests(t, db))

	// A caller that gives up first also leaves no row.
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err = newKeyRequests(db, time.Minute, slog.New(slog.DiscardHandler)).AgentKey(ctx,
		spankeyv1.AgentKeyRequest{OrgID: orgA, Project: "shop", Agent: "bot"})
	assert.ErrorIs(t, err, spankeyv1.ErrNoAnswer)
	assert.Zero(t, countKeyRequests(t, db))
}

// TestKeyRequestsAreChecked: the agent must be in the caller's
// organization's project, and the lifetime from a second to 10 years; a
// refused request writes no row.
func TestKeyRequestsAreChecked(t *testing.T) {
	db := queueDB(t)
	k := newKeyRequests(db, 100*time.Millisecond, slog.New(slog.DiscardHandler))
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
	assert.Zero(t, countKeyRequests(t, db))
}

// TestWaitingRequestsAreCapped: an organization with the most waiting
// requests is told to try again; others, and requests older than a minute,
// don't count.
func TestWaitingRequestsAreCapped(t *testing.T) {
	db := queueDB(t)
	k := newKeyRequests(db, 50*time.Millisecond, slog.New(slog.DiscardHandler))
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
}

// TestWaitingRequestsAreCappedUnderLoad: 100 calls at once, through two
// copies of amp-api on one database, each opened as amp-api opens it, write
// no more than the cap.
func TestWaitingRequestsAreCappedUnderLoad(t *testing.T) {
	path := filepath.Join(t.TempDir(), "amp.db")
	var copies []keyRequests
	for range 2 {
		db, err := ampdb.Open(config.DatabaseConfig{Driver: config.DBDriverSQLite, SQLitePath: path}, config.POSTGRESQL{})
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

// waitingRow is a request of org's agent, written at created.
func waitingRow(org string, created time.Time) keyRequest {
	return keyRequest{
		ID: uuid.NewString(), Kind: obsproto.KeyKindAgent, OrgID: org, ProjectID: projectA, AgentID: agent1, EnvironmentID: envA,
		Organization: "x", Project: "shop", Agent: "bot", LifetimeSeconds: 60, SealKey: "k", CreatedAt: created,
	}
}

// TestKeyLeaseAndDone: only observability-query leases and returns keys; a
// request is held by one lease at a time and takes one key, whoever returns
// it and however often, and never after its lease ran out; requests older
// than a minute are dropped.
func TestKeyLeaseAndDone(t *testing.T) {
	db := queueDB(t)
	k := newKeyRequests(db, time.Second, slog.New(slog.DiscardHandler))
	pair, err := obsproto.NewSealPair()
	require.NoError(t, err)
	fresh := keyRequest{
		ID: uuid.NewString(), Kind: obsproto.KeyKindAgent, OrgID: orgA, ProjectID: projectA, AgentID: agent1, EnvironmentID: envA,
		Organization: "acme", Project: "shop", Agent: "bot", LifetimeSeconds: 3600, SealKey: pair.Public(), CreatedAt: dbx.Now(),
	}
	old := fresh
	old.ID, old.Slot, old.CreatedAt = uuid.NewString(), 1, dbx.Now().Add(-2*keyRequestMaxAge)
	require.NoError(t, db.Create(&fresh).Error)
	require.NoError(t, db.Create(&old).Error)

	for name, wl := range map[string]string{"a token from IssueToken": "", "another workload": "other-workload", "no workload": "-"} {
		assert.Equal(t, http.StatusForbidden, callKeys(k.lease, wl, obsproto.LeaseRequest{Max: 1}).Code, name)
		assert.Equal(t, http.StatusForbidden, callKeys(k.done, wl, obsproto.KeyDoneRequest{ID: fresh.ID, LeaseID: "x", SealedKey: "AA"}).Code, name)
	}
	assert.Equal(t, http.StatusBadRequest, callKeys(k.lease, QueryWorkload, "max").Code)
	assert.Equal(t, http.StatusBadRequest, callKeys(k.done, QueryWorkload, obsproto.KeyDoneRequest{ID: fresh.ID, LeaseID: "x"}).Code, "no sealed key")
	assert.Equal(t, http.StatusBadRequest, callKeys(k.done, QueryWorkload, obsproto.KeyDoneRequest{ID: fresh.ID, LeaseID: "x", SealedKey: "not base64url!"}).Code)

	first := leasedKeys(t, callKeys(k.lease, QueryWorkload, obsproto.LeaseRequest{Max: 10}))
	require.Len(t, first, 1, "the old request is dropped, not leased")
	task := first[0]
	assert.Equal(t, fresh.ID, task.ID)
	assert.Equal(t, obsproto.KeyKindAgent, task.Kind)
	assert.Equal(t, []string{orgA, projectA, agent1, envA, "acme", "shop", "bot"},
		[]string{task.OrgID, task.ProjectID, task.AgentID, task.EnvironmentID, task.Organization, task.Project, task.Agent})
	assert.Equal(t, int64(3600), task.LifetimeSeconds)
	assert.Equal(t, pair.Public(), task.SealKey)
	assert.WithinDuration(t, time.Now().Add(keyRequestLease), task.LeaseExpires, 5*time.Second)
	assert.Equal(t, int64(1), countKeyRequests(t, db))
	assert.Empty(t, leasedKeys(t, callKeys(k.lease, QueryWorkload, obsproto.LeaseRequest{Max: 10})), "a held request is not leased again")

	// The lease runs out and another lease takes the request: the first
	// lease's key is refused, the second's taken, and nothing after it.
	require.NoError(t, db.Model(&keyRequest{}).Where("id = ?", fresh.ID).Update("claimed_until", time.Now().UTC().Add(-time.Second)).Error)
	again := leasedKeys(t, callKeys(k.lease, QueryWorkload, obsproto.LeaseRequest{Max: 10}))
	require.Len(t, again, 1)
	assert.NotEqual(t, task.LeaseID, again[0].LeaseID)
	seal := func(s string) string {
		sealed, err := obsproto.Seal(task.SealKey, task.ID, []byte(s))
		require.NoError(t, err)
		return sealed
	}
	assert.Equal(t, http.StatusConflict, callKeys(k.done, QueryWorkload, obsproto.KeyDoneRequest{ID: task.ID, LeaseID: task.LeaseID, SealedKey: seal("first")}).Code)
	assert.Equal(t, http.StatusNoContent, callKeys(k.done, QueryWorkload, obsproto.KeyDoneRequest{ID: task.ID, LeaseID: again[0].LeaseID, SealedKey: seal("second")}).Code)
	assert.Equal(t, http.StatusConflict, callKeys(k.done, QueryWorkload, obsproto.KeyDoneRequest{ID: task.ID, LeaseID: again[0].LeaseID, SealedKey: seal("third")}).Code, "returned twice")

	// A lease that ran out returns no key, even when no other lease took
	// the request.
	late := keyRequest{
		ID: uuid.NewString(), Kind: obsproto.KeyKindAgent, OrgID: orgB, ProjectID: projectA, AgentID: agent2, EnvironmentID: envB,
		Organization: "globex", Project: "shop", Agent: "other", LifetimeSeconds: 3600, SealKey: pair.Public(), CreatedAt: dbx.Now(),
	}
	require.NoError(t, db.Create(&late).Error)
	leased := leasedKeys(t, callKeys(k.lease, QueryWorkload, obsproto.LeaseRequest{Max: 10}))
	require.Len(t, leased, 1)
	require.Equal(t, late.ID, leased[0].ID)
	require.NoError(t, db.Model(&keyRequest{}).Where("id = ?", late.ID).Update("claimed_until", time.Now().UTC().Add(-time.Second)).Error)
	lateKey, err := obsproto.Seal(late.SealKey, late.ID, []byte("late"))
	require.NoError(t, err)
	assert.Equal(t, http.StatusConflict, callKeys(k.done, QueryWorkload, obsproto.KeyDoneRequest{ID: late.ID, LeaseID: leased[0].LeaseID, SealedKey: lateKey}).Code, "the lease ran out")
	var unanswered keyRequest
	require.NoError(t, db.Where("id = ?", late.ID).Take(&unanswered).Error)
	assert.Nil(t, unanswered.SealedKey)
	require.NoError(t, db.Delete(&keyRequest{}, "id = ?", late.ID).Error)

	require.NoError(t, db.Model(&keyRequest{}).Where("id = ?", fresh.ID).Update("claimed_until", time.Now().UTC().Add(-time.Second)).Error)
	assert.Empty(t, leasedKeys(t, callKeys(k.lease, QueryWorkload, obsproto.LeaseRequest{Max: 10})), "an answered request is not leased again")
	var stored keyRequest
	require.NoError(t, db.Where("id = ?", fresh.ID).Take(&stored).Error)
	opened, err := pair.Open(fresh.ID, *stored.SealedKey)
	require.NoError(t, err)
	assert.Equal(t, "second", string(opened))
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

// TestSpanKeyRoute: the route answers the key as the core's agent key route
// does, for the caller's organization only; the body names only the
// lifetime, and errors say what to do.
func TestSpanKeyRoute(t *testing.T) {
	db := queueDB(t)
	var logs bytes.Buffer
	k := newKeyRequests(db, 300*time.Millisecond, slog.New(slog.NewJSONHandler(&logs, nil)))

	w := spanKeyCall(k, orgA, "/observability/agents/bot/span-key?project=shop", "")
	assert.Equal(t, http.StatusServiceUnavailable, w.Code, "no plane")
	assert.Contains(t, w.Body.String(), "didn't answer")
	assert.Equal(t, "5", w.Header().Get("Retry-After"))

	plane := newFakePlane(t)
	plane.serve(t, k)
	w = spanKeyCall(k, orgA, "/observability/agents/bot/span-key?project=shop", `{"expires_in":"720h"}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var resp spanKeyResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, "Bearer", resp.TokenType)
	assert.Equal(t, int64(720*3600), resp.ExpiresAt-resp.IssuedAt)
	assert.Equal(t, "no-store", w.Header().Get("Cache-Control"))
	signed := plane.keys()
	require.NotEmpty(t, signed)
	assert.Equal(t, signed[len(signed)-1], resp.Token)
	assert.NotContains(t, logs.String(), resp.Token, "the key is logged")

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
		"a body naming a claim": {orgA, "/observability/agents/bot/span-key?project=shop", `{"component_uid":"` + agent2 + `"}`, http.StatusBadRequest},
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
	assert.Zero(t, countKeyRequests(t, db))
}
