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
	"context"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/db/dbtest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
)

// A deleted agent's teardown revokes what that agent held, by its id: an agent
// created with the same project and name before the teardown runs keeps its
// own configurations and keys.
func TestTeardownAfterRecreateWithSameName(t *testing.T) {
	a := newRouteAPIWithRealCore(t)
	project := "td-proj"
	dbtest.EnsureProject(t, a.db, a.org, project)
	gw := gwtest.Gateway(t, a.db, a.org, gwmodels.GatewayRoleBoth)
	provider := unique("tdprov")
	agCreateProvider(t, a, provider, gw)

	name := unique("td")
	create := func() uuid.UUID {
		t.Helper()
		expect(t, a.raw(http.MethodPost, "/api/v1/agents", map[string]any{
			"apiVersion": "ai-control-plane.choreolabs.com/v1", "kind": "Agent",
			"metadata": map[string]any{"name": name, "annotations": map[string]any{"ai-control-plane.choreolabs.com/project-id": project}},
			"spec": map[string]any{
				"displayName":  name,
				"provisioning": map[string]any{"type": "external"},
				"agentType":    map[string]any{"type": "external-agent-api"},
			},
		}), http.StatusAccepted)
		return dbtest.EnsureAgent(t, a.db, a.org, project, name)
	}
	// proxies are the LLM proxies of the agent's configurations.
	proxies := func(agent uuid.UUID) []uuid.UUID {
		t.Helper()
		var ids []uuid.UUID
		require.NoError(t, a.db.Table("mod_ai_gateway_agent_model_config_llm l").
			Joins("JOIN mod_ai_gateway_agent_model_configs c ON c.id = l.config_id").
			Where("c.agent_id = ?", agent).Pluck("l.llm_proxy_id", &ids).Error)
		require.NotEmpty(t, ids)
		return ids
	}
	// keys counts the API keys on the proxies.
	keys := func(proxies []uuid.UUID) int64 {
		t.Helper()
		var n int64
		require.NoError(t, a.db.Table("mod_ai_gateway_api_keys").Where("artifact_id IN ?", proxies).Count(&n).Error)
		return n
	}
	configs := func(agent uuid.UUID) int64 {
		t.Helper()
		var n int64
		require.NoError(t, a.db.Table("mod_ai_gateway_agent_model_configs").Where("agent_id = ?", agent).Count(&n).Error)
		return n
	}

	// modelConfig is an LLM configuration document of the agent binding the provider.
	modelConfig := func(cfgName string) map[string]any {
		doc := agModelConfigBody(cfgName, provider)
		doc["metadata"].(map[string]any)["annotations"] = agAnnotations(project, name)
		return doc
	}

	old := create()
	expect(t, a.do(http.MethodPost, agentPathIn(project, name, "/model-configs"), modelConfig("chat")), http.StatusCreated)
	oldProxies := proxies(old)
	require.Positive(t, keys(oldProxies), "the configuration holds a key")
	expect(t, a.raw(http.MethodDelete, "/api/v1/agents/"+name+"?project="+project, nil), http.StatusNoContent)

	// The same name again, before the old agent's teardown has run. Its configuration has a name of its own:
	// the old one's LLM proxy, named after the agent and configuration, is still there.
	recreated := create()
	require.NotEqual(t, old, recreated)
	newCfg := agUID(t, expect(t, a.do(http.MethodPost, agentPathIn(project, name, "/model-configs"), modelConfig("chat-2")), http.StatusCreated))
	newProxies := proxies(recreated)
	newKeys := keys(newProxies)
	require.Positive(t, newKeys)

	require.NoError(t, aigateway.Current().AgentGateway.TeardownAgent(context.Background(), old.String()))

	assert.Zero(t, configs(old), "the deleted agent's configuration is revoked")
	assert.Zero(t, keys(oldProxies), "and its keys")
	assert.EqualValues(t, 1, configs(recreated), "the new agent keeps its configuration")
	assert.Equal(t, newKeys, keys(newProxies), "and its keys")
	expect(t, a.do(http.MethodGet, agentPathIn(project, name, "/model-configs/"+newCfg), nil), http.StatusOK)
	var teardowns int64
	require.NoError(t, a.db.Table("mod_ai_gateway_agent_teardowns").Where("agent_id = ?", old).Count(&teardowns).Error)
	assert.Zero(t, teardowns, "the teardown is done")
}
