// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs licenses this file to you under the Apache License,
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

package reconcile

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/eventhub"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/jwtassertion"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/repositories/repomocks"
)

// pushTxPool runs a write-back's transaction without a database: every statement succeeds.
type pushTxPool struct{ gorm.ConnPool }

func (*pushTxPool) BeginTx(context.Context, *sql.TxOptions) (gorm.ConnPool, error) {
	return &pushTx{}, nil
}

type pushTx struct{ gorm.ConnPool }

func (*pushTx) ExecContext(context.Context, string, ...any) (sql.Result, error) {
	return driver.RowsAffected(1), nil
}
func (*pushTx) Commit() error   { return nil }
func (*pushTx) Rollback() error { return nil }

// pushHub accepts every gateway event, or fails each with err.
type pushHub struct {
	eventhub.EventHub
	err error
}

func (h *pushHub) PublishEventTx(context.Context, *gorm.DB, string, eventhub.Event) error {
	return h.err
}

// pushGateways names every gateway "prod-gateway".
type pushGateways struct{}

func (pushGateways) AcquireGatewayLock(*gorm.DB, string) error { return nil }
func (pushGateways) GetByUUID(id string) (*models.Gateway, error) {
	return &models.Gateway{UUID: uuid.MustParse(id), Name: "prod-gateway"}, nil
}

// pushingKind renders content holding a credential, or fails with err.
type pushingKind struct {
	stubKind
	err error
}

const pushedCredential = "sk-live-upstream-credential"

func (k pushingKind) Render(context.Context, models.ArtifactRef) (Rendered, error) {
	if k.err != nil {
		return Rendered{}, k.err
	}
	return Rendered{Name: "weather", Content: []byte(`{"upstream":{"auth":"` + pushedCredential + `"}}`)}, nil
}

// pushRecorder keeps every audit event; the worker renders a batch in parallel.
type pushRecorder struct {
	audit.Recorder
	mu     sync.Mutex
	events []audit.Event
}

func (r *pushRecorder) Record(_ context.Context, e audit.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, e)
}

func (r *pushRecorder) pushes() []audit.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []audit.Event
	for _, e := range r.events {
		if e.Action == audit.ActionGatewayPushConfig {
			out = append(out, e)
		}
	}
	return out
}

type pushFixture struct {
	claim    models.ClaimedRender
	repo     *repomocks.DeploymentRepositoryMock
	hub      *pushHub
	core     *Core
	recorder *pushRecorder
	now      time.Time
}

// newPushFixture is a core whose write-back and abandon succeed unless a test says otherwise, with its clock held.
func newPushFixture(t *testing.T, kind Kind) *pushFixture {
	t.Helper()
	claim := testClaim()
	claim.Handle = "weather"
	repo, _ := renderRepo(claim, nil)
	repo.CompleteRenderFunc = func(_ context.Context, _ *gorm.DB, _ models.ClaimedRender, d *models.Deployment) error {
		now := time.Now()
		d.DeploymentID = uuid.New()
		d.UpdatedAt = &now
		return nil
	}
	repo.AbandonRenderFunc = func(context.Context, *gorm.DB, models.ClaimedRender) (bool, error) { return true, nil }
	repo.WithTxFunc = func(*gorm.DB) repositories.DeploymentRepository { return repo }
	repo.GetStatusRecordFunc = func(context.Context, models.Placement) (*models.DeploymentStatusRecord, error) {
		return &models.DeploymentStatusRecord{PerformedAt: time.Now()}, nil
	}
	database, err := gorm.Open(postgres.New(postgres.Config{Conn: &pushTxPool{}}), &gorm.Config{DisableAutomaticPing: true})
	require.NoError(t, err)
	hub := &pushHub{}
	core := NewCore(database, repo, hub, Kinds{kind}, Config{Lease: time.Minute, AttemptBudget: 3}, discardLogger())
	f := &pushFixture{claim: claim, repo: repo, hub: hub, core: core, now: time.Now()}
	core.now = func() time.Time { return f.now }
	f.recorder = &pushRecorder{Recorder: audit.NewNoopRecorder()}
	return f
}

func (f *pushFixture) ctx() context.Context {
	return audit.WithRecorder(context.Background(), f.recorder)
}

func TestWorkerRecordsAConfigPushToAGateway(t *testing.T) {
	f := newPushFixture(t, pushingKind{})
	f.core.gateways = pushGateways{}

	NewWorker(f.core, discardLogger()).RunOnce(f.ctx())

	records := f.recorder.pushes()
	require.Len(t, records, 1)
	e := records[0]
	assert.Equal(t, audit.OutcomeSuccess, e.Outcome)
	assert.Equal(t, audit.ActorSystem, e.ActorType)
	assert.Equal(t, systemActorGatewayReconciler, e.ActorID)
	assert.Equal(t, audit.SurfaceSystem, e.Surface)
	assert.Equal(t, "ou-1", e.OUID)
	assert.Equal(t, audit.ResourceGateway, e.ResourceType)
	assert.Equal(t, f.claim.GatewayUUID.String(), e.ResourceID)
	assert.Equal(t, "prod-gateway", e.ResourceName)
	assert.Equal(t, map[string]any{
		"gatewayName":  "prod-gateway",
		"artifactKind": models.KindMCPMapping,
		"artifactId":   f.claim.ArtifactUUID.String(),
		"artifactName": "weather",
		"operation":    "deploy",
	}, e.Details)

	raw, err := json.Marshal(e)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), pushedCredential, "the rendered config never reaches the record")
}

func TestARenderInsideARequestKeepsTheRequestsActorAndRecord(t *testing.T) {
	f := newPushFixture(t, pushingKind{})
	ctx := audit.WithSource(f.ctx(), audit.Source{Surface: audit.SurfaceAPI, Method: "PUT", Pattern: "/orgs/{orgName}/mcp-proxies/{proxyId}"})
	ctx = jwtassertion.ContextWithTokenClaims(ctx, &jwtassertion.TokenClaims{Sub: "alice", OuId: "ou-1"})
	ctx, scope := audit.NewRequestScope(ctx)

	require.NoError(t, f.core.renderClaim(ctx, f.claim))

	records := f.recorder.pushes()
	require.Len(t, records, 1)
	assert.Equal(t, audit.ActorUser, records[0].ActorType)
	assert.Equal(t, "alice", records[0].ActorID)
	assert.Equal(t, audit.SurfaceAPI, records[0].Surface)
	assert.False(t, scope.SemanticEmitted(), "the route's own record must still be written")
}

func TestARecordWithNoGatewayStoreNamesTheGatewayByID(t *testing.T) {
	f := newPushFixture(t, pushingKind{})

	require.NoError(t, f.core.renderClaim(f.ctx(), f.claim))

	records := f.recorder.pushes()
	require.Len(t, records, 1)
	assert.Equal(t, f.claim.GatewayUUID.String(), records[0].ResourceID)
	assert.Empty(t, records[0].ResourceName)
	assert.NotContains(t, records[0].Details, "gatewayName")
}

func TestFailedRendersAreRecordedWithWhatBecameOfThem(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		outcome  string
		severity audit.Severity
	}{
		{name: "retry", err: errors.New("connection reset"), outcome: "retry", severity: audit.SeverityInfo},
		{name: "give up", err: Permanent(errors.New("invalid config")), outcome: "give-up", severity: audit.SeverityWarning},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newPushFixture(t, pushingKind{err: tt.err})
			f.claim.AttemptCount = 1

			_ = f.core.renderClaim(f.ctx(), f.claim)

			records := f.recorder.pushes()
			require.Len(t, records, 1)
			e := records[0]
			assert.Equal(t, audit.OutcomeFailure, e.Outcome)
			assert.Equal(t, tt.severity, e.Severity)
			assert.Equal(t, tt.outcome, e.Details["renderOutcome"])
			assert.Equal(t, 2, e.Details["attempt"])
			assert.Equal(t, "deploy", e.Details["operation"])
		})
	}
}

func TestARenderWaitingForAnInputIsNotRecorded(t *testing.T) {
	f := newPushFixture(t, pushingKind{err: InputNotReady("waiting for the endpoint")})

	_ = f.core.renderClaim(f.ctx(), f.claim)

	assert.Empty(t, f.recorder.pushes())
}

func TestAFailedWriteBackIsRecorded(t *testing.T) {
	f := newPushFixture(t, pushingKind{})
	f.hub.err = errors.New("outbox unavailable")

	err := f.core.renderClaim(f.ctx(), f.claim)

	require.Error(t, err)
	records := f.recorder.pushes()
	require.Len(t, records, 1)
	assert.Equal(t, audit.OutcomeFailure, records[0].Outcome)
	assert.Equal(t, "write-failed", records[0].Details["renderOutcome"])
}

func TestASupersededWriteBackIsNotRecorded(t *testing.T) {
	f := newPushFixture(t, pushingKind{})
	f.repo.CompleteRenderFunc = func(context.Context, *gorm.DB, models.ClaimedRender, *models.Deployment) error {
		return repositories.ErrRenderSuperseded
	}

	require.NoError(t, f.core.renderClaim(f.ctx(), f.claim))

	assert.Empty(t, f.recorder.pushes())
}

func TestAnUndeployOfAGoneRecordIsRecorded(t *testing.T) {
	f := newPushFixture(t, pushingKind{err: ErrRecordGone})

	require.NoError(t, f.core.renderClaim(f.ctx(), f.claim))

	records := f.recorder.pushes()
	require.Len(t, records, 1)
	assert.Equal(t, audit.OutcomeSuccess, records[0].Outcome)
	assert.Equal(t, "undeploy", records[0].Details["operation"])
}

func TestAnAbandonThatSendsNothingIsNotRecorded(t *testing.T) {
	f := newPushFixture(t, pushingKind{err: ErrRecordGone})
	f.repo.AbandonRenderFunc = func(context.Context, *gorm.DB, models.ClaimedRender) (bool, error) { return false, nil }

	require.NoError(t, f.core.renderClaim(f.ctx(), f.claim))

	assert.Empty(t, f.recorder.pushes())
}

// A render that keeps failing is retried for as long as its budget lasts; the trail gets one record per window, and
// the next record says how many it stands for.
func TestRepeatedPushesAreFoldedPerGatewayAndArtifact(t *testing.T) {
	f := newPushFixture(t, pushingKind{err: errors.New("connection reset")})
	other := f.claim
	other.GatewayUUID = uuid.New()

	for range 3 {
		_ = f.core.renderClaim(f.ctx(), f.claim)
		f.now = f.now.Add(time.Minute)
	}
	_ = f.core.renderClaim(f.ctx(), other)
	require.Len(t, f.recorder.pushes(), 2, "one record per gateway in the window")
	assert.NotContains(t, f.recorder.pushes()[0].Details, "repeatCount")

	f.now = f.now.Add(pushAuditWindow)
	_ = f.core.renderClaim(f.ctx(), f.claim)

	records := f.recorder.pushes()
	require.Len(t, records, 3)
	assert.Equal(t, 2, records[2].Details["repeatCount"])
	assert.Equal(t, f.claim.GatewayUUID.String(), records[2].ResourceID)
}

func TestADifferentOutcomeIsNotFoldedIntoTheLast(t *testing.T) {
	f := newPushFixture(t, pushingKind{err: errors.New("connection reset")})
	_ = f.core.renderClaim(f.ctx(), f.claim)

	f.core.byArtifact[f.claim.Kind] = pushingKind{}
	require.NoError(t, f.core.renderClaim(f.ctx(), f.claim))

	records := f.recorder.pushes()
	require.Len(t, records, 2)
	assert.Equal(t, audit.OutcomeSuccess, records[1].Outcome)
}

func TestPushCoalescerForgetsQuietKeys(t *testing.T) {
	c := newPushCoalescer(time.Minute)
	start := time.Now()

	allowed, _ := c.allow("quiet", start)
	require.True(t, allowed)
	allowed, _ = c.allow("busy", start)
	require.True(t, allowed)
	allowed, _ = c.allow("busy", start.Add(time.Second))
	require.False(t, allowed)

	c.allow("other", start.Add(time.Minute))
	assert.NotContains(t, c.seen, "quiet", "a window that folded nothing is dropped once it ends")
	assert.Contains(t, c.seen, "busy", "a folded count waits for the key's next record")

	c.allow("other", start.Add(pushAuditForget))
	assert.NotContains(t, c.seen, "busy", "a folded count no record carried is dropped eventually")
}
