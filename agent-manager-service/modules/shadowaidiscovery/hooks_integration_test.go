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

//go:build integration

package shadowaidiscovery

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/shadowaidiscovery/models"
	"github.com/wso2/agent-manager/agent-manager-service/modules/shadowaidiscovery/repositories"
	sa "github.com/wso2/agent-manager/agent-manager-service/modules/shadowaidiscovery/shadowagents"
)

// capturedHooks records the hooks the module registers.
type capturedHooks map[string]modkit.HookFunc

func (c capturedHooks) OnDelete(resource string, phase modkit.Phase, h modkit.HookFunc) {
	c[resource+"/"+string(phase)] = h
}
func (capturedHooks) DB() *gorm.DB            { return db.GetDB() }
func (capturedHooks) Secrets() modkit.Secrets { return nil }
func (capturedHooks) Logger() *slog.Logger    { return slog.Default() }

// Main removed the link when the core deleted an agent (issue #2720); here
// the module's agent delete hook does, in the delete's transaction, so the
// agent is listed as unmanaged again, and a delete that rolls back keeps it.
func TestAgentDeleteUnlinksOnboardedAgents(t *testing.T) {
	hooks := capturedHooks{}
	Module().DeleteHooks(hooks)
	require.Len(t, hooks, 1, "only agent deletes are hooked: a project that has agents cannot be deleted")
	finalize := hooks[modkit.ResourceAgent+"/"+string(modkit.Finalize)]
	require.NotNil(t, finalize)

	ctx := context.Background()
	org := uuid.NewString()
	t.Cleanup(func() {
		for _, table := range []string{
			models.TableFindingSignals, models.TableScanFindings, models.TableActiveScans, models.TableScanConnections,
			models.TableFindings, models.TableScans, models.TableConnections,
		} {
			db.GetDB().Exec("DELETE FROM "+table+" WHERE org_id = ?", org)
		}
	})
	repo := repositories.NewShadowAgentRepository(db.GetDB())
	findingID := uploadedAgent(t, repo, org)
	agentID := uuid.New()
	require.NoError(t, repo.OnboardFinding(ctx, org, findingID, agentID, "admin", time.Now().UTC(), nil))
	linked := func() *uuid.UUID {
		row, err := repo.GetFinding(ctx, org, findingID)
		require.NoError(t, err)
		return row.LinkedAgentID
	}
	require.NotNil(t, linked())
	deleteAgent := func(tx *gorm.DB, id string) error {
		return finalize(ctx, modkit.HookRequest{
			Resource: modkit.ResourceAgent, Action: modkit.ActionDelete, OrgID: org, ID: id, Tx: tx,
		})
	}

	// Another agent's delete leaves the link.
	require.NoError(t, db.GetDB().Transaction(func(tx *gorm.DB) error { return deleteAgent(tx, uuid.NewString()) }))
	assert.NotNil(t, linked())

	// A delete that rolls back keeps the link.
	tx := db.GetDB().Begin()
	require.NoError(t, tx.Error)
	require.NoError(t, deleteAgent(tx, agentID.String()))
	require.NoError(t, tx.Rollback().Error)
	assert.NotNil(t, linked())

	require.NoError(t, db.GetDB().Transaction(func(tx *gorm.DB) error { return deleteAgent(tx, agentID.String()) }))
	assert.Nil(t, linked(), "the agent is unmanaged again")

	assert.Error(t, db.GetDB().Transaction(func(tx *gorm.DB) error { return deleteAgent(tx, "not-a-uuid") }))
}

// uploadedAgent saves one agent of an uploaded inventory file for org, as an
// upload does, and returns its finding ID.
func uploadedAgent(t *testing.T, repo repositories.ShadowAgentRepository, org string) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	c := &models.ShadowConnection{
		ID: uuid.New(), OrgID: org, Name: "Team spreadsheet", Provider: models.ShadowProviderCustom,
		SecretHints: map[string]string{},
	}
	require.NoError(t, repo.CreateConnection(ctx, c, nil))
	now := time.Now().UTC().Truncate(time.Microsecond)
	scan := &models.ShadowScan{
		ID: uuid.New(), OrgID: org, Status: models.ShadowScanSucceeded, ConnectionIDs: []string{c.ID.String()},
		Options: models.ShadowScanOptions{InventoryUpload: true},
		Results: []models.ShadowScanConnectionResult{{
			ConnectionID: c.ID.String(), ConnectionName: c.Name, Provider: c.Provider, Outcome: "ok",
			StartedAt: &now, FinishedAt: &now,
		}},
		StartedAt: &now, FinishedAt: &now, CreatedAt: now, UpdatedAt: now,
	}
	name := "Customer support bot"
	_, err := repo.SaveUploadedScan(ctx, scan, repositories.ShadowConnectionApply{
		OrgID: org, ConnectionID: c.ID, ScanID: scan.ID, ScanStartedAt: now, Complete: true,
		Findings: []repositories.ShadowFindingInput{{
			Finding: models.ShadowFinding{
				Provider: models.ShadowProviderCustom, Kind: models.ShadowKindPlatformAgent,
				ExternalID: "support-bot-prod", DisplayName: &name,
			},
			Signals: []models.ShadowFindingSignal{{Code: sa.SigCustomAgent, Source: "Uploaded CSV file", DetectedAt: now}},
		}},
	})
	require.NoError(t, err)
	rows, _, err := repo.ListFindings(ctx, org, repositories.ShadowFindingFilter{Limit: 10})
	require.NoError(t, err)
	require.Len(t, rows, 1)
	return rows[0].ID
}
