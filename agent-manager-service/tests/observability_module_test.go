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
	"encoding/base64"
	"encoding/json"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
	"gopkg.in/yaml.v3"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/api"
	"github.com/wso2/agent-manager/agent-manager-service/app"
	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/coreext"
	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/db/dbtest"
	"github.com/wso2/agent-manager/agent-manager-service/fileauth"
	"github.com/wso2/agent-manager/agent-manager-service/internal/migrate"
	"github.com/wso2/agent-manager/agent-manager-service/internal/modhost"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/jwtassertion"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/gatewaykeyv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/query"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store/memory"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/services"
	"github.com/wso2/agent-manager/agent-manager-service/wiring"
)

const tracesReadScope = obsproto.UserTracesScope

// obsOrg is an organization signed in with the module's permission (full)
// and without it (limited), with the project and agent withAgents gives it.
type obsOrg struct {
	id, handle         string
	projectID, agentID string
	full, limited      http.Handler
}

// obsWorld is the observability module on the integration database, off until
// a test restarts it on, with two organizations.
type obsWorld struct {
	host     *modhost.Host
	db       *gorm.DB
	a, b     obsOrg
	internal http.Handler
	signer   services.WorkloadTokenSigner
	// restart stops this world's host and boots a new one with the modules in
	// on, on the same database and organizations.
	restart func(on ...string) obsWorld
}

func newObsWorld(t *testing.T, more ...modkit.Module) obsWorld {
	t.Helper()
	database := db.GetDB() // not db.DB: its operation timeout would run out before a later restart
	mods := append([]modkit.Module{observability.New()}, more...)
	err := migrate.ApplyAll(context.Background(), dbtest.AdminDB(t), config.GetConfig().Database.Driver, mods)
	require.NoError(t, err)

	params := func(auth jwtassertion.Middleware) *wiring.AppParams {
		p, err := wiring.InitializeTestAppParamsWithClientMocks(config.GetConfig(), database, auth,
			wiring.TestClients{PlatformRepository: repositories.NewPlatformRepo(database)})
		require.NoError(t, err)
		return p
	}
	newOrg := func() obsOrg {
		id := uuid.Must(uuid.NewV7()).String()
		return obsOrg{id: id, handle: "obs-" + id[len(id)-8:]}
	}
	a, b := newOrg(), newOrg()
	full := params(moduleAuth(a.id, a.handle, tracesReadScope))

	var stopCurrent func()
	var start func(on ...string) obsWorld
	start = func(on ...string) obsWorld {
		if stopCurrent != nil {
			stopCurrent()
		}
		ctx, cancel := context.WithCancel(context.Background())
		host := modhost.NewWith(database, config.GetConfig().Database.Driver, slog.New(slog.DiscardHandler), mods)
		host.EventRetryBase = 200 * time.Millisecond
		stop, err := app.StartModules(ctx, host, on, database, full)
		require.NoError(t, err)
		stopCurrent = func() {
			stop()
			cancel()
			coreext.Set(nil)
			rbac.SetCurrent(rbac.NewRegistry())
		}
		w := obsWorld{host: host, db: database, a: a, b: b, restart: start}
		for _, o := range []*obsOrg{&w.a, &w.b} {
			o.full = api.MakeHTTPHandlerWithModules(params(moduleAuth(o.id, o.handle, tracesReadScope)), nil, nil, host)
			o.limited = api.MakeHTTPHandlerWithModules(params(moduleAuth(o.id, o.handle)), nil, nil, host)
		}
		w.internal = api.MakeInternalHTTPHandlerWithModules(full, host)
		w.signer = full.AgentTokenManagerService.(services.WorkloadTokenSigner)
		return w
	}
	w := start()
	t.Cleanup(func() {
		stopCurrent()
		// Emptied, so the next test finds no queued deletes, reports or live
		// credentials of this one.
		_, _ = w.host.RevokeAllCredentials(audit.WithRecorder(context.Background(), audit.NewNoopRecorder()), observability.Name)
		for _, table := range []string{"mod_observability_span_deletes", "mod_observability_reports"} {
			_ = database.Exec("DELETE FROM " + table).Error
		}
	})
	return w
}

// The project and agent both organizations hold, by the same names.
const obsProject, obsAgent = "obsproj", "obsagent"

// withAgents gives both organizations the project and agent, and records
// their IDs.
func (w *obsWorld) withAgents(t *testing.T) {
	t.Helper()
	for _, o := range []*obsOrg{&w.a, &w.b} {
		code, body := w.call(t, o.full, http.MethodPost, "/api/v1/projects", projectDocument(obsProject, obsProject, nil))
		require.Equal(t, http.StatusAccepted, code, string(body))
		code, body = w.call(t, o.full, http.MethodPost, "/api/v1/agents", map[string]any{
			"apiVersion": "ai-control-plane.choreolabs.com/v1", "kind": "Agent",
			"metadata": map[string]any{"name": obsAgent, "annotations": map[string]any{"ai-control-plane.choreolabs.com/project-id": obsProject}},
			"spec": map[string]any{
				"displayName":  obsAgent,
				"provisioning": map[string]any{"type": "external"},
				"agentType":    map[string]any{"type": "external-agent-api"},
			},
		})
		require.Equal(t, http.StatusAccepted, code, string(body))
		o.projectID, o.agentID = resolveIDs(t, w.db, o.id, obsProject, obsAgent)
	}
}

// resolveIDs returns the IDs of the named project and agent in an organization.
func resolveIDs(t *testing.T, database *gorm.DB, orgID, project, agent string) (string, string) {
	t.Helper()
	ctx := modkit.WithOrgID(context.Background(), orgID)
	core := repositories.NewCoreReadAPI(database, nil, nil)
	p, err := core.GetProjectByName(ctx, orgID, project)
	require.NoError(t, err)
	a, err := core.GetAgentByName(ctx, orgID, project, agent)
	require.NoError(t, err)
	return p.ID, a.ID
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	if s, ok := v.(string); ok {
		return s
	}
	b, err := json.Marshal(v)
	require.NoError(t, err)
	return string(b)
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

	code, _ := w.call(t, w.a.full, http.MethodGet, "/api/v1/observability/setup", nil)
	assert.Equal(t, http.StatusNotImplemented, code, "while the module is off")

	w = w.restart(observability.Name)
	for _, h := range []http.Handler{w.a.full, w.a.limited, w.b.limited} {
		code, body := w.call(t, h, http.MethodGet, "/api/v1/observability/setup", nil)
		require.Equal(t, http.StatusOK, code, string(body))
		var setup map[string]string
		require.NoError(t, json.Unmarshal(body, &setup))
		assert.Equal(t, map[string]string{"otlpEndpoint": "https://otel.example.com", "queryUrl": "https://traces.example.com"}, setup)
	}

	w = w.restart()
	code, _ = w.call(t, w.a.full, http.MethodGet, "/api/v1/observability/setup", nil)
	assert.Equal(t, http.StatusNotImplemented, code, "after a restart with the module off")
}

// signIn signs an admin of o in with file login and returns their token.
func signIn(t *testing.T, o obsOrg) string {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte("pw"), bcrypt.MinCost)
	require.NoError(t, err)
	users, err := yaml.Marshal(fileauth.UserFile{
		Organization: fileauth.Organization{Handle: o.handle, UUID: o.id},
		Users:        []fileauth.User{{Username: "jane", PasswordHash: string(hash), Roles: []string{rbac.RoleAdmin}}},
	})
	require.NoError(t, err)
	cfg := *config.GetConfig()
	cfg.AuthMode = config.AuthModeFile
	cfg.DefaultOrg.OUID, cfg.DefaultOrg.Handle = o.id, o.handle
	cfg.FileAuth.UsersPath = filepath.Join(t.TempDir(), "users.yaml")
	require.NoError(t, os.WriteFile(cfg.FileAuth.UsersPath, users, 0o600))
	svc, err := fileauth.NewService(&cfg, slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	token, _, err := svc.Login(audit.WithRecorder(context.Background(), audit.NewNoopRecorder()), "jane", "pw")
	require.NoError(t, err)
	return token
}

// TestObservabilityUserTokens: observability-query, holding one trace of each
// organization's agent and the core's public keys, reads the token file login
// gives a user: each reads only their own organization's traces, with the
// permission to. The core's agent keys and heartbeat tokens, signed with the
// same key, are refused.
func TestObservabilityUserTokens(t *testing.T) {
	w := newObsWorld(t)
	w = w.restart(observability.Name)
	w.withAgents(t)

	code, jwks := w.call(t, w.a.full, http.MethodGet, "/auth/external/jwks.json", nil)
	require.Equal(t, http.StatusOK, code, string(jwks))
	keysFile := filepath.Join(t.TempDir(), "jwks.json")
	require.NoError(t, os.WriteFile(keysFile, jwks, 0o600))
	keys, err := query.LoadKeys(keysFile)
	require.NoError(t, err)
	traces := memory.New()
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	for _, o := range []obsOrg{w.a, w.b} {
		traces.Add(store.Scope{OrgID: o.id, ProjectID: o.projectID, AgentID: o.agentID},
			store.Trace{TraceID: "trace-" + o.handle, StartTime: at}, store.SpanDetails{SpanID: "root", StartTime: at})
	}
	users := query.UserTokens{Keys: keys, Issuers: []string{"amp-file-auth"}, Audiences: []string{"urn:wso2:amp"}}
	srv := query.NewServer(traces, users, nil, slog.New(slog.DiscardHandler)).Handler()
	list := func(o obsOrg, token string) (int, string) {
		q := url.Values{
			"projectId": {o.projectID}, "agentId": {o.agentID},
			"startTime": {at.Add(-time.Minute).Format(time.RFC3339)}, "endTime": {at.Add(time.Minute).Format(time.RFC3339)},
		}
		code, body := w.call(t, srv, http.MethodGet, "/traces?"+q.Encode(), nil, "Authorization", "Bearer "+token)
		return code, string(body)
	}

	for _, pair := range [][2]obsOrg{{w.a, w.b}, {w.b, w.a}} {
		own, other := pair[0], pair[1]
		token := signIn(t, own)
		code, body := list(own, token)
		assert.Equal(t, http.StatusOK, code, body)
		assert.Contains(t, body, "trace-"+own.handle)
		code, body = list(other, token)
		assert.Equal(t, http.StatusOK, code, body)
		assert.NotContains(t, body, "trace-", "another organization's agent")
	}
	code, body := list(w.a, w.heartbeat(t))
	assert.Equal(t, http.StatusUnauthorized, code, "a heartbeat token: "+body)
	code, raw := w.call(t, w.a.full, http.MethodPost, "/api/v1/agents/"+obsAgent+"/token?project="+obsProject, map[string]any{})
	require.Equal(t, http.StatusOK, code, string(raw))
	var key struct {
		Token string `json:"token"`
	}
	require.NoError(t, json.Unmarshal(raw, &key))
	code, body = list(w.a, key.Token)
	assert.Equal(t, http.StatusUnauthorized, code, "an agent key: "+body)
}

// heartbeat signs observability-query in and returns its workload token.
func (w obsWorld) heartbeat(t *testing.T) string {
	t.Helper()
	cred, err := w.host.IssueCredential(audit.WithRecorder(context.Background(), audit.NewNoopRecorder()),
		observability.Name, observability.QueryWorkload, observability.QueryWorkload)
	require.NoError(t, err)
	code, body := w.call(t, w.internal, http.MethodPost, "/api/internal/v1/workloads/heartbeat",
		map[string]string{"credential": cred.Secret, "protocol": obsproto.Protocol, "instance": "q-0", "version": "test"})
	require.Equal(t, http.StatusOK, code, string(body))
	var beat struct {
		Token string `json:"token"`
	}
	require.NoError(t, json.Unmarshal(body, &beat))
	return beat.Token
}

// TestObservabilityQueryWorkload: the module is degraded until an
// observability-query instance heartbeats with its credential; its token then
// carries its scopes, never traces.read.
func TestObservabilityQueryWorkload(t *testing.T) {
	w := newObsWorld(t)
	ctx := context.Background()
	w = w.restart(observability.Name)

	h, err := w.host.Health(ctx, observability.Name)
	require.NoError(t, err)
	assert.Equal(t, "degraded", h.Status)
	names := map[string]bool{}
	for _, wl := range h.Workloads {
		names[wl.Name] = wl.Required
	}
	assert.Equal(t, map[string]bool{observability.QueryWorkload: true}, names)

	token := w.heartbeat(t)
	payload, err := base64.RawURLEncoding.DecodeString(strings.Split(token, ".")[1])
	require.NoError(t, err)
	var claims struct {
		Scope string `json:"scope"`
		Wl    string `json:"wl"`
	}
	require.NoError(t, json.Unmarshal(payload, &claims))
	assert.Equal(t, obsproto.ScopeTracesDelete+" "+obsproto.ScopeHealthReport+" "+obsproto.ScopeGatewayKeysRead, claims.Scope)
	assert.Equal(t, observability.QueryWorkload, claims.Wl)

	h, err = w.host.Health(ctx, observability.Name)
	require.NoError(t, err)
	assert.Equal(t, "ok", h.Status, h.Reasons)
	assert.Equal(t, "observability-query has not reported yet", h.Detail["report"])
	assert.Equal(t, "unknown: observability-query has not reported yet", h.Detail["otel-collector"])
	assert.Equal(t, "unknown: observability-query has not reported yet", h.Detail["keys"])

	// Its report is the module's health detail; only its token may send one.
	reachable := true
	report := obsproto.Report{Store: "clickhouse", StoreReachable: &reachable, KeysFileAgeSeconds: 12}
	code, _ := w.call(t, w.internal, http.MethodPost, "/m/observability/internal/report", report)
	assert.Equal(t, http.StatusUnauthorized, code, "no token")
	code, _ = w.call(t, w.internal, http.MethodPost, "/m/observability/internal/report", report, "Authorization", "Bearer "+signIn(t, w.a))
	assert.Equal(t, http.StatusUnauthorized, code, "a user token")
	code, body := w.call(t, w.internal, http.MethodPost, "/m/observability/internal/report", report, "Authorization", "Bearer "+token)
	require.Equal(t, http.StatusNoContent, code, string(body))
	h, err = w.host.Health(ctx, observability.Name)
	require.NoError(t, err)
	assert.Equal(t, "clickhouse", h.Detail["store"])
	assert.Equal(t, true, h.Detail["storeReachable"])
	assert.Contains(t, h.Detail["notes"], "no spans in the last day: the collector may be down, or no agent is sending")
	assert.Equal(t, "no spans in the last day", h.Detail["otel-collector"])
	assert.Equal(t, "loaded or fetched 12 s ago", h.Detail["keys"])
}

// TestObservabilitySpanDeletes: deleting an agent queues its span delete,
// which only observability-query's heartbeat token leases and completes; a
// user token, or another token for the module, is refused there.
func TestObservabilitySpanDeletes(t *testing.T) {
	w := newObsWorld(t)
	w = w.restart(observability.Name)
	w.withAgents(t)
	for _, o := range []obsOrg{w.a, w.b} {
		code, body := w.call(t, o.full, http.MethodDelete, "/api/v1/agents/"+obsAgent+"?project="+obsProject, nil)
		require.Equal(t, http.StatusNoContent, code, string(body))
	}
	queued := func() map[string]string {
		var rows []struct{ OrgID, AgentID string }
		require.NoError(t, w.db.Table("mod_observability_span_deletes").Select("org_id, agent_id").
			Where("org_id IN ?", []string{w.a.id, w.b.id}).Scan(&rows).Error)
		out := map[string]string{}
		for _, r := range rows {
			out[r.OrgID] = r.AgentID
		}
		return out
	}
	eventually(t, "both agents' span deletes queued", func() bool { return len(queued()) == 2 })
	assert.Equal(t, map[string]string{w.a.id: w.a.agentID, w.b.id: w.b.agentID}, queued())

	lease := func(token string) (int, obsproto.LeaseResponse) {
		code, body := w.call(t, w.internal, http.MethodPost, "/m/observability/internal/deletes/lease",
			obsproto.LeaseRequest{Max: 10}, "Authorization", "Bearer "+token)
		var resp obsproto.LeaseResponse
		if code == http.StatusOK {
			require.NoError(t, json.Unmarshal(body, &resp))
		}
		return code, resp
	}
	code, _ := lease(signIn(t, w.a))
	assert.Equal(t, http.StatusUnauthorized, code, "a user token")
	issued, _, err := w.signer.IssueWorkload(modkit.Workload{Module: observability.Name, Subject: "run:x", Scopes: []string{obsproto.ScopeTracesDelete}}, time.Minute)
	require.NoError(t, err)
	code, _ = lease(issued)
	assert.Equal(t, http.StatusForbidden, code, "a token with the scope that names no workload")
	code, _ = lease("")
	assert.Equal(t, http.StatusUnauthorized, code)

	code, resp := lease(w.heartbeat(t))
	require.Equal(t, http.StatusOK, code)
	require.Len(t, resp.Tasks, 2)
	token := w.heartbeat(t)
	for _, task := range resp.Tasks {
		assert.Equal(t, queued()[task.OrgID], task.AgentID)
		code, body := w.call(t, w.internal, http.MethodPost, "/m/observability/internal/deletes/done",
			obsproto.DoneRequest{ID: task.ID, LeaseID: task.LeaseID}, "Authorization", "Bearer "+token)
		assert.Equal(t, http.StatusNoContent, code, string(body))
	}
	assert.Empty(t, queued())

	w = w.restart()
	code, _ = lease(token)
	assert.Equal(t, http.StatusUnauthorized, code, "the module off")
}

// gatewayKeysModule stands in for the AI Gateway: it provides gateway.keys/v1 with keys.
type gatewayKeysModule struct{ keys []gatewaykeyv1.JWK }

const gatewayKeysModuleName = "gwkeys"

func (gatewayKeysModule) Manifest() modkit.Manifest {
	return modkit.Manifest{Name: gatewayKeysModuleName, CoreAPI: modkit.CoreAPIVersion}
}
func (gatewayKeysModule) Migrations() fs.FS        { return nil }
func (gatewayKeysModule) DeleteHooks(modkit.Hooks) {}
func (m gatewayKeysModule) Start(_ context.Context, rt modkit.Runtime) error {
	modkit.Provide(rt, gatewaykeyv1.ID, gatewaykeyv1.Keys(m))
	return nil
}
func (m gatewayKeysModule) PublicKeys(context.Context) ([]gatewaykeyv1.JWK, error) {
	return m.keys, nil
}

// TestObservabilityGatewayKeys: GET /gateway-keys hands observability-query's
// heartbeat token the keys of the module that provides gateway.keys/v1, none
// while no such module is on, and answers no other token.
func TestObservabilityGatewayKeys(t *testing.T) {
	key := gatewaykeyv1.JWK{Kty: "RSA", Kid: uuid.NewString(), Use: "sig", Alg: "RS256", N: "n", E: "AQAB"}
	w := newObsWorld(t, gatewayKeysModule{keys: []gatewaykeyv1.JWK{key}})
	get := func(token string) (int, []byte) {
		return w.call(t, w.internal, http.MethodGet, "/m/observability/internal/gateway-keys", nil, "Authorization", "Bearer "+token)
	}

	w = w.restart(observability.Name)
	code, body := get(w.heartbeat(t))
	require.Equal(t, http.StatusOK, code, string(body))
	assert.JSONEq(t, `{"keys":[]}`, string(body), "no module that is on provides gateway keys")

	w = w.restart(observability.Name, gatewayKeysModuleName)
	token := w.heartbeat(t)
	code, body = get(token)
	require.Equal(t, http.StatusOK, code, string(body))
	var set struct {
		Keys []gatewaykeyv1.JWK `json:"keys"`
	}
	require.NoError(t, json.Unmarshal(body, &set))
	assert.Equal(t, []gatewaykeyv1.JWK{key}, set.Keys)

	code, _ = get(signIn(t, w.a))
	assert.Equal(t, http.StatusUnauthorized, code, "a user token")
	issued, _, err := w.signer.IssueWorkload(modkit.Workload{Module: observability.Name, Subject: "run:x", Scopes: []string{obsproto.ScopeTracesDelete}}, time.Minute)
	require.NoError(t, err)
	code, _ = get(issued)
	assert.Equal(t, http.StatusForbidden, code, "a token without the scope")

	w = w.restart(gatewayKeysModuleName)
	code, _ = get(token)
	assert.Equal(t, http.StatusUnauthorized, code, "the module off")
}
