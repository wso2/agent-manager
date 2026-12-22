//go:build integration

// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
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

// TestListByApplicationUUID_FindsKeysByGeneratedName ties the SQL lookup to scopedProxyIdentifier. The link
// between an agent and its keys is stored nowhere else, so if the name format changes and the query does not,
// agents silently go back to sharing one rate limit.
func TestListByApplicationUUID_FindsKeysByGeneratedName(t *testing.T) {
	const ou, project = "key-lookup-ou", "My Project"
	tx := db.DB(context.Background()).Begin()
	require.NoError(t, tx.Error)
	t.Cleanup(func() { require.NoError(t, tx.Rollback().Error) })
	// Artifact foreign keys are not under test; this applies to this transaction only.
	require.NoError(t, tx.Exec("SET LOCAL session_replication_role = 'replica'").Error)

	addApp := func(agent, env string) uuid.UUID {
		id := uuid.New()
		require.NoError(t, tx.Exec(
			`INSERT INTO ai_applications (uuid, handle, name, agent_id, project_name, environment_name, ou_id)
			 VALUES (?, ?, ?, ?, ?, ?, ?)`, id, agent, agent, agent, project, env, ou,
		).Error)
		return id
	}
	addConfig := func(agent, config string) {
		require.NoError(t, tx.Exec(
			`INSERT INTO agent_configurations (name, agent_id, project_name, ou_id) VALUES (?, ?, ?, ?)`,
			config, agent, project, ou,
		).Error)
	}
	addKey := func(name, keyOU string) uuid.UUID {
		id := uuid.New()
		require.NoError(t, tx.Exec(
			`INSERT INTO api_keys (uuid, name, artifact_uuid, api_key_hash, ou_id) VALUES (?, ?, ?, 'hash', ?)`,
			id, name, uuid.New(), keyOU,
		).Error)
		return id
	}
	keysFor := func(app uuid.UUID) []uuid.UUID {
		keys, err := repositories.NewAPIKeyRepo(tx).ListByApplicationUUID(app.String())
		require.NoError(t, err)
		ids := make([]uuid.UUID, 0, len(keys))
		for _, k := range keys {
			ids = append(ids, k.UUID)
		}
		return ids
	}

	aDev, aProd, bDev := addApp("agent-a", "dev"), addApp("agent-a", "prod"), addApp("agent-b", "dev")
	addConfig("agent-a", "Chat LLM")
	addConfig("agent-a", "日本") // sanitizes to an empty prefix
	addConfig("agent-b", "Chat LLM")

	const providerHash = "-33be111b"
	chatDev := scopedProxyIdentifier(project, "agent-a", "Chat LLM", "dev")
	wantADev := []uuid.UUID{
		addKey(chatDev+providerHash+"-key", ou),   // agent to its proxy
		addKey(chatDev+providerHash+"-proxy", ou), // proxy to the provider
		addKey(chatDev+"-key", ou),                // MCP
		addKey(scopedProxyIdentifier(project, "agent-a", "日本", "dev")+providerHash+"-proxy", ou),
	}
	aProdKey := addKey(scopedProxyIdentifier(project, "agent-a", "Chat LLM", "prod")+providerHash+"-proxy", ou)
	bDevKey := addKey(scopedProxyIdentifier(project, "agent-b", "Chat LLM", "dev")+providerHash+"-proxy", ou)
	addKey("provider-test-openai-9yhqp6zk", ou)            // created by a user
	addKey(chatDev+providerHash+"-proxy", "some-other-ou") // same name in another organization

	require.ElementsMatch(t, wantADev, keysFor(aDev))
	require.Equal(t, []uuid.UUID{aProdKey}, keysFor(aProd))
	require.Equal(t, []uuid.UUID{bDevKey}, keysFor(bDev))
}
