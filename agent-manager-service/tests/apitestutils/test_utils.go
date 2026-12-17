// Copyright (c) 2025, Choreo Labs LLC. (https://choreolabs.com).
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

package apitestutils

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"slices"
	"testing"

	"github.com/wso2/agent-manager/agent-manager-service/api"
	"github.com/wso2/agent-manager/agent-manager-service/app"
	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/internal/modhost"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/jwtassertion"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway"
	"github.com/wso2/agent-manager/agent-manager-service/wiring"
)

// MakeAppClientWithDeps creates an HTTP handler with the provided dependencies for testing
// The AI Gateway reads the public policy hub for its policy catalogs. Tests
// must not depend on the network or on what the hub lists today, so the hub
// is off unless a test run sets its URL.
func init() {
	key := config.ModuleConfigKey("ai-gateway", "POLICY_HUB_BASE_URL")
	if _, set := os.LookupEnv(key); !set {
		_ = os.Setenv(key, "none")
	}
}

func MakeAppClientWithDeps(t *testing.T, testClients wiring.TestClients, authMiddleware jwtassertion.Middleware) http.Handler {
	h, _ := MakeAppClientWithHost(t, testClients, authMiddleware)
	return h
}

// MakeAppClientWithHost is MakeAppClientWithDeps that also returns the module
// host. The modules' background workers do not run: they act on every
// organization, and on PostgreSQL other packages' tests share the database
// in parallel, so a worker started here would place and render their rows
// mid-test.
func MakeAppClientWithHost(t *testing.T, testClients wiring.TestClients, authMiddleware jwtassertion.Middleware) (http.Handler, *modhost.Host) {
	return makeAppClient(t, testClients, authMiddleware, false)
}

// MakeAppClientWithModules is MakeAppClientWithHost with more of the linked modules on (by name),
// beside the AI Gateway, for tests of how modules work together.
func MakeAppClientWithModules(t *testing.T, testClients wiring.TestClients, authMiddleware jwtassertion.Middleware, names ...string) (http.Handler, *modhost.Host) {
	return makeAppClient(t, testClients, authMiddleware, false, names...)
}

// MakeAppClientWithWorkers is MakeAppClientWithHost with the modules'
// background workers running, for tests of a module's lifecycle. Such a test
// should run only where packages do not share the database in parallel. The modules
// in names are on too, beside the AI Gateway.
func MakeAppClientWithWorkers(t *testing.T, testClients wiring.TestClients, authMiddleware jwtassertion.Middleware, names ...string) (http.Handler, *modhost.Host) {
	return makeAppClient(t, testClients, authMiddleware, true, names...)
}

// MakeAppClientOn builds the app with exactly the named modules compiled in, and the ones in on started.
func MakeAppClientOn(t *testing.T, testClients wiring.TestClients, authMiddleware jwtassertion.Middleware, compiled, on []string) (http.Handler, *modhost.Host) {
	var mods []modkit.Module
	for _, m := range modkit.Registered() {
		if slices.Contains(compiled, m.Manifest().Name) {
			mods = append(mods, m)
		}
	}
	return buildApp(t, testClients, authMiddleware, false, mods, on)
}

func makeAppClient(t *testing.T, testClients wiring.TestClients, authMiddleware jwtassertion.Middleware, workers bool, also ...string) (http.Handler, *modhost.Host) {
	// The AI Gateway, which the full distribution installs by default, runs
	// on a module host, as in the server: its routes, capabilities and hooks
	// (its finalize hooks remove its rows of a deleted agent).
	var mods []modkit.Module
	on := []string{aigateway.Name}
	for _, m := range modkit.Registered() {
		if name := m.Manifest().Name; name == aigateway.Name || slices.Contains(also, name) {
			mods = append(mods, m)
			if name != aigateway.Name {
				on = append(on, name)
			}
		}
	}
	return buildApp(t, testClients, authMiddleware, workers, mods, on)
}

func buildApp(t *testing.T, testClients wiring.TestClients, authMiddleware jwtassertion.Middleware, workers bool, mods []modkit.Module, on []string) (http.Handler, *modhost.Host) {
	// Use wire to initialize the app parameters with test clients. The plain
	// handle, as the server uses: db.DB(ctx) carries an operation timeout
	// that starts now, which would expire under the module host's workers.
	db := db.GetDB()
	appParams, err := wiring.InitializeTestAppParamsWithClientMocks(config.GetConfig(), db, authMiddleware, testClients)
	if err != nil {
		t.Fatalf("failed to initialize test app params: %v", err)
	}
	host := modhost.NewWith(db, config.GetConfig().Database.Driver, slog.Default(), mods)
	host.NoWorkers = !workers
	// The modules run until the test ends.
	ctx, cancel := context.WithCancel(context.Background())
	stop, err := app.StartModules(ctx, host, on, db, appParams)
	if err != nil {
		cancel()
		t.Fatalf("failed to start the modules: %v", err)
	}
	t.Cleanup(func() { stop(); cancel() })

	// Create HTTP handler
	handler := api.MakeHTTPHandlerWithModules(appParams, nil, nil, host)

	return handler, host
}
