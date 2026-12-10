//go:build integration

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

package gwctl_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/db/dbtest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
)

const svDocProject = "doc-proj"

// An agent document has no extensions: a stray block is ignored, so the agent
// is created without any gateway configuration and the response has none.
func TestAgentDocumentIgnoresExtensions(t *testing.T) {
	a := newRouteAPIWithRealCore(t)
	dbtest.EnsureProject(t, a.db, a.org, svDocProject)
	gw := gwtest.Gateway(t, a.db, a.org, gwmodels.GatewayRoleBoth)
	provider := unique("svdocp")
	agCreateProvider(t, a, provider, gw)

	name := unique("doc")
	created := expect(t, a.raw(http.MethodPost, "/api/v1/agents", map[string]any{
		"apiVersion": "ai-control-plane.choreolabs.com/v1", "kind": "Agent",
		"metadata": map[string]any{"name": name, "annotations": map[string]any{"ai-control-plane.choreolabs.com/project-id": svDocProject}},
		"spec": map[string]any{
			"displayName":  name,
			"provisioning": map[string]any{"type": "external"},
			"agentType":    map[string]any{"type": "external-agent-api"},
			"extensions": map[string]any{"ai-gateway": map[string]any{
				"modelConfig": []any{map[string]any{"providerName": provider}},
				"settings":    map[string]any{"enableApiKeySecurity": true},
			}},
		},
	}), http.StatusAccepted)
	spec, ok := created["spec"].(map[string]any)
	require.True(t, ok, "the response is an agent document")
	assert.NotContains(t, spec, "extensions")

	agentID := dbtest.EnsureAgent(t, a.db, a.org, svDocProject, name)
	for _, table := range []string{"mod_ai_gateway_agent_gateway_settings", "mod_ai_gateway_agent_model_configs"} {
		var n int64
		require.NoError(t, a.db.Table(table).Where("agent_id = ?", agentID).Count(&n).Error)
		assert.Zero(t, n, table)
	}
}
