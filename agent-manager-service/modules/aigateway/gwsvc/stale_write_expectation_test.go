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
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/sqlitedialect"
)

func revisionTestConfig() *gwmodels.AgentConfiguration {
	dev, prod := uuid.MustParse("00000000-0000-0000-0000-00000000000d"), uuid.MustParse("00000000-0000-0000-0000-00000000000f")
	providerA := uuid.MustParse("00000000-0000-0000-0000-0000000000aa")
	return &gwmodels.AgentConfiguration{
		Name: "cfg", Description: "first",
		EnvMappings: []gwmodels.EnvAgentModelMapping{
			{
				EnvironmentUUID: prod, LLMProxyUUID: uuid.MustParse("00000000-0000-0000-0000-000000000002"),
				LLMProxy: &gwmodels.LLMProxy{ProviderUUID: providerA},
			},
			{
				EnvironmentUUID: dev, LLMProxyUUID: uuid.MustParse("00000000-0000-0000-0000-000000000001"),
				PolicyConfiguration: gwmodels.LLMPolicies{{Name: "pii", Version: "v1"}},
				LLMProxy:            &gwmodels.LLMProxy{ProviderUUID: providerA},
			},
		},
	}
}

// The revision changes with anything an update could undo, and not with the order the mappings were loaded in.
func TestAgentConfigRevision(t *testing.T) {
	base := agentConfigRevision(revisionTestConfig())
	require.NotEmpty(t, base)

	reordered := revisionTestConfig()
	reordered.EnvMappings[0], reordered.EnvMappings[1] = reordered.EnvMappings[1], reordered.EnvMappings[0]
	require.Equal(t, base, agentConfigRevision(reordered), "the mapping order changed the revision")

	for name, change := range map[string]func(*gwmodels.AgentConfiguration){
		"description": func(c *gwmodels.AgentConfiguration) { c.Description = "second" },
		"name":        func(c *gwmodels.AgentConfiguration) { c.Name = "other" },
		"proxy":       func(c *gwmodels.AgentConfiguration) { c.EnvMappings[1].LLMProxyUUID = uuid.New() },
		"provider":    func(c *gwmodels.AgentConfiguration) { c.EnvMappings[1].LLMProxy.ProviderUUID = uuid.New() },
		"guardrails":  func(c *gwmodels.AgentConfiguration) { c.EnvMappings[1].PolicyConfiguration = nil },
		"resilience":  func(c *gwmodels.AgentConfiguration) { c.EnvMappings[0].LLMProxy.Configuration.Context = new(string) },
		"environment": func(c *gwmodels.AgentConfiguration) { c.EnvMappings = c.EnvMappings[:1] },
		"mcp proxy ref": func(c *gwmodels.AgentConfiguration) {
			c.MCPProxyRef = &gwmodels.AgentMCPConfigProxy{MCPProxyUUID: uuid.New()}
		},
		"mcp mapping": func(c *gwmodels.AgentConfiguration) {
			c.EnvMCPMappings = []gwmodels.EnvAgentMCPMapping{{EnvironmentUUID: uuid.New(), MCPProxyUUID: uuid.New()}}
		},
	} {
		c := revisionTestConfig()
		change(c)
		require.NotEqual(t, base, agentConfigRevision(c), "a %s change kept the revision", name)
	}
}

// An update with an expected revision goes ahead only while the stored configuration still has it; without one it is
// never refused, as REST's are not.
func TestCheckExpectedAgentConfigRevision(t *testing.T) {
	config := revisionTestConfig()
	require.NoError(t, checkExpectedAgentConfigRevision(context.Background(), config))
	require.NoError(t, checkExpectedAgentConfigRevision(ExpectAgentConfigRevision(context.Background(), agentConfigRevision(config)), config))

	stale := ExpectAgentConfigRevision(context.Background(), agentConfigRevision(config))
	config.EnvMappings[1].LLMProxyUUID = uuid.New()
	for _, ctx := range []context.Context{stale, ExpectAgentConfigRevision(context.Background(), "")} {
		err := checkExpectedAgentConfigRevision(ctx, config)
		require.ErrorIs(t, err, ErrAgentConfigChanged)
		require.ErrorIs(t, err, httpx.ErrConflict)
	}
}

// SaveGatewayConfig hands the repository the revision the caller read, only when the caller gave one, and reports the
// repository's refusal as a conflict.
func TestSaveGatewayConfigExpectsTheRevisionRead(t *testing.T) {
	read := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	var expected []*time.Time
	refuse := false
	repo := &gwrepomocks.LLMProviderRepositoryMock{
		GetByUUIDFunc: func(_ context.Context, id, _ string) (*gwmodels.LLMProvider, error) {
			return &gwmodels.LLMProvider{UUID: uuid.MustParse(id)}, nil
		},
		SaveGatewayConfigFunc: func(_ context.Context, p *gwmodels.LLMProvider) error {
			expected = append(expected, p.ExpectedGatewayConfigUpdatedAt)
			if refuse {
				return gwmodels.ErrGatewayConfigChanged
			}
			return nil
		},
	}
	svc := &LLMProviderService{providerRepo: repo}
	id := uuid.NewString()

	_, err := svc.SaveGatewayConfig(context.Background(), id, "org", &gwmodels.LLMProvider{})
	require.NoError(t, err)
	_, err = svc.SaveGatewayConfig(ExpectProviderRevision(context.Background(), read), id, "org", &gwmodels.LLMProvider{})
	require.NoError(t, err)
	require.Len(t, expected, 2)
	require.Nil(t, expected[0], "a save with no expectation was given one")
	require.NotNil(t, expected[1])
	require.True(t, expected[1].Equal(read))

	refuse = true
	_, err = svc.SaveGatewayConfig(ExpectProviderRevision(context.Background(), read), id, "org", &gwmodels.LLMProvider{})
	require.ErrorIs(t, err, ErrProviderConfigChanged)
	require.ErrorIs(t, err, httpx.ErrConflict)
}

// statusDB is a scratch SQLite database with the module's tables and no foreign keys, so status rows can be written
// without the artifacts and gateways they name.
func statusDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := "file:" + filepath.Join(t.TempDir(), "amp.db") + "?_txlock=immediate&_time_format=sqlite"
	db, err := gorm.Open(sqlitedialect.Open(dsn), &gorm.Config{Logger: logger.Discard})
	require.NoError(t, err)
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	module, err := os.ReadFile(filepath.Join("..", "migrations", "sqlite", "001_init.sql"))
	require.NoError(t, err)
	require.NoError(t, db.Exec(string(module)).Error)
	return db
}

// A redeploy to a gateway the caller's expectation named is refused, inside the deploy's transaction, once the
// provider has been taken off it; a new gateway, or a deploy with no expectation, is not checked.
func TestRequireStillPlaced(t *testing.T) {
	db := statusDB(t)
	org, provider, placed, removed, added := "org", uuid.New(), uuid.New(), uuid.New(), uuid.New()
	now := dbx.Now()
	for gateway, desired := range map[uuid.UUID]gwmodels.DeploymentStatus{
		placed: gwmodels.DeploymentStatusDeployed, removed: gwmodels.DeploymentStatusUndeployed,
	} {
		status := gwmodels.DeploymentStatusPending
		if desired == gwmodels.DeploymentStatusUndeployed {
			status = gwmodels.DeploymentStatusUndeployed
		}
		require.NoError(t, db.Create(&gwmodels.DeploymentStatusRecord{
			ArtifactUUID: provider, OUID: org, GatewayUUID: gateway, Status: status, StatusDesired: desired,
			PerformedAt: gwmodels.NewPerformedAt(time.Now()), UpdatedAt: now,
		}).Error)
	}
	svc := &LLMProviderDeploymentService{deploymentRepo: gwrepo.NewDeploymentRepo(db)}
	check := func(ctx context.Context, gateway uuid.UUID) error {
		return db.Transaction(func(tx *gorm.DB) error { return svc.requireStillPlaced(ctx, tx, org, provider, gateway) })
	}
	expected := ExpectPlacement(context.Background(), []string{placed.String(), removed.String()})

	require.NoError(t, check(expected, placed))
	require.NoError(t, check(expected, added), "a gateway the expectation does not name was checked")
	require.NoError(t, check(context.Background(), removed), "a deploy with no expectation was checked")
	err := check(expected, removed)
	require.True(t, errors.Is(err, ErrPlacementChanged), "got %v", err)
}
