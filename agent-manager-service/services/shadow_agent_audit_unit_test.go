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

package services

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/repositories/repomocks"
	sa "github.com/wso2/agent-manager/agent-manager-service/services/shadowagents"
)

// shadowAuditRecorder keeps every audit event written to it.
type shadowAuditRecorder struct {
	mu     sync.Mutex
	events []audit.Event
}

func (r *shadowAuditRecorder) Record(_ context.Context, e audit.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, e)
}

func (r *shadowAuditRecorder) RecordSync(ctx context.Context, e audit.Event) error {
	r.Record(ctx, e)
	return nil
}

func (r *shadowAuditRecorder) Close(context.Context) error { return nil }

// only returns the one event of action, failing when there is not exactly one.
func (r *shadowAuditRecorder) only(t *testing.T, action audit.Action) audit.Event {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	var found []audit.Event
	for _, e := range r.events {
		if e.Action == action {
			found = append(found, e)
		}
	}
	require.Len(t, found, 1, "exactly one %s record", action)
	return found[0]
}

// assertShadowRecordSafe checks that every detail key is declared for the
// action (an undeclared key is dropped by the recorder in production) and
// that none of the given values appears anywhere in the record.
func assertShadowRecordSafe(t *testing.T, e audit.Event, forbidden ...string) {
	t.Helper()
	declared := audit.DetailSchema(e.Action)
	for k := range e.Details {
		_, ok := declared[k]
		assert.True(t, ok, "detail %q is declared for %s", k, e.Action)
	}
	raw, err := json.Marshal(e)
	require.NoError(t, err)
	for _, s := range forbidden {
		assert.NotContains(t, string(raw), s)
	}
}

// checksConnector answers a connection test with fixed checks.
type checksConnector struct {
	info models.ShadowConnectionTestInfo
}

func (c checksConnector) Provider() string { return models.ShadowProviderOpenAI }
func (c checksConnector) Scan(context.Context, sa.Connection) *sa.Result {
	return &sa.Result{}
}

func (c checksConnector) Test(context.Context, sa.Connection) models.ShadowConnectionTestInfo {
	return c.info
}

func TestShadowAudit_TestConnectionRecordsCountsNeverTheCredentialOrMessages(t *testing.T) {
	const providerMessage = "401 from provider: key sk-proj-AAAAAAAAAAAAAAAA rejected"
	repo, stored := storedShadowConnection(t, models.ShadowConnection{
		ID: uuid.New(), Name: "OpenAI prod", Provider: models.ShadowProviderOpenAI,
		Config: models.ShadowConnectionConfig{
			Endpoints: sa.DefaultEndpoints(models.ShadowProviderOpenAI), ScopedKeyIDs: []string{"proj_a"},
		},
	}, models.ShadowConnectionSecret{ScopedKeys: map[string]string{"proj_a": shadowProjectKey}})
	repo.SaveConnectionTestFunc = func(context.Context, string, uuid.UUID, time.Time, models.ShadowConnectionTestInfo) error {
		return nil
	}
	svc := NewShadowAgentService(repo, ShadowConnectors{models.ShadowProviderOpenAI: checksConnector{
		info: models.ShadowConnectionTestInfo{OK: false, Checks: []models.ShadowConnectionCheck{
			{Name: "Agents", Outcome: models.ShadowCallOK},
			{Name: "Assistants", Outcome: models.ShadowCallSkipped},
			{Name: "Projects", Outcome: models.ShadowCallAuthFailed, Message: providerMessage},
		}},
	}}, fakeAgentLookup{}, shadowTestKey, discardLogger())
	rec := &shadowAuditRecorder{}

	_, err := svc.TestConnection(audit.WithRecorder(context.Background(), rec), shadowTestOU, stored.ID)
	require.NoError(t, err)

	e := rec.only(t, audit.ActionShadowConnectionTest)
	assert.Equal(t, shadowTestOU, e.OUID)
	assert.Equal(t, audit.ResourceShadowConnection, e.ResourceType)
	assert.Equal(t, stored.ID.String(), e.ResourceID)
	assert.Equal(t, false, e.Details["ok"])
	assert.Equal(t, 3, e.Details["checks"])
	assert.Equal(t, 1, e.Details["failedChecks"], "a skipped check is not a failure")
	assertShadowRecordSafe(t, e, shadowProjectKey, "sk-proj", providerMessage, "rejected")
}

func TestShadowAudit_CreateScanRecordsTheScanAndItsProviders(t *testing.T) {
	a, b := uuid.New(), uuid.New()
	repo := &repomocks.ShadowAgentRepositoryMock{
		ListConnectionsFunc: func(context.Context, string) ([]models.ShadowConnection, error) {
			return []models.ShadowConnection{
				{ID: a, Name: "OpenAI", Provider: models.ShadowProviderOpenAI},
				{ID: b, Name: "Claude", Provider: models.ShadowProviderAnthropic},
			}, nil
		},
		CreateScanFunc: func(context.Context, *models.ShadowScan) error { return nil },
	}
	rec := &shadowAuditRecorder{}
	scan, err := newShadowSvc(repo).CreateScan(audit.WithRecorder(context.Background(), rec), shadowTestOU, nil)
	require.NoError(t, err)

	e := rec.only(t, audit.ActionShadowScanCreate)
	assert.Equal(t, audit.ResourceShadowScan, e.ResourceType)
	assert.Equal(t, scan.ID.String(), e.ResourceID)
	assert.Equal(t, 2, e.Details["connections"])
	assert.Equal(t, []string{models.ShadowProviderAnthropic, models.ShadowProviderOpenAI}, e.Details["providers"])
	assertShadowRecordSafe(t, e)
}

func TestShadowAudit_ScanAndFindingChangesAreRecorded(t *testing.T) {
	scanID, findingID := uuid.New(), uuid.New()
	row := &repositories.ShadowFindingRow{ShadowFinding: models.ShadowFinding{
		ID: findingID, OUID: shadowTestOU, Provider: models.ShadowProviderOpenAI,
		Kind: models.ShadowKindPlatformAgent, ExternalID: "agent_secret_name", DisplayName: "Payroll bot",
	}}
	repo := &repomocks.ShadowAgentRepositoryMock{
		DeleteFinishedScansFunc: func(context.Context, string) (int64, error) { return 4, nil },
		DeleteScanFunc:          func(context.Context, string, uuid.UUID) error { return nil },
		DeleteFindingFunc:       func(context.Context, string, uuid.UUID) (bool, error) { return true, nil },
		DeleteFindingsFunc:      func(context.Context, string) (int64, error) { return 7, nil },
		GetFindingFunc: func(context.Context, string, uuid.UUID) (*repositories.ShadowFindingRow, error) {
			r := *row
			return &r, nil
		},
		ListSignalsFunc: func(context.Context, string, uuid.UUID) ([]models.ShadowFindingSignal, error) { return nil, nil },
		SetFindingHiddenFunc: func(context.Context, string, uuid.UUID, bool, string, time.Time) error {
			return nil
		},
		OnboardFindingFunc: func(context.Context, string, uuid.UUID, string, string, string, time.Time) error {
			return nil
		},
	}
	svc := newShadowSvc(repo)
	rec := &shadowAuditRecorder{}
	ctx := audit.WithRecorder(context.Background(), rec)

	_, err := svc.ClearScans(ctx, shadowTestOU)
	require.NoError(t, err)
	require.NoError(t, svc.DeleteScan(ctx, shadowTestOU, scanID))
	require.NoError(t, svc.DeleteFinding(ctx, shadowTestOU, findingID))
	_, err = svc.DeleteFindings(ctx, shadowTestOU)
	require.NoError(t, err)
	_, err = svc.SetFindingHidden(ctx, shadowTestOU, findingID, true)
	require.NoError(t, err)
	_, err = svc.Onboard(ctx, shadowTestOU, findingID, "default", "support-agent")
	require.NoError(t, err)

	clear := rec.only(t, audit.ActionShadowScanClear)
	assert.Equal(t, 4, clear.Details["deleted"])
	del := rec.only(t, audit.ActionShadowScanDelete)
	assert.Equal(t, scanID.String(), del.ResourceID)
	fdel := rec.only(t, audit.ActionShadowFindingDelete)
	assert.Equal(t, findingID.String(), fdel.ResourceID)
	fclear := rec.only(t, audit.ActionShadowFindingClear)
	assert.Equal(t, 7, fclear.Details["deleted"])
	hide := rec.only(t, audit.ActionShadowFindingHide)
	assert.Equal(t, true, hide.Details["hidden"])
	onboard := rec.only(t, audit.ActionShadowFindingOnboard)
	assert.Equal(t, findingID.String(), onboard.ResourceID)
	assert.Equal(t, "default", onboard.ProjectName)
	assert.Equal(t, "support-agent", onboard.Details["agentName"])

	for _, e := range []audit.Event{clear, del, fdel, fclear, hide, onboard} {
		assert.Equal(t, shadowTestOU, e.OUID, "%s is scoped to the org", e.Action)
		// A discovered agent is recorded by id, never by its name.
		assertShadowRecordSafe(t, e, "agent_secret_name", "Payroll bot")
	}
}

func TestShadowAudit_FailedChangesWriteNoSemanticRecord(t *testing.T) {
	repo := &repomocks.ShadowAgentRepositoryMock{
		DeleteScanFunc:    func(context.Context, string, uuid.UUID) error { return gorm.ErrRecordNotFound },
		DeleteFindingFunc: func(context.Context, string, uuid.UUID) (bool, error) { return false, nil },
	}
	svc := newShadowSvc(repo)
	rec := &shadowAuditRecorder{}
	ctx := audit.WithRecorder(context.Background(), rec)
	require.Error(t, svc.DeleteScan(ctx, shadowTestOU, uuid.New()))
	require.Error(t, svc.DeleteFinding(ctx, shadowTestOU, uuid.New()))
	// The request envelope records the failure; the service records only
	// what happened.
	assert.Empty(t, rec.events)
}

func TestShadowAudit_CancelRecordsThePreviousStatus(t *testing.T) {
	scanID := uuid.New()
	status := models.ShadowScanPending
	repo := &repomocks.ShadowAgentRepositoryMock{
		GetScanFunc: func(context.Context, string, uuid.UUID) (*models.ShadowScan, error) {
			return &models.ShadowScan{ID: scanID, OUID: shadowTestOU, Status: status}, nil
		},
		CancelPendingScanFunc: func(context.Context, string, uuid.UUID, time.Time) (bool, error) {
			status = models.ShadowScanFailed
			return true, nil
		},
	}
	rec := &shadowAuditRecorder{}
	_, err := newShadowSvc(repo).CancelRunnerScan(audit.WithRecorder(context.Background(), rec), shadowTestOU, scanID)
	require.NoError(t, err)

	e := rec.only(t, audit.ActionShadowScanCancel)
	assert.Equal(t, scanID.String(), e.ResourceID)
	assert.Equal(t, models.ShadowScanPending, e.Details["previousStatus"])
	assertShadowRecordSafe(t, e)
}

func TestShadowAudit_BackgroundScanIsRecordedOnBehalfOfTheRequester(t *testing.T) {
	c := shadowTestConnection(t, "OpenAI prod")
	scan := models.ShadowScan{
		ID: uuid.New(), OUID: shadowTestOU, Status: models.ShadowScanRunning, Attempts: 1,
		ConnectionIDs: []string{c.ID.String()}, RequestedBy: "user-42",
	}
	h := newShadowScannerHarness(scan, c)
	connectors := ShadowConnectors{models.ShadowProviderOpenAI: &fakeShadowConnector{
		provider: models.ShadowProviderOpenAI,
		scan: func(sa.Connection) *sa.Result {
			return agentResult("agent_secret_name", models.ShadowScanCallResult{
				Call: "GET /v1/agents", Outcome: models.ShadowCallOK, Message: "token sk-live-XYZ",
			})
		},
	}}
	rec := &shadowAuditRecorder{}
	NewShadowAgentScanner(h.repo, connectors, shadowTestKey, discardLogger()).
		RunOnce(audit.WithRecorder(context.Background(), rec))

	e := rec.only(t, audit.ActionSystemShadowScanFinished)
	assert.Equal(t, audit.ActorSystem, e.ActorType)
	assert.Equal(t, systemActorShadowAgentScanner, e.ActorID)
	assert.Equal(t, "user-42", e.OnBehalfOf)
	assert.Equal(t, shadowTestOU, e.OUID)
	assert.Equal(t, scan.ID.String(), e.ResourceID)
	assert.Equal(t, audit.OutcomeSuccess, e.Outcome)
	assert.Equal(t, models.ShadowScanSucceeded, e.Details["status"])
	assert.Equal(t, 1, e.Details["connections"])
	assert.Equal(t, 0, e.Details["failedConnections"])
	assert.Equal(t, false, e.Details["gaveUp"])
	assertShadowRecordSafe(t, e, "agent_secret_name", "sk-live-XYZ", "OpenAI prod")
}

func TestShadowAudit_AbandonedScanIsRecordedAsAFailure(t *testing.T) {
	c := shadowTestConnection(t, "OpenAI prod")
	scan := models.ShadowScan{
		ID: uuid.New(), OUID: shadowTestOU, Status: models.ShadowScanRunning,
		Attempts: shadowScanMaxAttempts + 1, ConnectionIDs: []string{c.ID.String()}, RequestedBy: "user-42",
	}
	h := newShadowScannerHarness(scan, c)
	rec := &shadowAuditRecorder{}
	NewShadowAgentScanner(h.repo, ShadowConnectors{}, shadowTestKey, discardLogger()).
		RunOnce(audit.WithRecorder(context.Background(), rec))

	e := rec.only(t, audit.ActionSystemShadowScanFinished)
	assert.Equal(t, audit.OutcomeFailure, e.Outcome)
	assert.Equal(t, models.ShadowScanFailed, e.Details["status"])
	assert.Equal(t, true, e.Details["gaveUp"])
	assert.Equal(t, 1, e.Details["failedConnections"])
	assertShadowRecordSafe(t, e, "OpenAI prod")
}

// Every connection failing, without the scanner giving up, is a failed scan.
func TestShadowAudit_ScanWhoseConnectionsAllFailIsAFailure(t *testing.T) {
	c := shadowTestConnection(t, "OpenAI prod")
	scan := models.ShadowScan{
		ID: uuid.New(), OUID: shadowTestOU, Status: models.ShadowScanRunning, Attempts: 1,
		ConnectionIDs: []string{c.ID.String()}, RequestedBy: "user-42",
	}
	h := newShadowScannerHarness(scan, c)
	connectors := ShadowConnectors{models.ShadowProviderOpenAI: &fakeShadowConnector{
		provider: models.ShadowProviderOpenAI,
		scan: func(sa.Connection) *sa.Result {
			return &sa.Result{Calls: []models.ShadowScanCallResult{
				{Call: "GET /v1/agents", Outcome: models.ShadowCallAuthFailed, Message: "invalid key sk-live-XYZ"},
			}}
		},
	}}
	rec := &shadowAuditRecorder{}
	NewShadowAgentScanner(h.repo, connectors, shadowTestKey, discardLogger()).
		RunOnce(audit.WithRecorder(context.Background(), rec))

	e := rec.only(t, audit.ActionSystemShadowScanFinished)
	assert.Equal(t, audit.OutcomeFailure, e.Outcome)
	assert.Equal(t, models.ShadowScanFailed, e.Details["status"])
	assert.Equal(t, 1, e.Details["failedConnections"])
	assert.Equal(t, false, e.Details["gaveUp"])
	assertShadowRecordSafe(t, e, "sk-live-XYZ", "invalid key")
}
