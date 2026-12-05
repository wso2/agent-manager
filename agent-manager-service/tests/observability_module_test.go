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
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/api"
	"github.com/wso2/agent-manager/agent-manager-service/app"
	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/coreext"
	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/db/dbtest"
	"github.com/wso2/agent-manager/agent-manager-service/internal/modhost"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/jwtassertion"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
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

const tracesReadScope = "amp:observability:traces-read"

// obsOrg is an organization signed in with the module's permission (full)
// and without it (limited), with the project and agent withAgents gives it.
type obsOrg struct {
	id, handle         string
	projectID, agentID string
	full, limited      http.Handler
}

// obsWorld is the observability module on the integration database, not yet
// installed, with two organizations.
type obsWorld struct {
	host     *modhost.Host
	db       *gorm.DB
	a, b     obsOrg
	internal http.Handler
	signer   services.WorkloadTokenSigner
	// audited holds what the internal server records.
	audited *auditLog
}

// auditLog keeps the audit events recorded through it.
type auditLog struct {
	mu     sync.Mutex
	events []audit.Event
}

func (l *auditLog) Record(_ context.Context, e audit.Event) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.events = append(l.events, e)
}

func (l *auditLog) RecordSync(ctx context.Context, e audit.Event) error {
	l.Record(ctx, e)
	return nil
}

func (l *auditLog) Close(context.Context) error { return nil }

// count is how many events were recorded.
func (l *auditLog) count() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.events)
}

func newObsWorld(t *testing.T) obsWorld {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	database := db.DB(context.Background())
	mods := []modkit.Module{observability.New()}
	host := modhost.NewWith(database, config.GetConfig().Database.Driver, slog.New(slog.DiscardHandler), mods)
	host.PollInterval = 50 * time.Millisecond
	host.EventRetryBase = 200 * time.Millisecond
	_, err := modhost.NewWith(dbtest.AdminDB(t), config.GetConfig().Database.Driver, slog.New(slog.DiscardHandler), mods).Migrate(ctx)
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
	w := obsWorld{host: host, db: database, a: newOrg(), b: newOrg(), audited: &auditLog{}}
	full := params(moduleAuth(w.a.id, w.a.handle, tracesReadScope))
	full.AuditRecorder = w.audited
	w.internal = api.MakeInternalHTTPHandlerWithModules(full, host)
	w.signer = full.AgentTokenManagerService.(services.WorkloadTokenSigner)
	stop, err := app.StartModules(ctx, host, database, full)
	require.NoError(t, err)
	t.Cleanup(func() {
		stop()
		cancel()
		coreext.Set(nil)
		rbac.SetCurrent(rbac.NewRegistry())
		// Purged, so the next test finds no queued deletes, reports or
		// live credentials of this one.
		_ = host.Uninstall(audit.WithRecorder(context.Background(), audit.NewNoopRecorder()), observability.Name, true)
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
	core := repositories.NewCoreReadAPI(database)
	p, err := core.GetProjectByName(ctx, orgID, project)
	require.NoError(t, err)
	a, err := core.GetAgentByName(ctx, orgID, project, agent)
	require.NoError(t, err)
	return p.ID, a.ID
}

// mintReadToken asks h for a read token for body.
func (w obsWorld) mintReadToken(t *testing.T, h http.Handler, body any) (int, observability.ReadToken, http.Header) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/m/observability/read-token", strings.NewReader(mustJSON(t, body)))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var tok observability.ReadToken
	if rec.Code == http.StatusOK {
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &tok))
	}
	return rec.Code, tok, rec.Header()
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

// TestObservabilityReadTokens: a read token needs traces-read, names a
// project, agent and environment of the caller's organization only, and is
// what observability-query accepts: each organization's token reads only its
// own agent's traces, though both share the names.
func TestObservabilityReadTokens(t *testing.T) {
	w := newObsWorld(t)
	ctx := context.Background()
	_, err := w.host.Install(ctx, observability.Name, false)
	require.NoError(t, err)
	w.withAgents(t)
	agent := map[string]string{"project": obsProject, "agent": obsAgent}

	code, _, _ := w.mintReadToken(t, w.a.limited, agent)
	assert.Equal(t, http.StatusForbidden, code, "without traces-read")
	for name, tc := range map[string]struct {
		body any
		want int
	}{
		"unknown project":     {map[string]string{"project": "nosuch", "agent": obsAgent}, http.StatusNotFound},
		"unknown agent":       {map[string]string{"project": obsProject, "agent": "nosuch"}, http.StatusNotFound},
		"unknown environment": {map[string]string{"project": obsProject, "agent": obsAgent, "environment": "nosuch"}, http.StatusNotFound},
		"no agent":            {map[string]string{"project": obsProject}, http.StatusBadRequest},
		"an unknown field":    {map[string]string{"project": obsProject, "agent": obsAgent, "org": w.b.id}, http.StatusBadRequest},
		"not JSON":            {"project=" + obsProject, http.StatusBadRequest},
	} {
		code, _, _ := w.mintReadToken(t, w.a.full, tc.body)
		assert.Equal(t, tc.want, code, name)
	}

	minted := map[string]observability.ReadToken{}
	for _, o := range []obsOrg{w.a, w.b} {
		code, tok, header := w.mintReadToken(t, o.full, agent)
		require.Equal(t, http.StatusOK, code)
		assert.Equal(t, "no-store", header.Get("Cache-Control"))
		assert.Equal(t, "http://localhost:9098", tok.QueryURL)
		assert.WithinDuration(t, time.Now().Add(15*time.Minute), tok.ExpiresAt, time.Minute)
		minted[o.id] = tok
	}

	// observability-query, holding one trace of each organization's agent,
	// checks the tokens against the core's public keys.
	code, jwks := w.call(t, w.a.full, http.MethodGet, "/auth/external/jwks.json", nil)
	require.Equal(t, http.StatusOK, code, string(jwks))
	keysFile := filepath.Join(t.TempDir(), "jwks.json")
	require.NoError(t, os.WriteFile(keysFile, jwks, 0o600))
	keys, err := query.LoadKeys(keysFile, slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	traces := memory.New()
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	for _, o := range []obsOrg{w.a, w.b} {
		traces.Add(store.Scope{
			OrgID: o.id, ProjectID: o.projectID, AgentID: o.agentID,
			Names: store.Names{Org: o.handle, Project: obsProject, Agent: obsAgent},
		}, store.Trace{TraceID: "trace-" + o.handle, StartTime: at}, store.SpanDetails{SpanID: "root", StartTime: at})
	}
	srv := query.NewServer(traces, keys, nil, slog.New(slog.DiscardHandler)).Handler()
	window := url.Values{"startTime": {at.Add(-time.Minute).Format(time.RFC3339)}, "endTime": {at.Add(time.Minute).Format(time.RFC3339)}}
	for _, o := range []obsOrg{w.a, w.b} {
		code, body := w.call(t, srv, http.MethodGet, "/traces?"+window.Encode(), nil, "Authorization", "Bearer "+minted[o.id].Token)
		require.Equal(t, http.StatusOK, code, string(body))
		var list struct {
			Traces []struct {
				TraceID string `json:"traceId"`
			} `json:"traces"`
		}
		require.NoError(t, json.Unmarshal(body, &list))
		require.Len(t, list.Traces, 1, string(body))
		assert.Equal(t, "trace-"+o.handle, list.Traces[0].TraceID, "a token reads only its organization's agent")
	}
	code, _ = w.call(t, srv, http.MethodGet, "/traces?organization="+w.b.handle+"&"+window.Encode(), nil, "Authorization", "Bearer "+minted[w.a.id].Token)
	assert.Equal(t, http.StatusForbidden, code, "another organization's name in the query")

	// A token for an environment reads only that environment, and names it.
	envs, err := repositories.NewCoreReadAPI(w.db).ListEnvironments(modkit.WithOrgID(ctx, w.a.id), w.a.id)
	require.NoError(t, err)
	require.NotEmpty(t, envs, "an organization has an environment")
	code, tok, _ := w.mintReadToken(t, w.a.full, map[string]string{"project": obsProject, "agent": obsAgent, "environment": envs[0].Name})
	require.Equal(t, http.StatusOK, code)
	code, _ = w.call(t, srv, http.MethodGet, "/traces?environment="+url.QueryEscape(envs[0].Name)+"&"+window.Encode(), nil, "Authorization", "Bearer "+tok.Token)
	assert.Equal(t, http.StatusOK, code)

	// Disabled, the route is gone and tokens are no longer minted.
	require.NoError(t, w.host.Disable(ctx, observability.Name))
	code, _, _ = w.mintReadToken(t, w.a.full, agent)
	assert.Equal(t, http.StatusNotFound, code)
}

// heartbeat signs observability-query in and returns its workload token.
func (w obsWorld) heartbeat(t *testing.T) string {
	t.Helper()
	token, _ := w.beat(t)
	return token
}

// beat signs observability-query in and returns its workload token and the
// endpoints the heartbeat names.
func (w obsWorld) beat(t *testing.T) (string, map[string]string) {
	t.Helper()
	cred, err := w.host.IssueCredential(audit.WithRecorder(context.Background(), audit.NewNoopRecorder()),
		observability.Name, observability.QueryWorkload, observability.QueryWorkload)
	require.NoError(t, err)
	code, body := w.call(t, w.internal, http.MethodPost, "/api/internal/v1/workloads/heartbeat",
		map[string]string{"credential": cred.Secret, "protocol": obsproto.Protocol, "instance": "q-0", "version": "test"})
	require.Equal(t, http.StatusOK, code, string(body))
	var beat struct {
		Token     string            `json:"token"`
		Endpoints map[string]string `json:"endpoints"`
	}
	require.NoError(t, json.Unmarshal(body, &beat))
	return beat.Token, beat.Endpoints
}

// TestObservabilityQueryWorkload: the module is degraded until an
// observability-query instance heartbeats with its credential; its token then
// carries its scopes, never traces.read.
func TestObservabilityQueryWorkload(t *testing.T) {
	w := newObsWorld(t)
	ctx := context.Background()
	_, err := w.host.Install(ctx, observability.Name, false)
	require.NoError(t, err)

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
	assert.Equal(t, obsproto.ScopeTracesDelete+" "+obsproto.ScopeHealthReport+" "+obsproto.ScopeKeysRead, claims.Scope)
	assert.Equal(t, observability.QueryWorkload, claims.Wl)

	h, err = w.host.Health(ctx, observability.Name)
	require.NoError(t, err)
	assert.Equal(t, "ok", h.Status, h.Reasons)
	assert.Equal(t, "observability-query has not reported yet", h.Detail["report"])
	assert.Equal(t, "unknown: observability-query has not reported yet", h.Detail["otel-collector"])
	assert.Equal(t, "unknown: observability-query has not reported yet", h.Detail["key-refresher"])

	// Its report is the module's health detail; only its token may send one.
	reachable := true
	report := obsproto.Report{Store: "clickhouse", StoreReachable: &reachable, KeysFileAgeSeconds: 12}
	code, _ := w.call(t, w.internal, http.MethodPost, "/m/observability/internal/report", report)
	assert.Equal(t, http.StatusUnauthorized, code, "no token")
	w.withAgents(t)
	_, readToken, _ := w.mintReadToken(t, w.a.full, map[string]string{"project": obsProject, "agent": obsAgent})
	code, _ = w.call(t, w.internal, http.MethodPost, "/m/observability/internal/report", report, "Authorization", "Bearer "+readToken.Token)
	assert.Equal(t, http.StatusForbidden, code, "a read token")
	code, body := w.call(t, w.internal, http.MethodPost, "/m/observability/internal/report", report, "Authorization", "Bearer "+token)
	require.Equal(t, http.StatusNoContent, code, string(body))
	h, err = w.host.Health(ctx, observability.Name)
	require.NoError(t, err)
	assert.Equal(t, "clickhouse", h.Detail["store"])
	assert.Equal(t, true, h.Detail["storeReachable"])
	assert.Contains(t, h.Detail["notes"], "no spans in the last day: the collector may be down, or no agent is sending")
	assert.Equal(t, "no spans in the last day", h.Detail["otel-collector"])
	assert.Equal(t, "keys file 12 s old", h.Detail["key-refresher"])
}

// keySet is a JWK Set's keys, in any order.
func keySet(t *testing.T, raw []byte) []map[string]any {
	t.Helper()
	var set struct {
		Keys []map[string]any `json:"keys"`
	}
	require.NoError(t, json.Unmarshal(raw, &set))
	require.NotEmpty(t, set.Keys)
	return set.Keys
}

// TestObservabilityPublicKeys: observability-query's heartbeat names the keys
// endpoint, which answers its token with the key set /auth/external/jwks.json
// serves, never cached and recording no audit event however often it is
// called; a read token is refused, and a disabled module answers 401
// module_inactive.
func TestObservabilityPublicKeys(t *testing.T) {
	w := newObsWorld(t)
	ctx := context.Background()
	_, err := w.host.Install(ctx, observability.Name, false)
	require.NoError(t, err)
	w.withAgents(t)
	_, readToken, _ := w.mintReadToken(t, w.a.full, map[string]string{"project": obsProject, "agent": obsAgent})

	token, endpoints := w.beat(t)
	assert.True(t, strings.HasSuffix(endpoints[obsproto.EndpointKeys], "/m/observability/internal"+obsproto.PathKeys), endpoints)
	code, jwks := w.call(t, w.a.full, http.MethodGet, "/auth/external/jwks.json", nil)
	require.Equal(t, http.StatusOK, code, string(jwks))

	fetch := func(token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/m/observability/internal"+obsproto.PathKeys, strings.NewReader("{}"))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		w.internal.ServeHTTP(rec, req)
		return rec
	}
	before := w.audited.count()
	require.Positive(t, before, "the first heartbeat is recorded, so the recorder is in place")
	for range 5 {
		rec := fetch(token)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
		assert.ElementsMatch(t, keySet(t, jwks), keySet(t, rec.Body.Bytes()), "the JWKS route's keys")
	}
	assert.Equal(t, before, w.audited.count(), "fetching the keys recorded audit events")

	assert.Equal(t, http.StatusUnauthorized, fetch("").Code, "no token")
	assert.Equal(t, http.StatusForbidden, fetch(readToken.Token).Code, "a read token")

	require.NoError(t, w.host.Disable(ctx, observability.Name))
	rec := fetch(token)
	assert.Equal(t, http.StatusUnauthorized, rec.Code, "the module disabled")
	assert.Contains(t, rec.Body.String(), modhost.ErrModuleInactive)
}

// TestObservabilitySpanDeletes: deleting an agent queues its span delete,
// which only observability-query's heartbeat token leases and completes; a
// read token, or another token for the module, is refused there.
func TestObservabilitySpanDeletes(t *testing.T) {
	w := newObsWorld(t)
	ctx := context.Background()
	_, err := w.host.Install(ctx, observability.Name, false)
	require.NoError(t, err)
	w.withAgents(t)
	_, readToken, _ := w.mintReadToken(t, w.a.full, map[string]string{"project": obsProject, "agent": obsAgent})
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
	code, _ := lease(readToken.Token)
	assert.Equal(t, http.StatusForbidden, code, "a read token")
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

	require.NoError(t, w.host.Disable(ctx, observability.Name))
	code, _ = lease(token)
	assert.Equal(t, http.StatusUnauthorized, code, "the module disabled")
}
