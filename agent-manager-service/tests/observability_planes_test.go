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
	"net/http/httptest"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/api"
	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/coreext"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/spankeyv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/query"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/wiring"
)

// planeScope is the scope of the permission to manage an organization's own plane.
const planeScope = "amp:" + observability.PlaneManage

const planePath = "/api/v1/observability/plane"

// planeAdmin is o's admin, with the plane permission, recording audits to records.
func (w obsWorld) planeAdmin(t *testing.T, o obsOrg, records audit.Recorder) http.Handler {
	t.Helper()
	p, err := wiring.InitializeTestAppParamsWithClientMocks(config.GetConfig(), w.db, moduleAuth(o.id, o.handle, tracesReadScope, planeScope),
		wiring.TestClients{PlatformRepository: repositories.NewPlatformRepo(w.db)})
	require.NoError(t, err)
	p.AuditRecorder = records
	return api.MakeHTTPHandlerWithModules(p, nil, nil, w.host)
}

// beat heartbeats as an observability-query instance with credential and
// returns the status and the token.
func (w obsWorld) beat(t *testing.T, credential string) (int, string) {
	t.Helper()
	code, body := w.call(t, w.internal, http.MethodPost, "/api/internal/v1/workloads/heartbeat",
		map[string]string{"credential": credential, "protocol": obsproto.Protocol, "instance": "own-0", "version": "test"})
	var beat struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(body, &beat)
	return code, beat.Token
}

// leaseDeletes leases span deletes with token and returns the status and
// the leased tasks' organizations.
func (w obsWorld) leaseDeletes(t *testing.T, token string) (int, []obsproto.DeleteTask) {
	t.Helper()
	code, body := w.call(t, w.internal, http.MethodPost, "/m/observability/internal/deletes/lease",
		obsproto.LeaseRequest{Max: 10}, "Authorization", "Bearer "+token)
	var resp obsproto.LeaseResponse
	if code == http.StatusOK {
		require.NoError(t, json.Unmarshal(body, &resp))
	}
	return code, resp.Tasks
}

// orgsLeased are the organizations of tasks.
func orgsLeased(tasks []obsproto.DeleteTask) []string {
	orgs := []string{}
	for _, task := range tasks {
		orgs = append(orgs, task.OrgID)
	}
	return orgs
}

// TestObservabilityOwnPlane: an organization's admin connects the
// organization's own plane, which only the plane permission may do. Its
// credential is shown once and binds the plane to the organization: the
// plane's token names it, it leases only that organization's work, and the
// shared plane none of it. A new credential and a disconnect each stop the
// old credential at the heartbeat; after the disconnect the shared plane
// takes the organization's work again. Each change is audited without the
// credential.
func TestObservabilityOwnPlane(t *testing.T) {
	t.Setenv("MODULE_OBSERVABILITY_OTLP_ENDPOINT", "https://otel.example.com/")
	t.Setenv("MODULE_OBSERVABILITY_QUERY_URL", "https://traces.example.com")
	records := &auditRecords{}
	w := newObsWorldWith(t, records)
	w = w.restart(observability.Name)
	w.withAgents(t)
	adminA := w.planeAdmin(t, w.a, records)
	addresses := map[string]string{
		"otlpEndpoint": "https://otel.a.example.com", "gatewayOtlpEndpoint": "https://otel-grpc.a.example.com:4319",
		"queryUrl": "https://traces.a.example.com",
	}

	for _, r := range []struct{ method, path string }{
		{http.MethodGet, planePath}, {http.MethodPost, planePath}, {http.MethodPost, planePath + "/rotate-credential"}, {http.MethodDelete, planePath},
	} {
		code, body := w.call(t, w.a.full, r.method, r.path, addresses)
		assert.Equal(t, http.StatusForbidden, code, "%s %s without the permission: %s", r.method, r.path, body)
	}
	code, body := w.call(t, adminA, http.MethodGet, planePath, nil)
	assert.Equal(t, http.StatusNotFound, code, string(body))

	code, body = w.call(t, adminA, http.MethodPost, planePath, addresses)
	require.Equal(t, http.StatusCreated, code, string(body))
	var connected observability.PlaneCredential
	require.NoError(t, json.Unmarshal(body, &connected))
	first := connected.Credential
	require.NotEmpty(t, first)
	code, body = w.call(t, adminA, http.MethodGet, planePath, nil)
	require.Equal(t, http.StatusOK, code, string(body))
	assert.NotContains(t, string(body), first, "the credential is shown once")

	setupOf := func(o obsOrg) map[string]string {
		code, body := w.call(t, o.limited, http.MethodGet, "/api/v1/observability/setup", nil)
		require.Equal(t, http.StatusOK, code, string(body))
		var setup map[string]string
		require.NoError(t, json.Unmarshal(body, &setup))
		return setup
	}
	assert.Equal(t, map[string]string{
		"otlpEndpoint": "https://otel.a.example.com", "gatewayOtlpEndpoint": "https://otel-grpc.a.example.com:4319",
		"queryUrl": "https://traces.a.example.com", "plane": "own", "sharedQueryUrl": "https://traces.example.com",
	}, setupOf(w.a))
	assert.Equal(t, map[string]string{"otlpEndpoint": "https://otel.example.com", "queryUrl": "https://traces.example.com", "plane": "shared"}, setupOf(w.b))

	code, tokenA := w.beat(t, first)
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, w.a.id, claimsOf(t, tokenA)["org_id"], "the plane's token names its organization")
	shared := w.heartbeat(t)
	assert.Empty(t, claimsOf(t, shared)["org_id"], "the shared plane's names none")

	for _, o := range []obsOrg{w.a, w.b} {
		code, body := w.call(t, o.full, http.MethodDelete, "/api/v1/agents/"+obsAgent+"?project="+obsProject, nil)
		require.Equal(t, http.StatusNoContent, code, string(body))
	}
	eventually(t, "both agents' span deletes queued", func() bool {
		var n int64
		require.NoError(t, w.db.Table("mod_observability_span_deletes").Where("org_id IN ?", []string{w.a.id, w.b.id}).Count(&n).Error)
		return n == 2
	})
	code, tasks := w.leaseDeletes(t, tokenA)
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, []string{w.a.id}, orgsLeased(tasks), "the own plane leases only its organization's work")
	code, tasks = w.leaseDeletes(t, shared)
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, []string{w.b.id}, orgsLeased(tasks), "the shared plane leases none of it")

	code, body = w.call(t, adminA, http.MethodPost, planePath+"/rotate-credential", nil)
	require.Equal(t, http.StatusOK, code, string(body))
	var rotated observability.PlaneCredential
	require.NoError(t, json.Unmarshal(body, &rotated))
	second := rotated.Credential
	require.NotEqual(t, first, second)
	code, _ = w.beat(t, first)
	assert.Equal(t, http.StatusUnauthorized, code, "the replaced credential at the heartbeat")
	code, _ = w.leaseDeletes(t, tokenA)
	assert.Equal(t, http.StatusUnauthorized, code, "a token made from the replaced credential")
	code, tokenA = w.beat(t, second)
	require.Equal(t, http.StatusOK, code)
	code, _ = w.leaseDeletes(t, tokenA)
	assert.Equal(t, http.StatusOK, code)

	code, body = w.call(t, adminA, http.MethodDelete, planePath, nil)
	require.Equal(t, http.StatusNoContent, code, string(body))
	code, _ = w.beat(t, second)
	assert.Equal(t, http.StatusUnauthorized, code, "the credential after the disconnect")
	code, _ = w.leaseDeletes(t, tokenA)
	assert.Equal(t, http.StatusUnauthorized, code, "a token of the disconnected plane")
	require.NoError(t, w.db.Table("mod_observability_span_deletes").Where("org_id = ?", w.a.id).
		Update("claimed_until", time.Now().UTC().Add(-time.Second)).Error)
	code, tasks = w.leaseDeletes(t, shared)
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, []string{w.a.id}, orgsLeased(tasks), "after the disconnect the shared plane takes the organization's work")
	assert.Equal(t, map[string]string{"otlpEndpoint": "https://otel.example.com", "queryUrl": "https://traces.example.com", "plane": "shared"}, setupOf(w.a))

	// Each change is recorded before it runs, and completed after: the
	// refusals without the permission are recorded too.
	succeeded := func(action string) []audit.Event {
		var out []audit.Event
		for _, e := range records.of(action) {
			if e.Outcome == audit.OutcomeSuccess {
				out = append(out, e)
			}
		}
		return out
	}
	for action, n := range map[string]int{
		"observability:plane:create": 1, "observability:plane:rotate": 1, "observability:plane:delete": 1,
		string(audit.ActionWorkloadCredentialIssue): 2, string(audit.ActionWorkloadCredentialRevoke): 2,
	} {
		assert.Len(t, succeeded(action), n, action)
	}
	created := succeeded("observability:plane:create")
	require.Len(t, created, 1)
	assert.Equal(t, w.a.id, created[0].OUID)
	assert.Equal(t, connected.Plane.CredentialID, created[0].Details["credentialId"])
	deleted := succeeded("observability:plane:delete")
	require.Len(t, deleted, 1)
	assert.Equal(t, rotated.Plane.CredentialID, deleted[0].Details["revokedCredentialId"])
	records.mu.Lock()
	all, err := json.Marshal(records.events)
	records.mu.Unlock()
	require.NoError(t, err)
	assert.NotContains(t, string(all), first, "no audit record holds a credential")
	assert.NotContains(t, string(all), second, "no audit record holds a credential")

	w = w.restart()
	code, _ = w.call(t, w.planeAdmin(t, w.a, records), http.MethodGet, planePath, nil)
	assert.Equal(t, http.StatusNotImplemented, code, "with the module off")
}

// TestObservabilityOwnPlaneKeepsToItsOrganization: an organization's admin
// acts only on the organization's own plane: the body can't name another,
// and another organization's admin can neither read, replace nor disconnect
// it.
func TestObservabilityOwnPlaneKeepsToItsOrganization(t *testing.T) {
	w := newObsWorld(t)
	w = w.restart(observability.Name)
	records := &auditRecords{}
	adminA, adminB := w.planeAdmin(t, w.a, records), w.planeAdmin(t, w.b, records)
	addresses := map[string]string{
		"otlpEndpoint": "https://otel.b.example.com", "gatewayOtlpEndpoint": "https://otel-grpc.b.example.com:4319",
		"queryUrl": "https://traces.b.example.com", "orgId": w.b.id,
	}
	code, body := w.call(t, adminA, http.MethodPost, planePath, addresses)
	assert.Equal(t, http.StatusBadRequest, code, string(body))
	delete(addresses, "orgId")
	code, body = w.call(t, adminA, http.MethodPost, planePath, addresses)
	require.Equal(t, http.StatusCreated, code, string(body))

	code, _ = w.call(t, adminB, http.MethodGet, planePath, nil)
	assert.Equal(t, http.StatusNotFound, code, "B reads no plane")
	code, _ = w.call(t, adminB, http.MethodPost, planePath+"/rotate-credential", nil)
	assert.Equal(t, http.StatusNotFound, code, "B can't replace A's credential")
	code, _ = w.call(t, adminB, http.MethodDelete, planePath, nil)
	assert.Equal(t, http.StatusNotFound, code, "B can't disconnect A's plane")
	code, _ = w.call(t, adminA, http.MethodGet, planePath, nil)
	assert.Equal(t, http.StatusOK, code, "A's plane is still there")
	var n int64
	require.NoError(t, w.db.Table("mod_observability_planes").Where("org_id = ?", w.b.id).Count(&n).Error)
	assert.Zero(t, n)
}

// orgDeletes is a trace store that records whose agents' spans it deleted.
type orgDeletes struct {
	mu   sync.Mutex
	orgs []string
}

func (d *orgDeletes) DeleteAgent(_ context.Context, orgID, _ string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.orgs = append(d.orgs, orgID)
	return nil
}

func (d *orgDeletes) deleted() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.orgs)
}

// runPlane runs observability-query's session, key signer and deleter with
// credential against amp-api's internal server srv until the test ends, and
// returns its signer and its store.
func runPlane(t *testing.T, srv *httptest.Server, credential, instance string) (*query.Signer, *orgDeletes) {
	t.Helper()
	signer, err := query.LoadSigner(filepath.Join(t.TempDir(), "signing-key.pem"))
	require.NoError(t, err)
	log := slog.New(slog.DiscardHandler)
	session := query.NewSession(srv.URL+"/api/internal/v1/workloads/heartbeat", credential, instance, "test", srv.Client(), log)
	store := &orgDeletes{}
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	for _, run := range []func(context.Context){session.Run, query.NewKeySigner(session, signer, log).Run, query.NewDeleter(session, store, log).Run} {
		wg.Go(func() { run(ctx) })
	}
	t.Cleanup(func() { cancel(); wg.Wait() })
	return signer, store
}

// TestObservabilityTwoOwnPlanesAndTheSharedOneAtOnce: organizations A and B
// each run a plane of their own and a third organization uses the shared
// plane, all as observability-query sessions against one amp-api. The shared
// plane runs alone first, while every organization's work waits, then all
// three at once. Each organization's gateway keys are signed by its own plane
// alone, and each deleted agent's spans are deleted by its organization's
// plane alone.
func TestObservabilityTwoOwnPlanesAndTheSharedOneAtOnce(t *testing.T) {
	w := newObsWorld(t)
	w = w.restart(observability.Name)
	w.withAgents(t)
	srv := httptest.NewTLSServer(w.internal)
	t.Cleanup(srv.Close)
	records := &auditRecords{}
	orgC := uuid.Must(uuid.NewV7()).String()
	credentials := map[string]string{}
	for _, o := range []obsOrg{w.a, w.b} {
		code, body := w.call(t, w.planeAdmin(t, o, records), http.MethodPost, planePath, map[string]string{
			"otlpEndpoint": "https://otel." + o.handle + ".example.com", "queryUrl": "https://traces." + o.handle + ".example.com",
			"gatewayOtlpEndpoint": "https://otel-grpc." + o.handle + ".example.com:4319",
		})
		require.Equal(t, http.StatusCreated, code, string(body))
		var connected observability.PlaneCredential
		require.NoError(t, json.Unmarshal(body, &connected))
		credentials[o.id] = connected.Credential
	}
	shared, err := w.host.IssueCredential(audit.WithRecorder(context.Background(), audit.NewNoopRecorder()),
		observability.Name, observability.QueryWorkload, observability.QueryWorkload)
	require.NoError(t, err)
	credentials[orgC] = shared.Secret

	// A deleted agent in each organization; the third has none in the core,
	// so its delete is queued as the module queues one.
	for _, o := range []obsOrg{w.a, w.b} {
		code, body := w.call(t, o.full, http.MethodDelete, "/api/v1/agents/"+obsAgent+"?project="+obsProject, nil)
		require.Equal(t, http.StatusNoContent, code, string(body))
	}
	require.NoError(t, w.db.Table("mod_observability_span_deletes").Create(map[string]any{
		"id": uuid.NewString(), "org_id": orgC, "agent_id": uuid.NewString(), "attempts": 0, "created_at": time.Now().UTC(),
	}).Error)
	queued := func() int64 {
		var n int64
		require.NoError(t, w.db.Table("mod_observability_span_deletes").Count(&n).Error)
		return n
	}
	eventually(t, "the three span deletes queued", func() bool { return queued() == 3 })

	signers, stores := map[string]*query.Signer{}, map[string]*orgDeletes{}
	signers[orgC], stores[orgC] = runPlane(t, srv, credentials[orgC], "q-shared")
	eventually(t, "the shared plane's first delete lease", func() bool { return len(stores[orgC].deleted()) > 0 })

	issuer, on := coreext.Lookup[spankeyv1.GatewayIssuer](spankeyv1.GatewayKeys.ID())
	require.True(t, on)
	var mu sync.Mutex
	keys := map[string][]string{}
	keysOf := func(org string) []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(keys[org])
	}
	var wg sync.WaitGroup
	for range 3 {
		for org := range credentials {
			wg.Go(func() {
				key, err := issuer.GatewayKey(context.Background(), spankeyv1.GatewayKeyRequest{OrgID: org, GatewayID: uuid.NewString()})
				if assert.NoError(t, err, org) {
					mu.Lock()
					keys[org] = append(keys[org], key.Token)
					mu.Unlock()
				}
			})
		}
	}
	eventually(t, "the shared plane's gateway keys", func() bool { return len(keysOf(orgC)) == 3 })
	assert.Empty(t, keysOf(w.a.id), "the shared plane signed none of A's keys")
	assert.Empty(t, keysOf(w.b.id), "the shared plane signed none of B's keys")

	for _, o := range []obsOrg{w.a, w.b} {
		signers[o.id], stores[o.id] = runPlane(t, srv, credentials[o.id], "q-"+o.handle)
	}
	wg.Wait()
	for org := range credentials {
		tokens := keysOf(org)
		assert.Len(t, tokens, 3, org)
		for _, token := range tokens {
			for signerOrg, signer := range signers {
				_, ok := gatewayKeyAt(t, signer, token)
				assert.Equal(t, signerOrg == org, ok, "a gateway key of %s at the plane of %s", org, signerOrg)
			}
		}
	}
	eventually(t, "each organization's span delete done", func() bool { return queued() == 0 })
	for org, store := range stores {
		assert.Equal(t, []string{org}, store.deleted(), "the spans deleted by the plane of %s", org)
	}
}
