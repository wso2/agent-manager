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

package observability

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/spankeyv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

// fakeHost issues and revokes credentials and records the events published,
// as the module host does.
type fakeHost struct {
	mu      sync.Mutex
	issued  []modkit.CredentialRequest
	revoked []string
	events  []spankeyv1.PlaneChange
}

func (h *fakeHost) IssueCredential(_ context.Context, req modkit.CredentialRequest) (modkit.Credential, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.issued = append(h.issued, req)
	return modkit.Credential{ID: uuid.NewString(), Secret: "secret-" + uuid.NewString()}, nil
}

func (h *fakeHost) RevokeCredential(_ context.Context, id string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.revoked = append(h.revoked, id)
	return nil
}

func (h *fakeHost) PublishTx(_ context.Context, _ *gorm.DB, eventType string, data any) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if eventType == spankeyv1.PlaneChanged.Name() {
		h.events = append(h.events, data.(spankeyv1.PlaneChange))
	}
	return nil
}

// newPlanes is the plane routes on a new database.
func newPlanes(t *testing.T) (planes, *fakeHost, *gorm.DB) {
	t.Helper()
	db := queueDB(t)
	host := &fakeHost{}
	return planes{db: func() *gorm.DB { return db }, host: host, log: slog.New(slog.DiscardHandler)}, host, db
}

// asUser calls h as a user of org with body.
func asUser(h http.HandlerFunc, org, method, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "/observability/plane", strings.NewReader(body))
	ctx := modkit.WithPrincipal(modkit.WithOrgID(r.Context(), org), modkit.Principal{User: "admin-of-" + org})
	w := httptest.NewRecorder()
	h(w, r.WithContext(ctx))
	return w
}

// addresses is a connect body for org's plane at host.
func addresses(host string) string {
	return `{"otlpEndpoint":"https://otel.` + host + `/","gatewayOtlpEndpoint":"https://otel-grpc.` + host +
		`:4319","queryUrl":"https://traces.` + host + `"}`
}

// connectPlane connects org's plane at host and returns what connect answered.
func connectPlane(t *testing.T, p planes, org, host string) PlaneCredential {
	t.Helper()
	w := asUser(p.connect, org, http.MethodPost, addresses(host))
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	var got PlaneCredential
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
	return got
}

// planeOf is the workload of org's plane, as its heartbeat token names it.
func planeOf(t *testing.T, db *gorm.DB, org string) modkit.Workload {
	t.Helper()
	row, err := findPlane(context.Background(), db, org)
	require.NoError(t, err)
	return modkit.Workload{
		Module: Name, Name: QueryWorkload, Instance: "q-1", OrgID: org, Subject: row.Subject,
		Scopes: []string{obsproto.ScopeKeysSign, obsproto.ScopeTracesDelete, obsproto.ScopeHealthReport},
	}
}

// sharedQuery is the shared plane's workload: its credential names no organization.
var sharedQuery = modkit.Workload{
	Module: Name, Name: QueryWorkload, Instance: "q-1", Subject: QueryWorkload,
	Scopes: []string{obsproto.ScopeKeysSign, obsproto.ScopeTracesDelete, obsproto.ScopeHealthReport},
}

// callAs runs h as workload wl with body.
func callAs(h http.HandlerFunc, wl modkit.Workload, body any) *httptest.ResponseRecorder {
	b, _ := json.Marshal(body)
	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(string(b)))
	w := httptest.NewRecorder()
	h(w, r.WithContext(modkit.WithWorkload(r.Context(), wl)))
	return w
}

// TestPlaneConnectReadRotateDisconnect: an admin connects the organization's
// plane and gets its credential once; reading it shows no credential; a new
// credential revokes the old one; disconnecting revokes the credential and
// removes the plane, and tells the gateways at once.
func TestPlaneConnectReadRotateDisconnect(t *testing.T) {
	p, host, db := newPlanes(t)
	assert.Equal(t, http.StatusNotFound, asUser(p.getPlane, orgA, http.MethodGet, "").Code)

	w := asUser(p.connect, orgA, http.MethodPost, addresses("a.example.com"))
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	assert.Equal(t, "no-store", w.Header().Get("Cache-Control"))
	var first PlaneCredential
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &first))
	require.NotEmpty(t, first.Credential)
	assert.Equal(t, PlaneAddresses{
		OTLPEndpoint: "https://otel.a.example.com", GatewayOTLPEndpoint: "https://otel-grpc.a.example.com:4319",
		QueryURL: "https://traces.a.example.com",
	}, first.Plane.PlaneAddresses)
	assert.Equal(t, "admin-of-"+orgA, first.Plane.ConnectedBy)
	assert.False(t, first.Plane.Connected, "not connected before it reports")
	require.Len(t, host.issued, 1)
	assert.Equal(t, QueryWorkload, host.issued[0].Workload)
	assert.Equal(t, orgA, host.issued[0].OrgID, "the credential is bound to the caller's organization")
	assert.True(t, strings.HasPrefix(host.issued[0].Subject, planeSubjectPrefix))
	assert.Empty(t, host.events, "the gateways are told only once the plane reports")

	w = asUser(p.getPlane, orgA, http.MethodGet, "")
	require.Equal(t, http.StatusOK, w.Code)
	assert.NotContains(t, w.Body.String(), first.Credential, "the credential is shown once")
	var read PlaneView
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &read))
	assert.Equal(t, first.Plane.CredentialID, read.CredentialID)
	assert.Nil(t, read.LastSeenAt)
	assert.Equal(t, http.StatusNotFound, asUser(p.getPlane, orgB, http.MethodGet, "").Code, "another organization sees none")
	assert.Equal(t, http.StatusConflict, asUser(p.connect, orgA, http.MethodPost, addresses("b.example.com")).Code)
	assert.Len(t, host.issued, 1, "a second connect makes no credential")

	w = asUser(p.rotate, orgA, http.MethodPost, "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, "no-store", w.Header().Get("Cache-Control"))
	var second PlaneCredential
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &second))
	assert.NotEqual(t, first.Credential, second.Credential)
	assert.NotEqual(t, first.Plane.CredentialID, second.Plane.CredentialID)
	assert.Equal(t, []string{first.Plane.CredentialID}, host.revoked, "the old credential is revoked")
	assert.Equal(t, orgA, host.issued[1].OrgID)
	assert.NotEqual(t, host.issued[0].Subject, host.issued[1].Subject, "each credential has its own subject")
	w = asUser(p.getPlane, orgA, http.MethodGet, "")
	assert.NotContains(t, w.Body.String(), second.Credential)
	assert.Contains(t, w.Body.String(), second.Plane.CredentialID)

	w = asUser(p.disconnect, orgA, http.MethodDelete, "")
	require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
	assert.Equal(t, []string{first.Plane.CredentialID, second.Plane.CredentialID}, host.revoked)
	assert.Equal(t, []spankeyv1.PlaneChange{{OrgID: orgA}}, host.events)
	_, err := findPlane(context.Background(), db, orgA)
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
	for name, h := range map[string]http.HandlerFunc{"read": p.getPlane, "new credential": p.rotate, "disconnect": p.disconnect} {
		assert.Equal(t, http.StatusNotFound, asUser(h, orgA, http.MethodPost, "").Code, name)
	}
	connectPlane(t, p, orgA, "a.example.com")
}

// TestPlaneConnectTakesOnlyTheCallersOrganization: the body names the three
// addresses and nothing else, so it can't name another organization, and the
// plane is the caller's.
func TestPlaneConnectTakesOnlyTheCallersOrganization(t *testing.T) {
	p, host, db := newPlanes(t)
	for _, field := range []string{"orgId", "org_id", "organization", "ouId"} {
		body := strings.TrimSuffix(addresses("b.example.com"), "}") + `,"` + field + `":"` + orgB + `"}`
		assert.Equal(t, http.StatusBadRequest, asUser(p.connect, orgA, http.MethodPost, body).Code, field)
	}
	assert.Empty(t, host.issued)
	for _, org := range []string{"", "default", "not-a-uuid"} {
		assert.Equal(t, http.StatusBadRequest, asUser(p.connect, org, http.MethodPost, addresses("a.example.com")).Code, org)
	}
	var n int64
	require.NoError(t, db.Model(&plane{}).Count(&n).Error)
	assert.Zero(t, n)

	connectPlane(t, p, orgA, "a.example.com")
	_, err := findPlane(context.Background(), db, orgB)
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
	assert.Equal(t, http.StatusNotFound, asUser(p.rotate, orgB, http.MethodPost, "").Code, "B can't replace A's credential")
	assert.Equal(t, http.StatusNotFound, asUser(p.disconnect, orgB, http.MethodDelete, "").Code, "B can't disconnect A's plane")
	_, err = findPlane(context.Background(), db, orgA)
	assert.NoError(t, err)
}

// TestPlaneAddressesAreChecked: each address is an http(s) URL with a host
// and no login, query or fragment; the refusal names the field and never
// the value.
func TestPlaneAddressesAreChecked(t *testing.T) {
	p, host, _ := newPlanes(t)
	good := map[string]string{
		"otlpEndpoint": "https://otel.example.com", "gatewayOtlpEndpoint": "https://otel-grpc.example.com:4319",
		"queryUrl": "https://traces.example.com",
	}
	for _, tc := range []struct{ field, value string }{
		{"otlpEndpoint", ""},
		{"otlpEndpoint", "ftp://otel.example.com"},
		{"otlpEndpoint", "javascript:alert(1)"},
		{"otlpEndpoint", "otel.example.com"},
		{"otlpEndpoint", "https://"},
		{"otlpEndpoint", "https:///v1"},
		{"otlpEndpoint", "https://user:s3cret@otel.example.com"},
		{"otlpEndpoint", "https://otel.example.com/?token=s3cret"},
		{"otlpEndpoint", "https://otel.example.com/#s3cret"},
		{"otlpEndpoint", "https://otel.example.com/#"},
		{"queryUrl", "https://traces.example.com#"},
		{"gatewayOtlpEndpoint", "https://otel-grpc.example.com:4319/#"},
		{"otlpEndpoint", "https://otel.example.com/v1/traces"},
		{"otlpEndpoint", "https://otel.example.com/" + strings.Repeat("s3cret", 400)},
		{"gatewayOtlpEndpoint", "grpc://otel-grpc.example.com:4319"},
		{"gatewayOtlpEndpoint", "https://otel-grpc.example.com"},
		{"gatewayOtlpEndpoint", "https://:4319"},
		{"gatewayOtlpEndpoint", "https://user:s3cret@otel-grpc.example.com:4319"},
		{"gatewayOtlpEndpoint", "https://otel-grpc.example.com:4319/v1"},
		{"queryUrl", "http://traces.example.com"},
		{"queryUrl", "https://user:s3cret@traces.example.com"},
		{"queryUrl", "https://"},
	} {
		body := map[string]string{}
		for k, v := range good {
			body[k] = v
		}
		body[tc.field] = tc.value
		b, _ := json.Marshal(body)
		w := asUser(p.connect, orgA, http.MethodPost, string(b))
		if assert.Equal(t, http.StatusBadRequest, w.Code, "%s=%q", tc.field, tc.value) {
			assert.Contains(t, w.Body.String(), tc.field, "%s=%q", tc.field, tc.value)
			assert.NotContains(t, w.Body.String(), "s3cret", "%s=%q", tc.field, tc.value)
		}
	}
	assert.Empty(t, host.issued, "no credential is made for a refused body")
	b, _ := json.Marshal(map[string]string{
		"otlpEndpoint": "http://localhost:4318", "gatewayOtlpEndpoint": "http://otel-collector:4319", "queryUrl": "http://localhost:9098",
	})
	assert.Equal(t, http.StatusCreated, asUser(p.connect, orgA, http.MethodPost, string(b)).Code, "plain http on this machine, as the settings allow")
}

// TestSetupNamesTheOrganizationsPlane: an organization with its own plane
// gets its addresses and the shared plane's query URL for its older traces;
// one without gets the settings.
func TestSetupNamesTheOrganizationsPlane(t *testing.T) {
	p, _, db := newPlanes(t)
	connectPlane(t, p, orgA, "a.example.com")
	shared := AgentSetup{OTLPEndpoint: "https://otel.example.com", QueryURL: "https://traces.example.com", Plane: sharedPlane}
	route := setupRoute{shared: shared, db: func() *gorm.DB { return db }, log: slog.New(slog.DiscardHandler)}
	setupOf := func(org string) AgentSetup {
		w := asUser(route.getSetup, org, http.MethodGet, "")
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		var got AgentSetup
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
		return got
	}
	assert.Equal(t, AgentSetup{
		OTLPEndpoint: "https://otel.a.example.com", GatewayOTLPEndpoint: "https://otel-grpc.a.example.com:4319",
		QueryURL: "https://traces.a.example.com", Plane: ownPlane, SharedQueryURL: "https://traces.example.com",
	}, setupOf(orgA))
	assert.Equal(t, shared, setupOf(orgB))

	keys := gatewayKeys{keyRequests: keyRequests{db: func() *gorm.DB { return db }}, endpoint: "https://otel-grpc.example.com:4319"}
	got, err := keys.GatewayEndpoint(context.Background(), orgA)
	require.NoError(t, err)
	assert.Equal(t, "https://otel-grpc.a.example.com:4319", got)
	got, err = keys.GatewayEndpoint(context.Background(), orgB)
	require.NoError(t, err)
	assert.Equal(t, "https://otel-grpc.example.com:4319", got)
}

// TestAnUpperCaseOrganizationIDIsKeptInLowerCase: an identity provider may
// name the organization in upper case. Its plane and its work are kept in
// lower case, as the host keeps the plane credential's organization, so on
// SQLite too its plane is served its work, and the shared plane none of it.
func TestAnUpperCaseOrganizationIDIsKeptInLowerCase(t *testing.T) {
	p, host, db := newPlanes(t)
	upper := strings.ToUpper(orgA)
	connectPlane(t, p, upper, "a.example.com")
	assert.Equal(t, orgA, host.issued[0].OrgID)
	row, err := findPlane(context.Background(), db, orgA)
	require.NoError(t, err)
	assert.Equal(t, orgA, row.OrgID)
	assert.Equal(t, http.StatusOK, asUser(p.getPlane, upper, http.MethodGet, "").Code)
	keys := gatewayKeys{keyRequests: newKeyRequests(db, time.Second, slog.New(slog.DiscardHandler)), endpoint: "https://otel-grpc.example.com:4319"}
	endpoint, err := keys.GatewayEndpoint(context.Background(), upper)
	require.NoError(t, err)
	assert.Equal(t, "https://otel-grpc.a.example.com:4319", endpoint)

	d := deletes{db: func() *gorm.DB { return db }, log: slog.New(slog.DiscardHandler)}
	require.NoError(t, d.agentDeleted(context.Background(), agentDeletedEvent(upper, `{"id":"`+agent1+`"}`)))
	require.NoError(t, keys.CancelGatewayKeys(context.Background(), nil, spankeyv1.GatewayKeyCancel{OrgID: upper, GatewayID: uuid.NewString()}))
	lease := obsproto.LeaseRequest{Max: 10}
	assert.Empty(t, leasedKeys(t, callAs(keys.lease, sharedQuery, lease)))
	assert.Empty(t, leased(t, callAs(d.lease, sharedQuery, lease)))
	planeA := planeOf(t, db, orgA)
	assert.Equal(t, []string{orgA}, orgsOf(leasedKeys(t, callAs(keys.lease, planeA, lease))))
	assert.Equal(t, []string{orgA}, orgsOf(leased(t, callAs(d.lease, planeA, lease))))
	h := reports{db: func() *gorm.DB { return db }, events: host, log: slog.New(slog.DiscardHandler)}
	assert.Equal(t, http.StatusNoContent, callAs(h.report, planeA, obsproto.Report{Store: "clickhouse"}).Code)
	assert.Equal(t, http.StatusNoContent, asUser(p.disconnect, upper, http.MethodDelete, "").Code)
}

// planeWork is organization A and B's own planes and C on the shared one,
// with a key request and a span delete waiting for each.
func planeWork(t *testing.T) (planes, keyRequests, deletes, *gorm.DB) {
	t.Helper()
	p, _, db := newPlanes(t)
	connectPlane(t, p, orgA, "a.example.com")
	connectPlane(t, p, orgB, "b.example.com")
	k := newKeyRequests(db, time.Second, slog.New(slog.DiscardHandler))
	d := deletes{db: func() *gorm.DB { return db }, log: slog.New(slog.DiscardHandler)}
	for i, org := range []string{orgA, orgB, orgC} {
		row := waitingRow(org, dbx.Now())
		row.Slot = i
		require.NoError(t, db.Create(&row).Error)
		require.NoError(t, d.agentDeleted(context.Background(), agentDeletedEvent(org, `{"id":"`+agent1+`"}`)))
	}
	return p, k, d, db
}

// orgsOf are the organizations of leased tasks.
func orgsOf[T obsproto.KeyTask | obsproto.DeleteTask](tasks []T) []string {
	var orgs []string
	for _, task := range tasks {
		switch t := any(task).(type) {
		case obsproto.KeyTask:
			orgs = append(orgs, t.OrgID)
		case obsproto.DeleteTask:
			orgs = append(orgs, t.OrgID)
		}
	}
	return orgs
}

// TestEachPlaneLeasesOnlyItsOrganizationsWork: an organization's plane leases
// only its organization's key requests and span deletes, and the shared plane
// only those of organizations with no plane of their own; after a disconnect,
// the shared plane leases them again.
func TestEachPlaneLeasesOnlyItsOrganizationsWork(t *testing.T) {
	p, k, d, db := planeWork(t)
	lease := obsproto.LeaseRequest{Max: 10}
	planeA, planeB := planeOf(t, db, orgA), planeOf(t, db, orgB)
	assert.Equal(t, []string{orgA}, orgsOf(leasedKeys(t, callAs(k.lease, planeA, lease))))
	assert.Equal(t, []string{orgA}, orgsOf(leased(t, callAs(d.lease, planeA, lease))))
	assert.Equal(t, []string{orgB}, orgsOf(leasedKeys(t, callAs(k.lease, planeB, lease))))
	assert.Equal(t, []string{orgB}, orgsOf(leased(t, callAs(d.lease, planeB, lease))))
	assert.Equal(t, []string{orgC}, orgsOf(leasedKeys(t, callAs(k.lease, sharedQuery, lease))))
	assert.Equal(t, []string{orgC}, orgsOf(leased(t, callAs(d.lease, sharedQuery, lease))))

	// A disconnects: once A's leases run out, the shared plane takes A's work,
	// and A's plane gets nothing more.
	require.Equal(t, http.StatusNoContent, asUser(p.disconnect, orgA, http.MethodDelete, "").Code)
	require.NoError(t, db.Model(&keyRequest{}).Where("org_id = ?", orgA).Update("claimed_until", time.Now().UTC().Add(-time.Second)).Error)
	require.NoError(t, db.Table(spanDeletesTable).Where("org_id = ?", orgA).Update("claimed_until", time.Now().UTC().Add(-time.Second)).Error)
	assert.Equal(t, http.StatusUnauthorized, callAs(k.lease, planeA, lease).Code)
	assert.Equal(t, http.StatusUnauthorized, callAs(d.lease, planeA, lease).Code)
	assert.Equal(t, []string{orgA}, orgsOf(leasedKeys(t, callAs(k.lease, sharedQuery, lease))))
	assert.Equal(t, []string{orgA}, orgsOf(leased(t, callAs(d.lease, sharedQuery, lease))))
}

// TestGatewayKeyCancelsGoOnlyToTheirOrganizationsPlane: a gateway key cancel
// is leased, as a key request is, only by its organization's own plane, or by
// the shared plane when the organization has none.
func TestGatewayKeyCancelsGoOnlyToTheirOrganizationsPlane(t *testing.T) {
	p, _, db := newPlanes(t)
	connectPlane(t, p, orgA, "a.example.com")
	connectPlane(t, p, orgB, "b.example.com")
	k := newKeyRequests(db, time.Second, slog.New(slog.DiscardHandler))
	for _, org := range []string{orgA, orgB, orgC} {
		c := spankeyv1.GatewayKeyCancel{OrgID: org, GatewayID: uuid.NewString(), KeyID: uuid.NewString()}
		require.NoError(t, k.CancelGatewayKeys(context.Background(), nil, c))
	}
	cancels := func(wl modkit.Workload) []string {
		tasks := leasedKeys(t, callAs(k.lease, wl, obsproto.LeaseRequest{Max: 10}))
		for _, task := range tasks {
			assert.Equal(t, obsproto.KeyKindGatewayCancel, task.Kind)
		}
		return orgsOf(tasks)
	}
	assert.Equal(t, []string{orgA}, cancels(planeOf(t, db, orgA)))
	assert.Equal(t, []string{orgB}, cancels(planeOf(t, db, orgB)))
	assert.Equal(t, []string{orgC}, cancels(sharedQuery))
}

// TestAPlaneCantAnswerAnotherOrganizationsWork: a plane that returns a key or
// marks a delete done for another organization's request, by an ID it
// guessed, or even under that request's lease, is refused, and the request
// stays unanswered for its own plane.
func TestAPlaneCantAnswerAnotherOrganizationsWork(t *testing.T) {
	_, k, d, db := planeWork(t)
	lease := obsproto.LeaseRequest{Max: 10}
	planeA, planeB := planeOf(t, db, orgA), planeOf(t, db, orgB)
	keyA := leasedKeys(t, callAs(k.lease, planeA, lease))[0]
	delA := leased(t, callAs(d.lease, planeA, lease))[0]
	keyB := leasedKeys(t, callAs(k.lease, planeB, lease))[0]
	// amp-api can't open a sealed key, so any sealed bytes would be taken.
	const sealed = "AAAA"
	for name, wl := range map[string]modkit.Workload{"B's plane": planeB, "the shared plane": sharedQuery} {
		for _, leaseID := range []string{keyA.LeaseID, keyB.LeaseID} {
			w := callAs(k.done, wl, obsproto.KeyDoneRequest{ID: keyA.ID, LeaseID: leaseID, SealedKey: sealed})
			assert.Equal(t, http.StatusConflict, w.Code, name)
		}
		assert.Equal(t, http.StatusConflict, callAs(d.done, wl, obsproto.DoneRequest{ID: delA.ID, LeaseID: delA.LeaseID}).Code, name)
	}
	var row keyRequest
	require.NoError(t, db.Where("id = ?", keyA.ID).Take(&row).Error)
	assert.Nil(t, row.SealedKey, "no key was taken for A's request")
	var n int64
	require.NoError(t, db.Table(spanDeletesTable).Where("id = ?", delA.ID).Count(&n).Error)
	assert.Equal(t, int64(1), n, "A's delete is still waiting")
	assert.Equal(t, http.StatusNoContent, callAs(d.done, planeA, obsproto.DoneRequest{ID: delA.ID, LeaseID: delA.LeaseID}).Code)
}

// TestAReplacedCredentialGetsNoWork: once a plane's credential is replaced,
// a token made from the old one gets no work and keeps no report; the new
// one does.
func TestAReplacedCredentialGetsNoWork(t *testing.T) {
	p, k, d, db := planeWork(t)
	old := planeOf(t, db, orgA)
	require.Equal(t, http.StatusOK, asUser(p.rotate, orgA, http.MethodPost, "").Code)
	lease := obsproto.LeaseRequest{Max: 10}
	h := reports{db: func() *gorm.DB { return db }, events: p.host, log: slog.New(slog.DiscardHandler)}
	assert.Equal(t, http.StatusUnauthorized, callAs(k.lease, old, lease).Code)
	assert.Equal(t, http.StatusUnauthorized, callAs(d.lease, old, lease).Code)
	assert.Equal(t, http.StatusUnauthorized, callAs(h.report, old, obsproto.Report{Store: "clickhouse"}).Code)
	assert.Equal(t, http.StatusUnauthorized, callAs(k.done, old, obsproto.KeyDoneRequest{ID: uuid.NewString(), LeaseID: "x", SealedKey: "AA"}).Code)
	current := planeOf(t, db, orgA)
	assert.Equal(t, []string{orgA}, orgsOf(leasedKeys(t, callAs(k.lease, current, lease))))
	// A credential bound to an organization with no plane gets nothing.
	stray := current
	stray.OrgID = orgC
	assert.Equal(t, http.StatusUnauthorized, callAs(k.lease, stray, lease).Code)
}

// TestAPlanesReportIsKeptOnItsRow: an organization's plane reports to its
// own row, which the read route shows as connected; the shared plane's health
// never shows it.
func TestAPlanesReportIsKeptOnItsRow(t *testing.T) {
	p, host, db := newPlanes(t)
	connectPlane(t, p, orgA, "a.example.com")
	h := reports{db: func() *gorm.DB { return db }, events: host, log: slog.New(slog.DiscardHandler)}
	reachable := true
	newest := time.Now().Add(-time.Minute).UTC().Truncate(time.Second)
	rep := obsproto.Report{Store: "clickhouse", StoreReachable: &reachable, NewestSpan: &newest}
	require.Equal(t, http.StatusNoContent, callAs(h.report, planeOf(t, db, orgA), rep).Code)

	w := asUser(p.getPlane, orgA, http.MethodGet, "")
	require.Equal(t, http.StatusOK, w.Code)
	var got PlaneView
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
	assert.True(t, got.Connected)
	require.NotNil(t, got.LastSeenAt)
	assert.WithinDuration(t, time.Now(), *got.LastSeenAt, 5*time.Second)
	require.NotNil(t, got.Report)
	assert.Equal(t, "clickhouse", got.Report.Store)
	assert.Equal(t, &reachable, got.Report.StoreReachable)
	assert.True(t, newest.Equal(*got.Report.NewestSpan))
	var n int64
	require.NoError(t, db.Model(&healthReport{}).Count(&n).Error)
	assert.Zero(t, n, "the shared plane's health holds no own plane's report")

	require.NoError(t, db.Model(&plane{}).Where("org_id = ?", orgA).Update("last_seen_at", time.Now().UTC().Add(-2*planeLive)).Error)
	w = asUser(p.getPlane, orgA, http.MethodGet, "")
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
	assert.False(t, got.Connected, "a plane silent for longer than the live window is not connected")
}

// TestGatewaysAreToldOnceThePlaneFirstReports: a connect tells the
// organization's gateways nothing, since its plane can't be running yet; the
// plane's first report tells them once, and a disconnect at once.
func TestGatewaysAreToldOnceThePlaneFirstReports(t *testing.T) {
	p, host, db := newPlanes(t)
	connectPlane(t, p, orgA, "a.example.com")
	connectPlane(t, p, orgB, "b.example.com")
	assert.Empty(t, host.events)
	h := reports{db: func() *gorm.DB { return db }, events: host, log: slog.New(slog.DiscardHandler)}
	rep := obsproto.Report{Store: "clickhouse"}
	for range 2 {
		require.Equal(t, http.StatusNoContent, callAs(h.report, planeOf(t, db, orgA), rep).Code)
	}
	assert.Equal(t, []spankeyv1.PlaneChange{{OrgID: orgA}}, host.events, "A's first report tells A's gateways, once")
	require.Equal(t, http.StatusOK, asUser(p.rotate, orgA, http.MethodPost, "").Code)
	require.Equal(t, http.StatusNoContent, callAs(h.report, planeOf(t, db, orgA), rep).Code)
	require.Equal(t, http.StatusNoContent, callAs(h.report, sharedQuery, rep).Code)
	assert.Len(t, host.events, 1, "neither a new credential's report nor the shared plane's tells them again")
	row, err := findPlane(context.Background(), db, orgA)
	require.NoError(t, err)
	assert.Equal(t, "clickhouse", *row.Store, "the first report is kept too")

	require.Equal(t, http.StatusNoContent, asUser(p.disconnect, orgB, http.MethodDelete, "").Code)
	assert.Equal(t, []spankeyv1.PlaneChange{{OrgID: orgA}, {OrgID: orgB}}, host.events, "a disconnect tells them at once")
}

// servePlane answers k's key requests as workload wl, signing with p, until
// the test ends.
func servePlane(t *testing.T, k keyRequests, p *fakePlane, wl modkit.Workload) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		for ctx.Err() == nil {
			w := callAs(k.lease, wl, obsproto.LeaseRequest{Max: 10})
			var lease obsproto.KeyLeaseResponse
			if w.Code == http.StatusOK && json.Unmarshal(w.Body.Bytes(), &lease) == nil {
				for _, task := range lease.Tasks {
					key := p.sign
					if task.Kind == obsproto.KeyKindGateway {
						key = func(t *testing.T, task obsproto.KeyTask) string { return p.signGateway(t, task, nil) }
					}
					sealed, err := obsproto.Seal(task.SealKey, task.ID, []byte(key(t, task)))
					if err == nil {
						callAs(k.done, wl, obsproto.KeyDoneRequest{ID: task.ID, LeaseID: task.LeaseID, SealedKey: sealed})
					}
				}
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	t.Cleanup(func() { cancel(); <-done })
}

// TestTwoOwnPlanesAndTheSharedOneAtOnce: organizations A and B each run a
// plane and C uses the shared one, all at once: each organization's keys are
// signed by its own plane alone.
func TestTwoOwnPlanesAndTheSharedOneAtOnce(t *testing.T) {
	p, _, db := newPlanes(t)
	connectPlane(t, p, orgA, "a.example.com")
	connectPlane(t, p, orgB, "b.example.com")
	k := newKeyRequests(db, 5*time.Second, slog.New(slog.DiscardHandler))
	signers := map[string]*fakePlane{orgA: newFakePlane(t), orgB: newFakePlane(t), orgC: newFakePlane(t)}
	servePlane(t, k, signers[orgA], planeOf(t, db, orgA))
	servePlane(t, k, signers[orgB], planeOf(t, db, orgB))
	servePlane(t, k, signers[orgC], sharedQuery)

	var mu sync.Mutex
	got := map[string][]string{}
	var wg sync.WaitGroup
	for range 3 {
		for _, org := range []string{orgA, orgB, orgC} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				key, err := k.GatewayKey(context.Background(), spankeyv1.GatewayKeyRequest{OrgID: org, GatewayID: uuid.NewString()})
				if assert.NoError(t, err, org) {
					mu.Lock()
					got[org] = append(got[org], key.Token)
					mu.Unlock()
				}
			}()
		}
		for org, agent := range map[string]string{orgA: "bot", orgB: "other"} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				key, err := k.AgentKey(context.Background(), spankeyv1.AgentKeyRequest{OrgID: org, Project: "shop", Agent: agent, Lifetime: time.Hour})
				if assert.NoError(t, err, org) {
					mu.Lock()
					got[org] = append(got[org], key.Token)
					mu.Unlock()
				}
			}()
		}
	}
	wg.Wait()
	for org, keys := range got {
		for _, key := range keys {
			for signer, plane := range signers {
				assert.Equal(t, signer == org, slices.Contains(plane.keys(), key), "a key of %s signed by %s's plane", org, signer)
			}
		}
	}
	assert.Len(t, got[orgA], 6)
	assert.Len(t, got[orgB], 6)
	assert.Len(t, got[orgC], 3)
}
