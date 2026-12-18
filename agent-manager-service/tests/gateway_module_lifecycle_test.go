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
	"encoding/json"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/internal/modhost"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/jwtassertion"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/spankeyv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gatewaytoken"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
	"github.com/wso2/agent-manager/agent-manager-service/tests/apitestutils"
	"github.com/wso2/agent-manager/agent-manager-service/wiring"
)

// The AI Gateway starts when the modules list turns it on: its routes answer, its worker registers the
// configured default gateway, and the drift scan lease its migration seeds is there. With the module off, its
// operations answer 501 and nothing is built.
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
	assert.Empty(t, off.APIRoutes(), "a module that is off serves nothing")

	// Another test of this package may have left a gateway built before the settings above.
	aigateway.SetCurrent(nil)

	app, _ := apitestutils.MakeAppClientWithWorkers(t, wiring.TestClients{
		PlatformRepository: apitestutils.CreateMockPlatformRepository(),
		SecretMgmtClient:   apitestutils.CreateMockSecretManagementClient(),
	}, jwtassertion.NewMockMiddleware(t))
	rr := httptest.NewRecorder()
	app.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/v1/gateways", nil))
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

// The AI Gateway starts, its worker included, while the observability module
// is off: it registers its default gateway and writes no gateway key file,
// lists gateway keys, and its make route answers 501 naming observability.
func TestGatewayModuleStartsWithObservabilityOff(t *testing.T) {
	if config.GetConfig().Database.Driver != "sqlite" {
		t.Skip("runs the gateway's background workers; runs on SQLite, where packages run serially")
	}
	token, err := gatewaytoken.New()
	require.NoError(t, err)
	keyFile := filepath.Join(t.TempDir(), "span-key")
	t.Setenv("MODULE_AI_GATEWAY_DEFAULT_GATEWAY_NAME", "lifecycle-gw")
	t.Setenv("MODULE_AI_GATEWAY_DEFAULT_GATEWAY_VHOST", "http://lifecycle-gw.localhost:19080")
	t.Setenv("MODULE_AI_GATEWAY_DEFAULT_GATEWAY_TOKEN", token)
	t.Setenv("MODULE_AI_GATEWAY_DEFAULT_GATEWAY_SPAN_KEY_FILE", keyFile)
	aigateway.SetCurrent(nil)
	// The test above registers the same gateway, as the default environment
	// takes only one: deleted, it is this worker's to register again.
	var registered []gwmodels.Gateway
	require.NoError(t, db.GetDB().Where("name = ?", "lifecycle-gw").Find(&registered).Error)
	for _, gw := range registered {
		require.NoError(t, gwrepo.NewGatewayRepo(db.GetDB()).Delete(gw.UUID.String(), gw.OUID))
	}

	app, host := apitestutils.MakeAppClientWithWorkers(t, wiring.TestClients{
		PlatformRepository: apitestutils.CreateMockPlatformRepository(),
		SecretMgmtClient:   apitestutils.CreateMockSecretManagementClient(),
	}, jwtassertion.NewMockMiddleware(t))
	_, on := host.Capability(spankeyv1.GatewayKeys.ID())
	require.False(t, on, "the observability module is on")
	assert.Eventually(t, func() bool {
		var n int64
		require.NoError(t, db.GetDB().Raw(`SELECT count(*) FROM mod_ai_gateway_gateways WHERE name = 'lifecycle-gw'`).Scan(&n).Error)
		return n == 1
	}, 10*time.Second, 100*time.Millisecond, "the worker registers the default gateway")

	gw := gwtest.GatewayIn(t, db.GetDB(), jwtassertion.MockOUID, "both")
	path := "/api/v1/gateways/" + gw.UUID.String() + "/gateway-keys"
	rr := httptest.NewRecorder()
	app.ServeHTTP(rr, httptest.NewRequest(http.MethodPost, path, nil))
	require.Equal(t, http.StatusNotImplemented, rr.Code, rr.Body.String())
	var body map[string]string
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &body))
	assert.Equal(t, "module_disabled", body["code"])
	assert.Equal(t, "observability", body["module"])
	rr = httptest.NewRecorder()
	app.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, path, nil))
	assert.Equal(t, http.StatusOK, rr.Code, rr.Body.String())

	_, err = os.Stat(keyFile)
	assert.ErrorIs(t, err, fs.ErrNotExist, "a gateway key file while observability is off")
}
