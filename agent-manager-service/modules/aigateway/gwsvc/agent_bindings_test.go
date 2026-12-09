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

package gwsvc

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/wso2/agent-manager/agent-manager-service/internal/migrate"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/sqlitedialect"
)

// teardownConfigs stands in for the configuration service: it lists the
// agent's configurations and forgets the ones revoked.
type teardownConfigs struct {
	stubAgentConfigurationService
	configs map[uuid.UUID]uuid.UUID // config -> agent
}

func newTeardownConfigs() *teardownConfigs {
	b := &teardownConfigs{configs: map[uuid.UUID]uuid.UUID{}}
	b.ListIDsForAgentFunc = func(_ context.Context, _ string, agent uuid.UUID) ([]uuid.UUID, error) {
		var ids []uuid.UUID
		for id, owner := range b.configs {
			if owner == agent {
				ids = append(ids, id)
			}
		}
		return ids, nil
	}
	b.DeleteForAgentDeletionFunc = func(_ context.Context, id uuid.UUID, _ string, _ uuid.UUID, _ bool) error {
		delete(b.configs, id)
		return nil
	}
	return b
}

// teardownDB is a scratch SQLite database with the core's baseline, the
// module's tables and one agent.
func teardownDB(t *testing.T) (db *gorm.DB, orgID, agentID string) {
	t.Helper()
	dsn := "file:" + filepath.Join(t.TempDir(), "amp.db") + "?_pragma=foreign_keys(1)&_txlock=immediate&_time_format=sqlite"
	db, err := gorm.Open(sqlitedialect.Open(dsn), &gorm.Config{Logger: logger.Discard})
	require.NoError(t, err)
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	require.NoError(t, migrate.ApplyAll(context.Background(), db, "sqlite", nil))
	module, err := os.ReadFile(filepath.Join("..", "migrations", "sqlite", "001_init.sql"))
	require.NoError(t, err)
	require.NoError(t, db.Exec(string(module)).Error)

	orgID, projectID, agentID := uuid.NewString(), uuid.NewString(), uuid.NewString()
	now := time.Now().UTC()
	require.NoError(t, db.Exec(`INSERT INTO projects (id, org_id, name, display_name, created_at, updated_at) VALUES (?, ?, 'p', 'P', ?, ?)`, projectID, orgID, now, now).Error)
	require.NoError(t, db.Exec(`INSERT INTO agents (id, org_id, project_id, name, display_name, provisioning_type, created_at, updated_at)
		VALUES (?, ?, ?, 'a', 'A', 'external', ?, ?)`, agentID, orgID, projectID, now, now).Error)
	return db, orgID, agentID
}

func teardownService(db *gorm.DB, configs *teardownConfigs) *AgentGatewayService {
	return &AgentGatewayService{
		db:                        db,
		agentConfigurationService: configs,
		aiApplicationService:      newAIAppServiceForCleanup(),
		artifactRepo: &gwrepomocks.ArtifactRepositoryMock{
			ListByAgentFunc: func(context.Context, []string, uuid.UUID, string) ([]*gwmodels.Artifact, error) { return nil, nil },
		},
		logger: discardLogger(),
	}
}

func TestAgentTeardownRetriesUntilRevoked(t *testing.T) {
	db, org, agent := teardownDB(t)
	configs := newTeardownConfigs()
	s := teardownService(db, configs)
	ctx := context.Background()
	configs.configs[uuid.New()] = uuid.MustParse(agent)
	require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
		return RecordAgentTeardown(tx, modkit.HookRequest{OrgID: org, ID: agent, Object: map[string]any{"projectName": "p", "name": "a"}})
	}))

	revoke := configs.DeleteForAgentDeletionFunc
	configs.DeleteForAgentDeletionFunc = func(context.Context, uuid.UUID, string, uuid.UUID, bool) error {
		return errors.New("gateway unreachable")
	}
	require.Error(t, s.TeardownAgent(ctx, agent))
	var td AgentTeardown
	require.NoError(t, db.Take(&td, "agent_id = ?", agent).Error)
	require.NotNil(t, td.LastError)

	configs.DeleteForAgentDeletionFunc = revoke
	require.NoError(t, s.TeardownAgent(ctx, agent))
	assert.Empty(t, configs.configs)
}

// Two agents deleted under one name, the second created before the first's teardown ran, each get a teardown of
// their own, which revokes only that agent's configurations.
func TestAgentTeardownsOfSameNamedAgentsAreKeptApart(t *testing.T) {
	db, org, first := teardownDB(t)
	second := uuid.NewString()
	configs := newTeardownConfigs()
	s := teardownService(db, configs)
	firstCfg, secondCfg := uuid.New(), uuid.New()
	configs.configs[firstCfg] = uuid.MustParse(first)
	configs.configs[secondCfg] = uuid.MustParse(second)
	for _, agent := range []string{first, second} {
		require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
			return RecordAgentTeardown(tx, modkit.HookRequest{OrgID: org, ID: agent, Object: map[string]any{"projectName": "p", "name": "a"}})
		}), "the second delete of the name records its own teardown")
	}

	require.NoError(t, s.TeardownAgent(context.Background(), first))
	assert.Equal(t, map[uuid.UUID]uuid.UUID{secondCfg: uuid.MustParse(second)}, configs.configs)
	require.NoError(t, s.TeardownAgent(context.Background(), second))
	assert.Empty(t, configs.configs)
}
