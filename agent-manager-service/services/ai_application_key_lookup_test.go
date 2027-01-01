//go:build integration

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
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
)

// The link between an agent and its keys is not stored directly, so if this lookup misses a key the agent
// silently goes back to sharing one rate limit with others.
func TestAPIKeyRepoListByAgentEnvironment(t *testing.T) {
	const ou, project = "key-lookup-ou", "My Project"
	tx := db.DB(context.Background()).Begin()
	require.NoError(t, tx.Error)
	t.Cleanup(func() { require.NoError(t, tx.Rollback().Error) })
	// Foreign keys to rows irrelevant here are not under test; this applies to this transaction only.
	require.NoError(t, tx.Exec("SET LOCAL session_replication_role = 'replica'").Error)

	exec := func(sql string, args ...any) {
		require.NoError(t, tx.Exec(sql, args...).Error)
	}
	addConfig := func(agent, name string) uuid.UUID {
		id := uuid.New()
		exec(`INSERT INTO agent_configurations (uuid, name, agent_id, project_name, ou_id) VALUES (?, ?, ?, ?, ?)`,
			id, name, agent, project, ou)
		return id
	}
	addProxy := func(config, env, provider uuid.UUID, handle string) uuid.UUID {
		id := uuid.New()
		exec(`INSERT INTO artifacts (uuid, handle, name, version, kind, ou_id) VALUES (?, ?, ?, 'v1.0', 'LlmProxy', ?)`,
			id, handle, handle, ou)
		exec(`INSERT INTO llm_proxies (uuid, project_uuid, provider_uuid, configuration) VALUES (?, ?, ?, '{}')`,
			id, uuid.New(), provider)
		exec(`INSERT INTO env_agent_model_mapping (config_uuid, environment_uuid, llm_proxy_uuid) VALUES (?, ?, ?)`,
			config, env, id)
		return id
	}
	addKey := func(name string, artifact uuid.UUID, keyOU string) uuid.UUID {
		id := uuid.New()
		exec(`INSERT INTO api_keys (uuid, name, artifact_uuid, api_key_hash, ou_id) VALUES (?, ?, ?, 'hash', ?)`,
			id, name, artifact, keyOU)
		return id
	}
	keysFor := func(agent string, env uuid.UUID) []uuid.UUID {
		keys, err := repositories.NewAPIKeyRepo(tx).ListByAgentEnvironment(context.Background(), ou, project, agent, env)
		require.NoError(t, err)
		ids := make([]uuid.UUID, 0, len(keys))
		for _, k := range keys {
			ids = append(ids, k.UUID)
		}
		return ids
	}

	dev, prod, provider := uuid.New(), uuid.New(), uuid.New()
	configA, mcpConfigA, configB := addConfig("agent-a", "Chat LLM"), addConfig("agent-a", "Tools"), addConfig("agent-b", "Chat LLM")

	aDevProxy := addProxy(configA, dev, provider, "a-dev-proxy")
	addProxy(configA, prod, provider, "a-prod-proxy")
	addProxy(configB, dev, provider, "b-dev-proxy")
	mcpArtifact := uuid.New()
	exec(`INSERT INTO env_agent_mcp_mapping (config_uuid, environment_uuid, mcp_proxy_uuid, artifact_uuid) VALUES (?, ?, ?, ?)`,
		mcpConfigA, dev, uuid.New(), mcpArtifact)

	wantADev := []uuid.UUID{
		addKey("a-dev-key", aDevProxy, ou),
		addKey("a-dev-proxy", provider, ou),
		addKey("a-dev-mcp-key", mcpArtifact, ou),
	}
	aProdKey := addKey("a-prod-proxy", provider, ou)
	bDevKey := addKey("b-dev-proxy", provider, ou)
	addKey("created-by-a-user", provider, ou)
	addKey("a-dev-proxy", uuid.New(), ou) // same name on another provider

	require.ElementsMatch(t, wantADev, keysFor("agent-a", dev))
	require.Equal(t, []uuid.UUID{aProdKey}, keysFor("agent-a", prod))
	require.Equal(t, []uuid.UUID{bDevKey}, keysFor("agent-b", dev))

	exec("UPDATE agent_configurations SET name = 'Renamed ' || name WHERE ou_id = ?", ou)
	require.ElementsMatch(t, wantADev, keysFor("agent-a", dev), "renaming a configuration must not unlink its keys")
}
