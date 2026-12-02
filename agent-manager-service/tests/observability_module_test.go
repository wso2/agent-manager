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
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/api"
	"github.com/wso2/agent-manager/agent-manager-service/app"
	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/coreext"
	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/internal/modhost"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/jwtassertion"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store/memory"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/wiring"
)

const tracesReadScope = "amp:observability:traces-read"

// obsOrg is an organization signed in with the module's permission (full)
// and without it (limited).
type obsOrg struct {
	id, handle    string
	full, limited http.Handler
}

// obsWorld is the observability module on the integration database, not yet
// installed, with two organizations.
type obsWorld struct {
	host     *modhost.Host
	a, b     obsOrg
	internal http.Handler
}

func newObsWorld(t *testing.T) obsWorld {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	database := db.DB(context.Background())
	host := modhost.NewWith(database, config.GetConfig().Database.Driver, slog.New(slog.DiscardHandler),
		[]modkit.Module{observability.New(memory.New())})
	host.PollInterval = 50 * time.Millisecond
	host.EventRetryBase = 200 * time.Millisecond
	_, err := host.Migrate(ctx)
	require.NoError(t, err)

	params := func(auth jwtassertion.Middleware) *wiring.AppParams {
		p, err := wiring.InitializeTestAppParamsWithClientMocks(config.GetConfig(), database, auth,
			wiring.TestClients{PlatformRepository: repositories.NewPlatformRepo(database)})
		require.NoError(t, err)
		return p
	}
	newOrg := func() obsOrg {
		id := uuid.Must(uuid.NewV7()).String()
		o := obsOrg{id: id, handle: "obs-" + id[len(id)-8:]}
		o.full = api.MakeHTTPHandlerWithModules(params(moduleAuth(o.id, o.handle, tracesReadScope)), nil, nil, host)
		o.limited = api.MakeHTTPHandlerWithModules(params(moduleAuth(o.id, o.handle)), nil, nil, host)
		return o
	}
	w := obsWorld{host: host, a: newOrg(), b: newOrg()}
	full := params(moduleAuth(w.a.id, w.a.handle, tracesReadScope))
	w.internal = api.MakeInternalHTTPHandlerWithModules(full, host)
	stop, err := app.StartModules(ctx, host, database, full)
	require.NoError(t, err)
	t.Cleanup(func() {
		stop()
		cancel()
		coreext.Set(nil)
		rbac.SetCurrent(rbac.NewRegistry())
		_ = host.Uninstall(context.Background(), observability.Name, false)
	})
	return w
}

// call sends a request to h.
func (w obsWorld) call(t *testing.T, h http.Handler, method, path string, body any, header ...string) (int, []byte) {
	t.Helper()
	return moduleWorld{}.call(t, h, method, path, body, header...)
}

// TestObservabilitySetup: GET /setup answers any signed-in user of the
// organization with the trace endpoint and the query URL, only while the
// module is active.
func TestObservabilitySetup(t *testing.T) {
	t.Setenv("MODULE_OBSERVABILITY_OTLP_ENDPOINT", "https://otel.example.com/")
	t.Setenv("MODULE_OBSERVABILITY_QUERY_URL", "https://traces.example.com")
	w := newObsWorld(t)
	ctx := context.Background()

	code, _ := w.call(t, w.a.full, http.MethodGet, "/m/observability/setup", nil)
	assert.Equal(t, http.StatusNotFound, code, "before install")

	_, err := w.host.Install(ctx, observability.Name, false)
	require.NoError(t, err)
	for _, h := range []http.Handler{w.a.full, w.a.limited, w.b.limited} {
		code, body := w.call(t, h, http.MethodGet, "/m/observability/setup", nil)
		require.Equal(t, http.StatusOK, code, string(body))
		var setup map[string]string
		require.NoError(t, json.Unmarshal(body, &setup))
		assert.Equal(t, map[string]string{"otlpEndpoint": "https://otel.example.com", "queryUrl": "https://traces.example.com"}, setup)
	}

	require.NoError(t, w.host.Disable(ctx, observability.Name))
	code, _ = w.call(t, w.a.full, http.MethodGet, "/m/observability/setup", nil)
	assert.Equal(t, http.StatusNotFound, code, "after disable")
}
