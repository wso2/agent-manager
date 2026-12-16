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
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"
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
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/spankeyv1"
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
	// noAgentKeys is signed in as full, but without agent:token_manage.
	noAgentKeys http.Handler
}

// obsWorld is the observability module on the integration database, off until
// a test restarts it on, with two organizations.
type obsWorld struct {
	host     *modhost.Host
	db       *gorm.DB
	a, b     obsOrg
	internal http.Handler
	signer   services.WorkloadTokenSigner
	// handler is the API, MCP included, on this world's host, signed in by auth.
	handler func(auth jwtassertion.Middleware) http.Handler
	// restart stops this world's host and boots a new one with the modules in
	// on, on the same database and organizations.
	restart func(on ...string) obsWorld
	// as signs in to o with exactly scopes.
	as func(o obsOrg, scopes ...string) http.Handler
	// audit keeps the audit records of the module's routes.
	audit *auditCapture
	// logs keeps what the module host and the default logger write.
	logs *logBuffer
}

// logBuffer is a log destination tests read back.
type logBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// sharedPlaneEnv are the settings of a shared plane on this machine, which a test that sets none of them gets.
var sharedPlaneEnv = map[string]string{
	"MODULE_OBSERVABILITY_OTLP_ENDPOINT": "http://localhost:4318", "MODULE_OBSERVABILITY_QUERY_URL": "http://localhost:9098",
}

func newObsWorld(t *testing.T) obsWorld {
	t.Helper()
	set := false
	for k := range sharedPlaneEnv {
		_, ok := os.LookupEnv(k)
		set = set || ok
	}
	for k, v := range sharedPlaneEnv {
		if !set {
			t.Setenv(k, v)
		}
	}
	database := db.GetDB() // not db.DB: its operation timeout would run out before a later restart
	mods := []modkit.Module{observability.New()}
	logs := &logBuffer{}
	logger := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	prev := slog.Default()
	slog.SetDefault(logger)
	t.Cleanup(func() { slog.SetDefault(prev) })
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
	// The module's routes are mounted with this recorder.
	records := &auditCapture{}
	full.AuditRecorder = records

	var stopCurrent func()
	var start func(on ...string) obsWorld
	start = func(on ...string) obsWorld {
		if stopCurrent != nil {
			stopCurrent()
		}
		ctx, cancel := context.WithCancel(context.Background())
		host := modhost.NewWith(database, config.GetConfig().Database.Driver, logger, mods)
		host.EventRetryBase = 200 * time.Millisecond
		stop, err := app.StartModules(ctx, host, on, database, full)
		require.NoError(t, err)
		stopCurrent = func() {
			stop()
			cancel()
			coreext.Set(nil)
			rbac.SetCurrent(rbac.NewRegistry())
		}
		w := obsWorld{host: host, db: database, a: a, b: b, restart: start, audit: records, logs: logs}
		for _, o := range []*obsOrg{&w.a, &w.b} {
			o.full = api.MakeHTTPHandlerWithModules(params(moduleAuth(o.id, o.handle, tracesReadScope)), nil, nil, host)
			o.limited = api.MakeHTTPHandlerWithModules(params(moduleAuth(o.id, o.handle)), nil, nil, host)
			o.noAgentKeys = api.MakeHTTPHandlerWithModules(params(withoutScope(moduleAuth(o.id, o.handle, tracesReadScope),
				rbac.AgentTokenManage.Scope())), nil, nil, host)
		}
		w.as = func(o obsOrg, scopes ...string) http.Handler {
			return api.MakeHTTPHandlerWithModules(params(onlyScopes(o.id, o.handle, scopes...)), nil, nil, host)
		}
		w.internal = api.MakeInternalHTTPHandlerWithModules(full, host)
		w.signer = full.AgentTokenManagerService.(services.WorkloadTokenSigner)
		w.handler = func(auth jwtassertion.Middleware) http.Handler {
			return api.MakeHTTPHandlerWithModules(params(auth), nil, nil, host)
		}
		return w
	}
	w := start()
	t.Cleanup(func() {
		stopCurrent()
		// Emptied, so the next test finds none of this one's rows, waiting messages or live credentials.
		_, _ = w.host.RevokeAllCredentials(audit.WithRecorder(context.Background(), audit.NewNoopRecorder()), observability.Name)
		for _, table := range []string{
			"mod_observability_plane_messages", "mod_observability_plane_states", "mod_observability_plane_orgs", "mod_observability_planes",
			"mod_observability_reports", "mod_observability_key_requests",
			"mod_observability_monitor_evaluators", "mod_observability_monitors", "mod_observability_evaluators", "mod_observability_judge_connections",
		} {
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
		o.projectID, o.agentID = w.addAgent(t, *o, obsProject, obsAgent)
	}
}

// addAgent gives an organization a project holding an external agent, and returns their IDs.
func (w obsWorld) addAgent(t *testing.T, o obsOrg, project, agent string) (string, string) {
	t.Helper()
	code, body := w.call(t, o.full, http.MethodPost, "/api/v1/projects", projectDocument(project, project, nil))
	require.Equal(t, http.StatusAccepted, code, string(body))
	code, body = w.call(t, o.full, http.MethodPost, "/api/v1/agents", map[string]any{
		"apiVersion": "ai-control-plane.choreolabs.com/v1", "kind": "Agent",
		"metadata": map[string]any{"name": agent, "annotations": map[string]any{"ai-control-plane.choreolabs.com/project-id": project}},
		"spec": map[string]any{
			"displayName":  agent,
			"provisioning": map[string]any{"type": "external"},
			"agentType":    map[string]any{"type": "external-agent-api"},
		},
	})
	require.Equal(t, http.StatusAccepted, code, string(body))
	return resolveIDs(t, w.db, o.id, project, agent)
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
		assert.Equal(t, map[string]string{"plane": "shared", "otlpEndpoint": "https://otel.example.com", "queryUrl": "https://traces.example.com"}, setup)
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
// permission to. The core's agent keys and workload tokens, signed with the
// same key, are refused.
func TestObservabilityUserTokens(t *testing.T) {
	w := newObsWorld(t)
	w = w.restart(observability.Name)
	w.withAgents(t)

	code, jwks := w.call(t, w.a.full, http.MethodGet, "/auth/external/jwks.json", nil)
	require.Equal(t, http.StatusOK, code, string(jwks))
	keys, err := query.ParseKeys(jwks)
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
	assert.Equal(t, http.StatusUnauthorized, code, "a workload token: "+body)
	code, raw := w.call(t, w.a.full, http.MethodPost, "/api/v1/agents/"+obsAgent+"/token?project="+obsProject, map[string]any{})
	require.Equal(t, http.StatusOK, code, string(raw))
	var key struct {
		Token string `json:"token"`
	}
	require.NoError(t, json.Unmarshal(raw, &key))
	code, body = list(w.a, key.Token)
	assert.Equal(t, http.StatusUnauthorized, code, "an agent key: "+body)
}

// heartbeat exchanges a credential of observability-query at the core for a workload token.
func (w obsWorld) heartbeat(t *testing.T) string {
	t.Helper()
	code, body := w.call(t, w.internal, http.MethodPost, "/api/internal/v1/workloads/heartbeat",
		map[string]string{"credential": w.credential(t), "protocol": obsproto.Protocol, "instance": "q-0", "version": "test"})
	require.Equal(t, http.StatusOK, code, string(body))
	var beat struct {
		Token string `json:"token"`
	}
	require.NoError(t, json.Unmarshal(body, &beat))
	return beat.Token
}

// credential issues observability-query a credential.
func (w obsWorld) credential(t *testing.T) string {
	t.Helper()
	cred, err := w.host.IssueCredential(audit.WithRecorder(context.Background(), audit.NewNoopRecorder()),
		observability.Name, observability.QueryWorkload, observability.QueryWorkload)
	require.NoError(t, err)
	return cred.Secret
}

// channelServer serves the world's internal handler over TLS, as amp-api's internal port does, and returns the channel's URL and how to trust it.
func (w obsWorld) channelServer(t *testing.T) (string, *tls.Config) {
	t.Helper()
	srv := httptest.NewTLSServer(w.internal)
	t.Cleanup(srv.Close)
	target := "wss" + strings.TrimPrefix(srv.URL, "https") + obsproto.PathChannel
	cfg, err := query.CoreTLS(target, false)
	require.NoError(t, err)
	cfg.RootCAs = x509.NewCertPool()
	cfg.RootCAs.AddCert(srv.Certificate())
	return target, cfg
}

// connect runs observability-query's channel as instance until the test ends; setup, when set, adds its handlers first.
func (w obsWorld) connect(t *testing.T, credential, instance string, setup func(*query.Channel)) *query.Channel {
	t.Helper()
	target, cfg := w.channelServer(t)
	c := query.NewChannel(target, credential, instance, "test", cfg, slog.New(slog.DiscardHandler))
	if setup != nil {
		setup(c)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.Run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	return c
}

// channelStatus opens the channel once with an Authorization header and returns amp-api's status: 101 when it opened.
func (w obsWorld) channelStatus(t *testing.T, authorization string) int {
	t.Helper()
	target, cfg := w.channelServer(t)
	header := http.Header{}
	header.Set(obsproto.HeaderProtocol, obsproto.Protocol)
	header.Set(obsproto.HeaderInstance, "q-status")
	if authorization != "" {
		header.Set("Authorization", authorization)
	}
	ws, resp, err := (&websocket.Dialer{TLSClientConfig: cfg, HandshakeTimeout: 10 * time.Second}).Dial(target, header)
	if err == nil {
		_ = ws.Close()
	}
	require.NotNil(t, resp, "no answer: %v", err)
	_ = resp.Body.Close()
	return resp.StatusCode
}

// waitingDeletes are the agents of the world's organizations whose agent.deleted message waits for the plane, by organization.
func (w obsWorld) waitingDeletes(t *testing.T) map[string]string {
	t.Helper()
	var rows []struct{ Body string }
	require.NoError(t, w.db.Table("mod_observability_plane_messages").Select("body").
		Where("plane_id = ? AND kind = ?", obsproto.SharedPlane, obsproto.KindAgentDeleted).Scan(&rows).Error)
	out := map[string]string{}
	for _, r := range rows {
		var deleted obsproto.AgentDeleted
		require.NoError(t, json.Unmarshal([]byte(r.Body), &deleted))
		if deleted.OrgID == w.a.id || deleted.OrgID == w.b.id {
			out[deleted.OrgID] = deleted.AgentID
		}
	}
	return out
}

// channelLine is the channel line of the module's health.
func (w obsWorld) channelLine(t *testing.T) any {
	t.Helper()
	h, err := w.host.Health(context.Background(), observability.Name)
	require.NoError(t, err)
	return h.Detail["channel"]
}

// TestObservabilityQueryWorkload: the channel line says the shared plane is not connected until an observability-query instance opens the channel with its credential; its report on the channel is the module's health detail.
func TestObservabilityQueryWorkload(t *testing.T) {
	w := newObsWorld(t)
	ctx := context.Background()
	w = w.restart(observability.Name)

	h, err := w.host.Health(ctx, observability.Name)
	require.NoError(t, err)
	assert.Equal(t, "ok", h.Status, "no workload is required, so an install with no shared plane is no fault")
	assert.Equal(t, "not connected", h.Detail["channel"])
	names := map[string]bool{}
	for _, wl := range h.Workloads {
		names[wl.Name] = wl.Required
	}
	assert.Equal(t, map[string]bool{observability.QueryWorkload: false, observability.PlaneWorkload: false}, names)

	credential := w.credential(t)
	for name, authorization := range map[string]string{
		"no credential": "", "a wrong credential": "Bearer " + uuid.NewString() + "." + uuid.NewString(),
		"a user token": "Bearer " + signIn(t, w.a), "the credential not as Bearer": credential,
	} {
		assert.Equal(t, http.StatusUnauthorized, w.channelStatus(t, authorization), name)
	}
	assert.Equal(t, "not connected", w.channelLine(t), "a refused channel connects nothing")

	plane := w.connect(t, credential, "q-0", nil)
	eventually(t, "the channel shown as connected", func() bool { return w.channelLine(t) == "connected" })
	h, err = w.host.Health(ctx, observability.Name)
	require.NoError(t, err)
	assert.Equal(t, "ok", h.Status, h.Reasons)
	assert.Equal(t, "observability-query has not reported yet", h.Detail["report"])
	assert.Equal(t, "unknown: observability-query has not reported yet", h.Detail["otel-collector"])
	assert.Equal(t, "unknown: observability-query has not reported yet", h.Detail["keys"])

	// Its report on the channel is the module's health detail.
	reachable := true
	require.NoError(t, plane.Send(obsproto.KindHealthReport, obsproto.Report{Store: "clickhouse", StoreReachable: &reachable, KeysFileAgeSeconds: 12}))
	eventually(t, "the report kept", func() bool {
		h, err = w.host.Health(ctx, observability.Name)
		require.NoError(t, err)
		return h.Detail["store"] == "clickhouse"
	})
	assert.Equal(t, true, h.Detail["storeReachable"])
	assert.Equal(t, "q-0", h.Detail["instance"])
	assert.Contains(t, h.Detail["notes"], "no spans in the last day: the collector may be down, or no agent is sending")
	assert.Equal(t, "no spans in the last day", h.Detail["otel-collector"])
	assert.Equal(t, "fetched 12 s ago", h.Detail["keys"])

	// A revoked credential opens no channel.
	_, err = w.host.RevokeAllCredentials(audit.WithRecorder(ctx, audit.NewNoopRecorder()), observability.Name)
	require.NoError(t, err)
	assert.Equal(t, http.StatusUnauthorized, w.channelStatus(t, "Bearer "+credential), "a revoked credential")
}

// countingCleaner deletes from its store and counts each agent's deletes.
type countingCleaner struct {
	*memory.Store
	mu    sync.Mutex
	calls map[string]int
}

func (c *countingCleaner) DeleteAgent(ctx context.Context, orgID, agentID string) error {
	c.mu.Lock()
	c.calls[orgID+"/"+agentID]++
	c.mu.Unlock()
	return c.Store.DeleteAgent(ctx, orgID, agentID)
}

// deleted is how often each agent's spans were deleted.
func (c *countingCleaner) deleted() map[string]int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return maps.Clone(c.calls)
}

// TestObservabilitySpanDeletes: an agent deleted while observability-query is away waits as a message; once it connects, the agent's spans are deleted, once, and the message is gone.
func TestObservabilitySpanDeletes(t *testing.T) {
	w := newObsWorld(t)
	w = w.restart(observability.Name)
	w.withAgents(t)
	cleaner := &countingCleaner{Store: memory.New(), calls: map[string]int{}}
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	for _, o := range []obsOrg{w.a, w.b} {
		cleaner.Add(store.Scope{OrgID: o.id, ProjectID: o.projectID, AgentID: o.agentID},
			store.Trace{TraceID: "trace-" + o.handle, StartTime: at}, store.SpanDetails{SpanID: "root", StartTime: at})
	}
	traces := func(o obsOrg) int {
		page, err := cleaner.QueryTraces(context.Background(), store.Scope{OrgID: o.id, ProjectID: o.projectID, AgentID: o.agentID}, store.TraceQuery{})
		require.NoError(t, err)
		return len(page.Traces)
	}

	for _, o := range []obsOrg{w.a, w.b} {
		code, body := w.call(t, o.full, http.MethodDelete, "/api/v1/agents/"+obsAgent+"?project="+obsProject, nil)
		require.Equal(t, http.StatusNoContent, code, string(body))
	}
	eventually(t, "both agents' messages waiting", func() bool { return len(w.waitingDeletes(t)) == 2 })
	assert.Equal(t, map[string]string{w.a.id: w.a.agentID, w.b.id: w.b.agentID}, w.waitingDeletes(t))
	assert.Equal(t, "not connected: 2 messages wait for observability-query", w.channelLine(t))
	assert.Equal(t, 1, traces(w.a), "nothing is deleted while the plane is away")

	credential := w.credential(t)
	handle := func(c *query.Channel) {
		c.Handle(obsproto.KindAgentDeleted, query.NewDeleter(cleaner, slog.New(slog.DiscardHandler)).AgentDeleted)
	}
	w.connect(t, credential, "q-0", handle)
	eventually(t, "both messages confirmed", func() bool { return len(w.waitingDeletes(t)) == 0 })
	assert.Zero(t, traces(w.a))
	assert.Zero(t, traces(w.b))
	want := map[string]int{w.a.id + "/" + w.a.agentID: 1, w.b.id + "/" + w.b.agentID: 1}
	assert.Equal(t, want, cleaner.deleted())

	// A second instance connects and is sent nothing that was confirmed.
	w.connect(t, credential, "q-1", handle)
	eventually(t, "the channel shown as connected", func() bool { return w.channelLine(t) == "connected" })
	time.Sleep(2 * time.Second)
	assert.Equal(t, want, cleaner.deleted(), "a confirmed delete is not sent again")

	w = w.restart()
	assert.Equal(t, http.StatusNotFound, w.channelStatus(t, "Bearer "+credential), "the module off")
}

// withoutScope is the sign-in auth makes, without scope.
func withoutScope(auth jwtassertion.Middleware, scope string) jwtassertion.Middleware {
	return func(next http.Handler) http.Handler {
		return auth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			claims := *jwtassertion.GetTokenClaims(r.Context())
			kept := []string{}
			for _, s := range strings.Fields(claims.Scope) {
				if s != scope {
					kept = append(kept, s)
				}
			}
			claims.Scope = strings.Join(kept, " ")
			next.ServeHTTP(w, r.WithContext(jwtassertion.ContextWithTokenClaimsAndScope(r.Context(), &claims)))
		}))
	}
}

// answerKeys runs observability-query's channel with its key signer until the returned stop is called; stop reports how many key requests reached it.
func (w obsWorld) answerKeys(t *testing.T, signer *query.Signer) (stop func() int) {
	t.Helper()
	target, cfg := w.channelServer(t)
	log := slog.New(slog.DiscardHandler)
	c := query.NewChannel(target, w.credential(t), "q-0", "test", cfg, log)
	sign := query.NewKeySigner(c, signer, log).Sign
	var asked atomic.Int32
	c.Handle(obsproto.KindKeySign, func(ctx context.Context, msg obsproto.Message) error {
		asked.Add(1)
		return sign(ctx, msg)
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.Run(ctx)
	}()
	var once sync.Once
	stop = func() int {
		once.Do(func() {
			cancel()
			<-done
		})
		return int(asked.Load())
	}
	t.Cleanup(func() { stop() })
	eventually(t, "the channel shown as connected", func() bool { return w.channelLine(t) == "connected" })
	return stop
}

// keyWorkLeft counts the organizations' key requests and every key.sign message still in the database.
func (w obsWorld) keyWorkLeft(t *testing.T) int64 {
	t.Helper()
	var rows, messages int64
	require.NoError(t, w.db.Table("mod_observability_key_requests").Where("org_id IN ?", []string{w.a.id, w.b.id}).Count(&rows).Error)
	require.NoError(t, w.db.Table("mod_observability_plane_messages").Where("kind = ?", obsproto.KindKeySign).Count(&messages).Error)
	return rows + messages
}

// claimsOf are a JWT's claims, unverified.
func claimsOf(t *testing.T, token string) map[string]any {
	t.Helper()
	parts := strings.Split(token, ".")
	require.Len(t, parts, 3)
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	require.NoError(t, err)
	var c map[string]any
	require.NoError(t, json.Unmarshal(payload, &c))
	return c
}

// verifiesAt reports whether the keys URL's key set verifies token as a span key.
func verifiesAt(t *testing.T, signer *query.Signer, token string) bool {
	t.Helper()
	set, err := signer.KeySet()
	require.NoError(t, err)
	var keys struct {
		Keys []struct{ Kid, X, Y string } `json:"keys"`
	}
	require.NoError(t, json.Unmarshal(set, &keys))
	for _, k := range keys.Keys {
		x, err1 := base64.RawURLEncoding.DecodeString(k.X)
		y, err2 := base64.RawURLEncoding.DecodeString(k.Y)
		require.NoError(t, errors.Join(err1, err2))
		pub, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), append(append([]byte{4}, x...), y...))
		require.NoError(t, err)
		_, err = jwt.Parse(token, func(*jwt.Token) (any, error) { return pub, nil },
			jwt.WithValidMethods([]string{"ES256"}), jwt.WithIssuer(obsproto.AgentKeyIssuer), jwt.WithExpirationRequired())
		if err == nil {
			return true
		}
	}
	return false
}

// TestObservabilitySpanKeys: a user with the agent key permission gets a span key for an agent of their own organization through amp-api, which observability-query signs when asked over the channel; it verifies at the keys URL and names the agent as the core's agent key does, with the plane's issuer. Nothing is left afterwards. With no plane connected the route answers 503 and leaves nothing, and it answers 501 while the module is off, when no span key capability is offered either.
func TestObservabilitySpanKeys(t *testing.T) {
	w := newObsWorld(t)
	_, on := coreext.Lookup[spankeyv1.Issuer](spankeyv1.ID.ID())
	assert.False(t, on, "the span key capability with the module off")
	code, body := w.call(t, w.a.full, http.MethodPost, "/api/v1/observability/agents/"+obsAgent+"/span-key?project="+obsProject, nil)
	assert.Equal(t, http.StatusNotImplemented, code, string(body))

	w = w.restart(observability.Name)
	w.withAgents(t)
	_, on = coreext.Lookup[spankeyv1.Issuer](spankeyv1.ID.ID())
	assert.True(t, on, "no span key capability with the module on")
	signer, err := query.LoadSigner(filepath.Join(t.TempDir(), "signing-key.pem"))
	require.NoError(t, err)

	route := "/api/v1/observability/agents/" + obsAgent + "/span-key?project=" + obsProject

	// With no plane connected the call gets "didn't answer" within its wait, and nothing is left in any table.
	start := time.Now()
	code, body = w.call(t, w.a.full, http.MethodPost, route, nil)
	assert.Equal(t, http.StatusServiceUnavailable, code, string(body))
	assert.Contains(t, string(body), "didn't answer")
	assert.Less(t, time.Since(start), 15*time.Second, "the route waits 10 seconds")
	assert.Zero(t, w.keyWorkLeft(t), "a key request or its message is left with no plane")

	stop := w.answerKeys(t, signer)
	code, body = w.call(t, w.a.full, http.MethodPost, route, map[string]any{"expires_in": "720h"})
	require.Equal(t, http.StatusOK, code, string(body))
	var key struct {
		Token     string `json:"token"`
		ExpiresAt int64  `json:"expires_at"`
		IssuedAt  int64  `json:"issued_at"`
		TokenType string `json:"token_type"`
	}
	require.NoError(t, json.Unmarshal(body, &key))
	assert.Equal(t, "Bearer", key.TokenType)
	assert.Equal(t, int64(720*3600), key.ExpiresAt-key.IssuedAt)
	assert.True(t, verifiesAt(t, signer, key.Token), "the span key doesn't verify at the keys URL")

	// Its claims are the core's agent key's for the same agent, but for the issuer and the key's own ID and times; the core's key doesn't verify.
	code, body = w.call(t, w.a.full, http.MethodPost, "/api/v1/agents/"+obsAgent+"/token?project="+obsProject, map[string]any{})
	require.Equal(t, http.StatusOK, code, string(body))
	var core struct {
		Token string `json:"token"`
	}
	require.NoError(t, json.Unmarshal(body, &core))
	assert.False(t, verifiesAt(t, signer, core.Token), "the core's agent key verifies at the keys URL")
	spanClaims, coreClaims := claimsOf(t, key.Token), claimsOf(t, core.Token)
	assert.Equal(t, obsproto.AgentKeyIssuer, spanClaims["iss"])
	assert.NotEqual(t, coreClaims["iss"], spanClaims["iss"])
	for _, c := range []map[string]any{spanClaims, coreClaims} {
		for _, k := range []string{"iss", "jti", "iat", "nbf", "exp"} {
			delete(c, k)
		}
	}
	assert.Equal(t, coreClaims, spanClaims)
	assert.Equal(t, w.a.id, spanClaims["org_id"])
	assert.Equal(t, w.a.agentID, spanClaims["component_uid"])

	// The organization is the caller's: another organization's agent isn't found, and the body names nothing but the lifetime.
	code, body = w.call(t, w.b.full, http.MethodPost, "/api/v1/agents", map[string]any{
		"apiVersion": "ai-control-plane.choreolabs.com/v1", "kind": "Agent",
		"metadata": map[string]any{"name": "onlyinb", "annotations": map[string]any{"ai-control-plane.choreolabs.com/project-id": obsProject}},
		"spec": map[string]any{
			"displayName": "onlyinb", "provisioning": map[string]any{"type": "external"}, "agentType": map[string]any{"type": "external-agent-api"},
		},
	})
	require.Equal(t, http.StatusAccepted, code, string(body))
	code, body = w.call(t, w.a.full, http.MethodPost, "/api/v1/observability/agents/onlyinb/span-key?project="+obsProject, nil)
	assert.Equal(t, http.StatusNotFound, code, string(body))
	code, body = w.call(t, w.a.full, http.MethodPost, route, map[string]any{"org_id": w.b.id})
	assert.Equal(t, http.StatusBadRequest, code, string(body))
	code, body = w.call(t, w.a.full, http.MethodPost, route, map[string]any{"expires_in": "876000h"})
	assert.Equal(t, http.StatusBadRequest, code, "100 years: "+string(body))
	code, body = w.call(t, w.a.noAgentKeys, http.MethodPost, route, nil)
	assert.Equal(t, http.StatusForbidden, code, "without agent:token_manage: "+string(body))

	assert.Equal(t, 1, stop(), "one request, one key: the call that got no answer never reaches the plane")
	assert.Zero(t, w.keyWorkLeft(t), "a key request or its message is left")
}

// withoutHandle is auth with the token's ouHandle claim left out.
func withoutHandle(auth jwtassertion.Middleware) jwtassertion.Middleware {
	return func(next http.Handler) http.Handler {
		return auth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			claims := *jwtassertion.GetTokenClaims(r.Context())
			claims.OuHandle = ""
			next.ServeHTTP(w, r.WithContext(jwtassertion.ContextWithTokenClaimsAndScope(r.Context(), &claims)))
		}))
	}
}

// bearerHeader sends a bearer header, which the MCP route requires; the test's sign-in sets the claims and ignores its value.
type bearerHeader struct{}

func (bearerHeader) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer signed-in-by-the-test")
	return http.DefaultTransport.RoundTrip(r)
}

// externalAgentResult is create_external_agent's result.
type externalAgentResult struct {
	AgentName    string `json:"agent_name"`
	TokenDetails *struct {
		Token string `json:"token"`
	} `json:"token_details"`
	Note string `json:"note"`
}

// createOverMCP calls create_external_agent for agent in obsProject.
func createOverMCP(t *testing.T, session *gomcp.ClientSession, agent string) externalAgentResult {
	t.Helper()
	res, err := session.CallTool(context.Background(), &gomcp.CallToolParams{
		Name:      "create_external_agent",
		Arguments: map[string]any{"project_name": obsProject, "agent_name": agent, "display_name": agent},
	})
	require.NoError(t, err)
	require.False(t, res.IsError, "%+v", res.Content)
	var out externalAgentResult
	require.NoError(t, json.Unmarshal([]byte(mustJSON(t, res.StructuredContent)), &out))
	require.Equal(t, agent, out.AgentName)
	return out
}

// TestObservabilitySpanKeyOverMCP: create_external_agent, signed in with a token naming the organization's ID and no handle, gets the new agent's span key from the module, which observability-query signs when asked over the channel. With no plane connected, it returns the agent and a note within its 5-second wait, and nothing is left.
func TestObservabilitySpanKeyOverMCP(t *testing.T) {
	w := newObsWorld(t)
	w = w.restart(observability.Name)
	w.withAgents(t)
	signer, err := query.LoadSigner(filepath.Join(t.TempDir(), "signing-key.pem"))
	require.NoError(t, err)
	srv := httptest.NewServer(w.handler(withoutHandle(moduleAuth(w.a.id, w.a.handle))))
	t.Cleanup(srv.Close)
	client := gomcp.NewClient(&gomcp.Implementation{Name: "obs-test", Version: "0.0.1"}, nil)
	session, err := client.Connect(context.Background(), &gomcp.StreamableClientTransport{
		Endpoint: srv.URL + "/mcp", HTTPClient: &http.Client{Transport: bearerHeader{}},
	}, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = session.Close() })

	stop := w.answerKeys(t, signer)
	out := createOverMCP(t, session, "withkey")
	assert.Equal(t, 1, stop(), "one request, one key")
	require.NotNil(t, out.TokenDetails, out.Note)
	assert.Empty(t, out.Note)
	assert.True(t, verifiesAt(t, signer, out.TokenDetails.Token), "the span key doesn't verify at the keys URL")
	claims := claimsOf(t, out.TokenDetails.Token)
	_, agentID := resolveIDs(t, w.db, w.a.id, obsProject, "withkey")
	assert.Equal(t, w.a.id, claims["org_id"])
	assert.Equal(t, agentID, claims["component_uid"])
	assert.NotEmpty(t, claims["organization"])
	assert.Zero(t, w.keyWorkLeft(t))

	start := time.Now()
	out = createOverMCP(t, session, "withoutkey")
	took := time.Since(start)
	assert.Nil(t, out.TokenDetails)
	assert.Contains(t, out.Note, "didn't answer within 5 seconds")
	assert.Contains(t, out.Note, "/api/v1/observability/agents/withoutkey/span-key?project="+obsProject)
	assert.Less(t, took, 6*time.Second, "the tool waits 5 seconds")
	resolveIDs(t, w.db, w.a.id, obsProject, "withoutkey")
	assert.Zero(t, w.keyWorkLeft(t), "a key request or its message is left")
}
