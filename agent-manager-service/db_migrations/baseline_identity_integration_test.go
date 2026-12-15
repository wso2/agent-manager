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

package dbmigrations

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/pkg/dberr"
)

func TestSQLiteAgentIdentityKeysAndCascade(t *testing.T) {
	g := openMigratedSQLite(t)
	now := time.Now().UTC()
	org, otherOrg, project := uuid.NewString(), uuid.NewString(), uuid.NewString()
	agent, otherAgent := uuid.NewString(), uuid.NewString()
	require.NoError(t, g.Exec("INSERT INTO projects (id, org_id, name, display_name, created_at, updated_at) VALUES (?, ?, 'p', 'P', ?, ?)", project, org, now, now).Error)
	for _, row := range []struct{ id, name string }{{agent, "a"}, {otherAgent, "b"}} {
		require.NoError(t, g.Exec(`INSERT INTO agents (id, org_id, project_id, name, display_name, provisioning_type, created_at, updated_at)
			VALUES (?, ?, ?, ?, 'A', 'external', ?, ?)`, row.id, org, project, row.name, now, now).Error)
	}
	insert := func(id, orgID, agentID, hash, source string) error {
		return g.Exec(`INSERT INTO agent_external_identities
			(id, org_id, agent_id, source, issuer, claims, claims_hash, created_at, updated_at)
			VALUES (?, ?, ?, ?, 'https://idp.example.com', '[{"claim":"sub","value":"a"}]', ?, ?, ?)`,
			id, orgID, agentID, source, hash, now, now).Error
	}
	require.NoError(t, insert(uuid.NewString(), org, agent, "hash-a", "trusted_idp"))
	assert.True(t, dberr.IsDuplicateKey(insert(uuid.NewString(), org, agent, "hash-b", "trusted_idp")), "one identity per agent")
	assert.True(t, dberr.IsDuplicateKey(insert(uuid.NewString(), org, otherAgent, "hash-a", "trusted_idp")), "one owner per identity hash in an org")
	assert.True(t, dberr.IsForeignKeyViolation(insert(uuid.NewString(), otherOrg, otherAgent, "hash-c", "trusted_idp")), "identity cannot point at another org's agent")
	assert.Error(t, insert(uuid.NewString(), org, otherAgent, "hash-d", "unknown"), "unknown sources are refused")
	assert.Error(t, insert(uuid.NewString(), org, otherAgent, "hash-d", "identity_only"), "module-backed sources are refused until implemented")
	assert.Error(t, insert(uuid.NewString(), org, otherAgent, "hash-d", "acp_managed"), "module-backed sources are refused until implemented")
	require.NoError(t, insert(uuid.NewString(), org, otherAgent, "hash-d", "trusted_idp"))
	require.NoError(t, g.Exec("DELETE FROM agents WHERE id = ? AND org_id = ?", agent, org).Error)
	var count int64
	require.NoError(t, g.Table("agent_external_identities").Where("agent_id = ?", agent).Count(&count).Error)
	assert.Zero(t, count, "agent deletion cascades to its identity without removing another agent's identity")
}
