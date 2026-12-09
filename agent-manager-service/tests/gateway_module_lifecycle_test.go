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
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/internal/modhost"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/jwtassertion"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gatewaytoken"
	"github.com/wso2/agent-manager/agent-manager-service/tests/apitestutils"
	"github.com/wso2/agent-manager/agent-manager-service/wiring"
)

// The AI Gateway starts when the modules list turns it on: its routes answer, its worker registers the
// configured default gateway, and the drift scan lease its migration seeds is there. With the module off, its
// routes answer 404 and nothing is built.
func TestGatewayModuleFollowsTheModulesList(t *testing.T) {
	// The module's workers act on every organization. On PostgreSQL the
	// packages share one database in parallel, so they would place and render
	// other packages' rows mid-test; SQLite runs them serially.
	if config.GetConfig().Database.Driver != "sqlite" {
		t.Skip("runs the gateway's background workers; runs on SQLite, where packages run serially")
	}
	token, err := gatewaytoken.New()
	require.NoError(t, err)
	t.Setenv("MODULE_AI_GATEWAY_DEFAULT_GATEWAY_NAME", "lifecycle-gw")
	t.Setenv("MODULE_AI_GATEWAY_DEFAULT_GATEWAY_VHOST", "http://lifecycle-gw.localhost:19080")
	t.Setenv("MODULE_AI_GATEWAY_DEFAULT_GATEWAY_TOKEN", token)

	var gw []modkit.Module
	for _, m := range modkit.Registered() {
		if m.Manifest().Name == aigateway.Name {
			gw = append(gw, m)
		}
	}
	off := modhost.NewWith(db.GetDB(), config.GetConfig().Database.Driver, slog.New(slog.DiscardHandler), gw)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	require.NoError(t, off.Boot(ctx, nil))
	rr := httptest.NewRecorder()
	off.ServeAPI().ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/m/ai-gateway/gateways", nil))
	assert.Equal(t, http.StatusNotFound, rr.Code, "a module that is off serves nothing")

	// Another test of this package may have left a gateway built before the settings above.
	aigateway.SetCurrent(nil)

	app, _ := apitestutils.MakeAppClientWithWorkers(t, wiring.TestClients{
		PlatformRepository: apitestutils.CreateMockPlatformRepository(),
		SecretMgmtClient:   apitestutils.CreateMockSecretManagementClient(),
	}, jwtassertion.NewMockMiddleware(t))
	rr = httptest.NewRecorder()
	app.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/m/ai-gateway/gateways", nil))
	assert.Equal(t, http.StatusOK, rr.Code)
	require.NotNil(t, aigateway.Current())
	var leases int64
	require.NoError(t, db.GetDB().Raw(`SELECT count(*) FROM mod_ai_gateway_locks WHERE name = 'drift_scan'`).Scan(&leases).Error)
	assert.EqualValues(t, 1, leases, "the drift scan lease the migration seeds")
	assert.Eventually(t, func() bool {
		var n int64
		require.NoError(t, db.GetDB().Raw(`SELECT count(*) FROM mod_ai_gateway_gateways WHERE name = 'lifecycle-gw'`).Scan(&n).Error)
		return n == 1
	}, 10*time.Second, 100*time.Millisecond, "the worker registers the configured default gateway")
}
