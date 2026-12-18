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

package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/db/dbtest"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/jwtassertion"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aihub"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/tests/apitestutils"
	"github.com/wso2/agent-manager/agent-manager-service/wiring"
)

// With the AI Hub on beside the real AI Gateway, an MCP proxy offers the AI Hub's plans and the AI Gateway
// counts the MCP proxies that offer a plan, which the plan reports as its usage. A deprecated plan can't be
// offered, and an MCP proxy that offers one can't change its plans until it is removed. Plans are the core's, so
// an MCP proxy offers them with the AI Hub off too.
func TestGatewayTakesPlansFromTheAIHub(t *testing.T) {
	clients := wiring.TestClients{
		PlatformRepository: apitestutils.CreateMockPlatformRepository(),
		SecretMgmtClient:   apitestutils.CreateMockSecretManagementClient(),
	}
	// First the AI Gateway alone; the AI Hub is turned on below, as a restart with it listed would.
	app, _ := apitestutils.MakeAppClientWithModules(t, clients, jwtassertion.NewMockMiddleware(t))
	call := func(method, path string, body any) (int, []byte) {
		var reader *bytes.Reader
		if body == nil {
			reader = bytes.NewReader(nil)
		} else {
			raw, err := json.Marshal(body)
			require.NoError(t, err)
			reader = bytes.NewReader(raw)
		}
		req := httptest.NewRequest(method, path, reader)
		req.Header.Set("Content-Type", "application/json")
		rr := httptest.NewRecorder()
		app.ServeHTTP(rr, req)
		return rr.Code, rr.Body.Bytes()
	}
	proxies := "/api/v2/mcp-proxies"
	// The mocked tokens' organization exists once it has its default environment.
	_, err := repositories.EnsureOrg(context.Background(), db.GetDB(), jwtassertion.MockOUID)
	require.NoError(t, err)
	env := uuid.MustParse(apitestutils.DefaultEnvironmentUUID)
	dbtest.EnvironmentNamed(t, db.GetDB(), jwtassertion.MockOUID, env, "default-"+env.String()[:8])
	// Named in each proxy: the environment collects a gateway per run.
	gw := gwtest.GatewayIn(t, db.GetDB(), jwtassertion.MockOUID, gwmodels.GatewayRoleEgress, env)
	suffix := uuid.NewString()[:8]
	// The MCP servers the proxies below front: a server has one proxy, named after it.
	for _, server := range []string{"no-hub-" + suffix, "offers-" + suffix, "again-" + suffix} {
		code, body := call(http.MethodPost, "/api/v2/mcp-servers", map[string]any{
			"apiVersion": "ai-control-plane.choreolabs.com/v1", "kind": "McpServer",
			"metadata": map[string]any{"name": server},
			"spec":     map[string]any{"displayName": "Plans server", "upstream": map[string]any{"url": "https://1.1.1.1/mcp"}},
		})
		require.Equal(t, http.StatusCreated, code, string(body))
	}
	proxy := func(id string, plans []string) map[string]any {
		return map[string]any{
			"apiVersion": "ai-control-plane.choreolabs.com/v1", "kind": "McpProxy",
			"metadata": map[string]any{"name": id},
			"spec": map[string]any{
				"displayName": "Plans " + id, "version": "v1.0", "context": "/" + id, "mcpServer": id,
				"gateways":          []string{gw.Name},
				"subscriptionPlans": plans,
			},
		}
	}
	plan := "gw-plan-" + suffix

	t.Run("without the AI Hub, an MCP proxy offers the core's plans", func(t *testing.T) {
		coreOnly := "no-hub-plan-" + suffix
		code, body := call(http.MethodPost, plansPath, planDoc(coreOnly, map[string]any{"displayName": "Core only"}))
		require.Equal(t, http.StatusCreated, code, string(body))
		code, body = call(http.MethodPost, proxies, proxy("no-hub-"+suffix, []string{coreOnly}))
		assert.Equal(t, http.StatusCreated, code, string(body))
	})

	app, _ = apitestutils.MakeAppClientWithModules(t, clients, jwtassertion.NewMockMiddleware(t), aihub.Name)
	code, body := call(http.MethodPost, plansPath, planDoc(plan, map[string]any{"displayName": "Gateway plan"}))
	require.Equal(t, http.StatusCreated, code, string(body))

	usage := func(t *testing.T) map[string]any {
		t.Helper()
		code, body := call(http.MethodGet, plansPath+"/"+plan, nil)
		require.Equal(t, http.StatusOK, code, string(body))
		var p struct {
			Status struct {
				Usage map[string]any `json:"usage"`
			} `json:"status"`
		}
		require.NoError(t, json.Unmarshal(body, &p))
		return p.Status.Usage
	}

	t.Run("an MCP proxy offers the plan, which counts it without locking it", func(t *testing.T) {
		assert.EqualValues(t, 0, usage(t)["mcpProxies"])
		code, body := call(http.MethodPost, proxies, proxy("offers-"+suffix, []string{plan}))
		require.Equal(t, http.StatusCreated, code, string(body))
		var created struct {
			Spec struct {
				SubscriptionPlans []string `json:"subscriptionPlans"`
			} `json:"spec"`
		}
		require.NoError(t, json.Unmarshal(body, &created))
		assert.Equal(t, []string{plan}, created.Spec.SubscriptionPlans)
		u := usage(t)
		assert.EqualValues(t, 1, u["mcpProxies"], "counted by the AI Gateway")
		assert.Equal(t, false, u["inUse"], "an offer alone doesn't lock the plan")
		code, body = call(http.MethodPut, plansPath+"/"+plan, planDoc(plan, map[string]any{"displayName": "Renamed"}))
		assert.Equal(t, http.StatusOK, code, string(body))
	})

	t.Run("a deprecated plan stays offered where it was, beside other changes, and can't be offered again", func(t *testing.T) {
		code, body := call(http.MethodDelete, plansPath+"/"+plan, nil)
		require.Equal(t, http.StatusConflict, code, "an offered plan can't be deleted: "+string(body))
		code, body = call(http.MethodPost, plansPath+"/deprecate", map[string]any{"id": plan})
		require.Equal(t, http.StatusOK, code, string(body))
		code, body = call(http.MethodGet, proxies+"/offers-"+suffix, nil)
		require.Equal(t, http.StatusOK, code, string(body))
		assert.Contains(t, string(body), plan, "an existing offer stays")
		code, body = call(http.MethodPost, proxies, proxy("again-"+suffix, []string{plan}))
		assert.Equal(t, http.StatusBadRequest, code, string(body))
		assert.Contains(t, string(body), "deprecated")

		other := "gw-other-" + suffix
		code, body = call(http.MethodPost, plansPath, planDoc(other, map[string]any{"displayName": "Other plan"}))
		require.Equal(t, http.StatusCreated, code, string(body))
		code, body = call(http.MethodPut, proxies+"/offers-"+suffix, proxy("offers-"+suffix, []string{plan}))
		assert.Equal(t, http.StatusOK, code, "the same plans sent back save: "+string(body))
		code, body = call(http.MethodPut, proxies+"/offers-"+suffix, proxy("offers-"+suffix, []string{plan, other}))
		assert.Equal(t, http.StatusOK, code, "another plan beside the deprecated one saves: "+string(body))
		code, body = call(http.MethodPut, proxies+"/offers-"+suffix, proxy("offers-"+suffix, []string{other}))
		assert.Equal(t, http.StatusOK, code, "removing the deprecated plan saves: "+string(body))
		code, body = call(http.MethodPut, proxies+"/offers-"+suffix, proxy("offers-"+suffix, []string{other, plan}))
		assert.Equal(t, http.StatusBadRequest, code, "once removed, it can't be offered again: "+string(body))
		assert.Contains(t, string(body), "deprecated")
		// The proxy goes with its server, from the server's delete event.
		code, body = call(http.MethodDelete, "/api/v2/mcp-servers/offers-"+suffix, nil)
		require.Equal(t, http.StatusNoContent, code, string(body))
		assert.Eventually(t, func() bool { return fmt.Sprint(usage(t)["mcpProxies"]) == "0" }, 15*time.Second, 100*time.Millisecond)
	})
}
