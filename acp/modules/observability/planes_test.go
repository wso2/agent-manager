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
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/wso2/agent-manager/acp/modkit"
	"github.com/wso2/agent-manager/acp/modkit/contracts/spankeyv1"
	"github.com/wso2/agent-manager/acp/modules/observability/obsproto"
	"github.com/wso2/agent-manager/acp/pkg/dbx"
)

// orgD is an organization that owns no plane.
const orgD = "0d000000-0000-4000-8000-000000000000"

// newPlaneCredential adds a connected plane's credential, whose subject names the plane, and returns it.
func (f *fakeCore) newPlaneCredential(subject, org string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.creds == nil {
		f.creds = map[string]modkit.Workload{}
	}
	credential := uuid.NewString() + "." + uuid.NewString()
	f.creds[credential] = modkit.Workload{Module: Name, Name: PlaneWorkload, Subject: subject, OrgID: org}
	return credential
}

// addPlane writes a plane owned by owner, not yet opened, and returns its ID and a credential for it.
func addPlane(t *testing.T, db *gorm.DB, core *fakeCore, owner string) (string, string) {
	t.Helper()
	id, subject := uuid.NewString(), planeSubjectPrefix+uuid.NewString()
	row := plane{
		ID: id, Name: "plane of " + owner[:2], OwnerOrgID: owner, OTLPEndpoint: "https://otel-" + owner[:2] + ".example.com",
		GatewayOTLPEndpoint: "https://gateway-otel-" + owner[:2] + ".example.com:4319", ControllerURL: "https://traces-" + owner[:2] + ".example.com",
		CredentialID: uuid.NewString(), Subject: subject, ConnectedAt: dbx.Now(),
	}
	require.NoError(t, db.Create(&row).Error)
	return id, core.newPlaneCredential(subject, "")
}

// fakeHost makes and revokes plane credentials in a fakeCore, as the core does.
type fakeHost struct {
	core    *fakeCore
	mu      sync.Mutex
	secrets map[string]string
	issued  []modkit.CredentialRequest
}

func (f *fakeHost) IssueCredential(ctx context.Context, req modkit.CredentialRequest) (modkit.Credential, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if req.OrgID == "" {
		req.OrgID = modkit.OrgID(ctx) // as the host binds the credential to the caller's organization
	}
	f.issued = append(f.issued, req)
	id, secret := uuid.NewString(), f.core.newPlaneCredential(req.Subject, req.OrgID)
	f.secrets[id] = secret
	return modkit.Credential{ID: id, Secret: secret}, nil
}

func (f *fakeHost) RevokeCredential(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	secret, ok := f.secrets[id]
	if !ok {
		return modkit.ErrNotFound
	}
	delete(f.secrets, id)
	f.core.revoke(secret)
	return nil
}

// orgFailsCore is planesCore whose organization reads fail.
type orgFailsCore struct{ planesCore }

func (orgFailsCore) GetOrg(context.Context, string) (modkit.Org, error) {
	return modkit.Org{}, errors.New("the database is unavailable")
}

// planesCore is keysCore with organization C, its agent "bot3" and its default environment.
type planesCore struct{ keysCore }

func (c planesCore) GetOrg(ctx context.Context, orgID string) (modkit.Org, error) {
	if orgID == orgC {
		return modkit.Org{ID: orgC, Handle: "initech"}, nil
	}
	return c.keysCore.GetOrg(ctx, orgID)
}

func (c planesCore) GetAgentByName(ctx context.Context, orgID, project, name string) (modkit.Agent, error) {
	if orgID == orgC && project == "shop" && name == "bot3" {
		return modkit.Agent{ID: agent3, OrgID: orgC, ProjectID: projectA, ProjectName: "shop", Name: "bot3"}, nil
	}
	return c.keysCore.GetAgentByName(ctx, orgID, project, name)
}

func (c planesCore) GetEnvironmentByName(ctx context.Context, orgID, name string) (modkit.Environment, error) {
	if orgID == orgC && name == "default" {
		return modkit.Environment{ID: "e3000000-0000-4000-8000-000000000000", OrgID: orgC, Name: name}, nil
	}
	return c.keysCore.GetEnvironmentByName(ctx, orgID, name)
}

// auditRecord is the audit record of one call: what the route added to it.
type auditRecord struct {
	details map[string]any
}

func (a *auditRecord) AuditDetail(key string, value any)                          { a.details[key] = value }
func (a *auditRecord) AuditResource(_, _, _ string)                               {}
func (a *auditRecord) AuditEnvironment(string)                                    {}
func (a *auditRecord) AuditProject(string)                                        {}
func (a *auditRecord) AuditInternalCaller(context.Context, modkit.InternalCaller) {}

// planeAPI is one acp copy serving the plane routes, its hub, and what it told of moves.
type planeAPI struct {
	*testHub
	p    planes
	host *fakeHost
	keys keyRequests
	core *fakeCore

	mu        sync.Mutex
	moves     []string
	failMoves bool
}

// planesOn is an acp copy on db, with a shared plane when shared is true.
func planesOn(t *testing.T, db *gorm.DB, core *fakeCore, shared bool) *planeAPI {
	t.Helper()
	a := &planeAPI{host: &fakeHost{core: core, secrets: map[string]string{}}, core: core}
	a.testHub = startHub(t, db, core, func(h *hub) {
		h.shared = shared
		h.pingEvery = 50 * time.Millisecond
		h.moved = func(_ context.Context, _ *gorm.DB, org, _ string) error {
			a.mu.Lock()
			defer a.mu.Unlock()
			if a.failMoves {
				return errors.New("the outbox is unavailable")
			}
			a.moves = append(a.moves, org)
			return nil
		}
		a.keys = keyRequests{db: h.db, core: planesCore{}, hub: h, log: h.log, wait: 200 * time.Millisecond, poll: 10 * time.Millisecond}
		h.on(obsproto.KindKeySigned, a.keys.signed)
		h.on(obsproto.KindHealthReport, reports{db: h.db, log: h.log}.report)
	})
	a.p = planes{db: a.db, host: a.host, core: func() modkit.CoreAPI { return planesCore{} }, hub: a.hub, log: a.log}
	return a
}

// moved are the organizations the copy told of a move, in order.
func (a *planeAPI) moved() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.moves)
}

// answer is a route's answer and the audit record it wrote.
type answer struct {
	code    int
	body    string
	header  http.Header
	details map[string]any
}

// call serves one route as org's admin with body; pathOrg, when set, is the path's {orgId}.
func (a *planeAPI) call(h http.HandlerFunc, org, body, pathOrg string) answer {
	r := httptest.NewRequest(http.MethodPost, "/observability/plane", strings.NewReader(body))
	if pathOrg != "" {
		r.SetPathValue("orgId", pathOrg)
	}
	rec := &auditRecord{details: map[string]any{}}
	ctx := modkit.WithPrincipal(modkit.WithOrgID(r.Context(), org), modkit.Principal{User: "admin-" + org[:2]})
	w := httptest.NewRecorder()
	h(w, r.WithContext(modkit.WithAuditScope(ctx, rec)))
	return answer{code: w.Code, body: w.Body.String(), header: w.Header(), details: rec.details}
}

// planeDoc is an ObservabilityPlane document with the spec given as JSON.
func planeDoc(spec string) string {
	return fmt.Sprintf(`{"apiVersion":%q,"kind":%q,"spec":%s}`, apiVersion, kindPlane, spec)
}

// connectBodyOf is a connect body for a plane named after org.
func connectBodyOf(org string) string {
	return planeDoc(fmt.Sprintf(`{"name":"plane of %[1]s","otlpEndpoint":"https://otel-%[1]s.example.com","gatewayOtlpEndpoint":"https://gateway-otel-%[1]s.example.com:4319","controllerUrl":"https://traces-%[1]s.example.com"}`, org[:2]))
}

// connectPlane connects a plane as org's admin and returns its ID and credential.
func (a *planeAPI) connectPlane(t *testing.T, org string) (string, string) {
	t.Helper()
	got := a.call(a.p.connect, org, connectBodyOf(org), "")
	require.Equal(t, http.StatusCreated, got.code, got.body)
	var made PlaneCredential
	require.NoError(t, json.Unmarshal([]byte(got.body), &made))
	return made.Plane.Metadata.UID, made.Credential
}

// open connects a plane's channel and reads its full copy and the messages its first open queued.
func (a *planeAPI) open(t *testing.T, credential, instance string) *testPlane {
	t.Helper()
	p := a.connect(t, credential, instance, true)
	p.fullCopy()
	return p
}

// joinCode makes a join code as the owner org's admin.
func (a *planeAPI) joinCode(t *testing.T, org string) string {
	t.Helper()
	got := a.call(a.p.makeJoinCode, org, "", "")
	require.Equal(t, http.StatusCreated, got.code, got.body)
	var code JoinCode
	require.NoError(t, json.Unmarshal([]byte(got.body), &code))
	return code.Code
}

// planeStatus reads the status of the caller's plane.
func (a *planeAPI) planeStatus(t *testing.T, org string) PlaneStatus {
	t.Helper()
	got := a.call(a.p.getPlane, org, "", "")
	require.Equal(t, http.StatusOK, got.code, got.body)
	var doc PlaneDocument
	require.NoError(t, json.Unmarshal([]byte(got.body), &doc))
	require.NotNil(t, doc.Status)
	return *doc.Status
}

// planeOfOrg is the plane that serves org now.
func (a *planeAPI) planeOfOrg(t *testing.T, org string) string {
	t.Helper()
	id, err := a.planeFor(context.Background(), a.db(), org)
	require.NoError(t, err)
	return id
}

// setupOf is what GET /observability/setup tells org.
func (a *planeAPI) setupOf(t *testing.T, shared AgentSetup, org string) AgentSetup {
	t.Helper()
	got, err := setupRoute{shared: shared, db: a.db, hub: a.hub, log: a.log}.of(context.Background(), org)
	require.NoError(t, err)
	return got
}

// orgsIn is the organization list a message or a copy part holds.
func orgsIn(t *testing.T, raw json.RawMessage) obsproto.PlaneOrgs {
	t.Helper()
	var orgs obsproto.PlaneOrgs
	require.NoError(t, json.Unmarshal(raw, &orgs))
	return orgs
}

// drain is every message p gets until it is quiet for 300 ms.
func drain(p *testPlane) []obsproto.Message {
	var got []obsproto.Message
	for {
		select {
		case msg, ok := <-p.msgs:
			if !ok {
				return got
			}
			got = append(got, msg)
		case <-time.After(300 * time.Millisecond):
			return got
		}
	}
}

// TestPlaneOfIsTheCredentialsPlane: a credential names its plane by its subject alone, one bound to an organization names none, and the shared plane's names it only while there is one.
func TestPlaneOfIsTheCredentialsPlane(t *testing.T) {
	db := queueDB(t)
	h := newHub(func() *gorm.DB { return db }, slog.New(slog.DiscardHandler), nil)
	planeA, _ := addPlane(t, db, &fakeCore{}, orgA)
	var subject string
	require.NoError(t, db.Model(&plane{}).Where("id = ?", planeA).Pluck("subject", &subject).Error)
	ctx := context.Background()

	for _, tc := range []struct {
		wl     modkit.Workload
		shared bool
		want   string
	}{
		{modkit.Workload{Name: PlaneWorkload, Subject: subject}, true, planeA},
		{modkit.Workload{Name: PlaneWorkload, Subject: subject}, false, planeA},
		{modkit.Workload{Name: PlaneWorkload, Subject: subject, OrgID: orgA}, true, ""},
		{modkit.Workload{Name: PlaneWorkload, Subject: planeSubjectPrefix + uuid.NewString()}, true, ""},
		{modkit.Workload{Name: ControllerWorkload}, true, obsproto.SharedPlane},
		{modkit.Workload{Name: ControllerWorkload, Subject: subject}, true, obsproto.SharedPlane},
		{modkit.Workload{Name: ControllerWorkload}, false, ""},
		{modkit.Workload{Name: ControllerWorkload, OrgID: orgA}, true, ""},
	} {
		h.shared = tc.shared
		got, known, err := h.planeOf(ctx, tc.wl)
		require.NoError(t, err)
		assert.Equal(t, tc.want != "", known, "%+v shared=%v", tc.wl, tc.shared)
		if known {
			assert.Equal(t, tc.want, got, "%+v shared=%v", tc.wl, tc.shared)
		}
	}

	planeOfOrg := func(org string) string {
		id, err := h.planeFor(ctx, db, org)
		require.NoError(t, err)
		return id
	}
	h.shared = true
	assert.Equal(t, obsproto.SharedPlane, planeOfOrg(orgA), "a plane serves its organization only once it opened")
	require.NoError(t, db.Transaction(func(tx *gorm.DB) error { return h.move(ctx, tx, strings.ToUpper(orgA), "", planeA) }))
	assert.Equal(t, planeA, planeOfOrg(orgA))
	assert.Equal(t, planeA, planeOfOrg(strings.ToUpper(orgA)), "an organization ID in upper case is the same one")
	assert.Equal(t, obsproto.SharedPlane, planeOfOrg(orgB))
	h.shared = false
	assert.Equal(t, planeA, planeOfOrg(orgA))
	assert.Empty(t, planeOfOrg(orgB), "no plane serves an organization with none connected and no shared plane")
	assert.Empty(t, planeOfOrg("not-an-org"))
}

// TestNoSharedPlaneQueuesNothing: with no shared plane, the shared plane's credential opens nothing, the setup says none,
// key requests get one clear answer and nothing is queued; once the organization's own plane opens, it serves the organization alone.
func TestNoSharedPlaneQueuesNothing(t *testing.T) {
	db := queueDB(t)
	core := &fakeCore{}
	a := planesOn(t, db, core, false)
	ctx := context.Background()
	none := AgentSetup{Plane: setupNone}

	status, code, _ := refusal(t, a.url, planeHeaders(core.newCredential(ControllerWorkload, ""), "q-0"))
	assert.Equal(t, http.StatusUnauthorized, status, "the shared plane's credential with no shared plane")
	assert.Equal(t, obsproto.CredentialRefused, code)
	assert.Equal(t, none, a.setupOf(t, none, orgA))

	_, err := a.keys.AgentKey(ctx, spankeyv1.AgentKeyRequest{OrgID: orgA, Project: "shop", Agent: "bot"})
	assert.ErrorIs(t, err, spankeyv1.ErrNoPlane)
	_, err = a.keys.GatewayKey(ctx, spankeyv1.GatewayKeyRequest{OrgID: orgA, GatewayID: gateway1})
	assert.ErrorIs(t, err, spankeyv1.ErrNoPlane)
	require.NoError(t, a.keys.CancelGatewayKeys(ctx, nil, spankeyv1.GatewayKeyCancel{OrgID: orgA, GatewayID: gateway1}))
	_, err = gatewayKeys{keyRequests: a.keys, setup: setupRoute{shared: none, db: a.db, hub: a.hub, log: a.log}}.GatewayEndpoint(ctx, orgA)
	assert.ErrorIs(t, err, spankeyv1.ErrNoPlane, "gateways are told tracing is off")
	deleted, err := json.Marshal(map[string]string{"id": agent1, "orgId": orgA})
	require.NoError(t, err)
	require.NoError(t, deletes{db: a.db, copy: settingsCopy{db: a.db, hub: a.hub}, log: a.log}.agentDeleted(ctx, modkit.Event{ID: uuid.NewString(), OrgID: orgA, Data: deleted}))
	w := spanKeyCall(a.keys, orgA, "/observability/agents/bot/span-key?project=shop", "")
	assert.Equal(t, http.StatusConflict, w.Code)
	assert.Contains(t, w.Body.String(), "Observability plane page")
	var queuedRows, keyRows int64
	require.NoError(t, db.Model(&planeMessage{}).Count(&queuedRows).Error)
	require.NoError(t, db.Model(&keyRequest{}).Count(&keyRows).Error)
	assert.Zero(t, queuedRows, "nothing is queued with no plane")
	assert.Zero(t, keyRows)

	planeA, credential := a.connectPlane(t, orgA)
	assert.Equal(t, none, a.setupOf(t, none, orgA), "the organization moves when its plane opens, not before")
	p := a.connect(t, credential, "q-0", true)
	full := p.fullCopy()
	assert.Equal(t, planeA, full.Plane)
	assert.Equal(t, obsproto.PlaneOrgs{Orgs: []string{orgA}}, orgsIn(t, full.Parts[obsproto.PartOrgs]))
	assert.Equal(t, []string{orgA}, a.moved())
	got := a.setupOf(t, none, orgA)
	assert.Equal(t, AgentSetup{
		Plane: setupOwn, OTLPEndpoint: "https://otel-0a.example.com", ControllerURL: "https://traces-0a.example.com",
		GatewayOTLPEndpoint: "https://gateway-otel-0a.example.com:4319",
	}, got)
	assert.Equal(t, none, a.setupOf(t, none, orgB), "another organization still has none")

	_, err = a.keys.GatewayKey(ctx, spankeyv1.GatewayKeyRequest{OrgID: orgA, GatewayID: gateway1})
	assert.ErrorIs(t, err, spankeyv1.ErrNoAnswer, "the plane got the request and didn't answer")
	sign := p.next()
	if sign.Kind == obsproto.KindPlaneOrgs {
		sign = p.next()
	}
	assert.Equal(t, obsproto.KindKeySign, sign.Kind)
	_, err = a.keys.GatewayKey(ctx, spankeyv1.GatewayKeyRequest{OrgID: orgB, GatewayID: gateway1})
	assert.ErrorIs(t, err, spankeyv1.ErrNoPlane)
}

// TestAnOrganizationMovesToItsOwnPlaneWhenItOpens: connecting a plane changes nothing until it first opens the channel;
// then the organization moves onto it in one step, once, and disconnecting moves it back to the shared plane at once.
func TestAnOrganizationMovesToItsOwnPlaneWhenItOpens(t *testing.T) {
	db := queueDB(t)
	core := &fakeCore{}
	a := planesOn(t, db, core, true)
	shared := AgentSetup{Plane: setupShared, OTLPEndpoint: "http://localhost:4318", ControllerURL: "http://localhost:9098"}
	sharedConn := a.open(t, core.newCredential(ControllerWorkload, ""), "q-shared")
	// What the organization sees of the shared plane, which is connected.
	sharedSeen, seen := shared, true
	sharedSeen.Connected = &seen

	got := a.call(a.p.connect, orgA, connectBodyOf(orgA), "")
	require.Equal(t, http.StatusCreated, got.code, got.body)
	assert.Equal(t, "no-store", got.header.Get("Cache-Control"))
	var made PlaneCredential
	require.NoError(t, json.Unmarshal([]byte(got.body), &made))
	require.NotEmpty(t, made.Credential)
	assert.False(t, made.Plane.Status.Serving)
	assert.Nil(t, made.Plane.Status.FirstOpenedAt)
	assert.Equal(t, "admin-0a", made.Plane.Status.ConnectedBy)
	// The shared plane is recorded as seen just after its full copy is sent.
	require.Eventually(t, func() bool {
		connected, err := seenConnected(context.Background(), db, obsproto.SharedPlane, dbx.Now())
		return err == nil && connected
	}, 5*time.Second, 10*time.Millisecond)
	assert.Equal(t, sharedSeen, a.setupOf(t, shared, orgA), "connecting alone moves nothing")
	assert.Empty(t, a.moved())
	require.Len(t, a.host.issued, 1)
	assert.Equal(t, modkit.CredentialRequest{Workload: PlaneWorkload, Subject: a.host.issued[0].Subject}, a.host.issued[0], "the credential names no organization")
	for k, v := range got.details {
		assert.NotContains(t, fmt.Sprint(v), made.Credential, "the audit record's %s holds the credential", k)
	}
	assert.Equal(t, made.Plane.Status.CredentialID, got.details["credentialId"])
	assert.Equal(t, http.StatusConflict, a.call(a.p.connect, orgA, connectBodyOf(orgA), "").code, "one plane per organization")
	_, err := a.keys.GatewayKey(context.Background(), spankeyv1.GatewayKeyRequest{OrgID: orgA, GatewayID: gateway1})
	assert.ErrorIs(t, err, spankeyv1.ErrNoAnswer)
	before := sharedConn.next()
	assert.Equal(t, obsproto.KindKeySign, before.Kind, "until its plane opens, the organization's messages go to the shared plane")
	assert.Contains(t, string(before.Body), orgA)
	abandoned := sharedConn.next()
	assert.Equal(t, obsproto.KindKeyCancel, abandoned.Kind, "the unanswered key's cancel goes there too")
	assert.Contains(t, string(abandoned.Body), orgA)
	sharedConn.confirm(before.ID)
	sharedConn.confirm(abandoned.ID)

	p := a.connect(t, made.Credential, "q-0", true)
	full := p.fullCopy()
	assert.Equal(t, made.Plane.Metadata.UID, full.Plane)
	assert.Equal(t, obsproto.PlaneOrgs{Orgs: []string{orgA}}, orgsIn(t, full.Parts[obsproto.PartOrgs]))
	assert.Equal(t, []string{orgA}, a.moved())
	cancel := sharedConn.next()
	assert.Equal(t, obsproto.KindKeyCancel, cancel.Kind, "the shared plane cancels the gateway keys of the organization that left it")
	assert.JSONEq(t, `{"orgId":"`+orgA+`"}`, string(cancel.Body))
	assert.Equal(t, setupOwn, a.setupOf(t, shared, orgA).Plane)
	assert.Equal(t, sharedSeen, a.setupOf(t, shared, orgB))
	require.Eventually(t, func() bool { return a.planeStatus(t, orgA).Connected }, 5*time.Second, 10*time.Millisecond)
	v := a.planeStatus(t, orgA)
	assert.True(t, v.Serving)
	assert.NotNil(t, v.FirstOpenedAt)
	assert.Equal(t, []PlaneOrganization{{ID: orgA, Handle: "acme", Owner: true, JoinedAt: v.Organizations[0].JoinedAt}}, v.Organizations)
	read := a.call(a.p.getPlane, orgA, "", "").body
	assert.NotContains(t, read, made.Credential)
	var doc PlaneDocument
	require.NoError(t, json.Unmarshal([]byte(read), &doc))
	connected := doc.Metadata.CreationTimestamp
	require.NotNil(t, connected)
	assert.Equal(t, PlaneDocument{
		APIVersion: apiVersion, Kind: kindPlane,
		Metadata: &DocumentMetadata{Name: made.Plane.Metadata.UID, UID: made.Plane.Metadata.UID, CreationTimestamp: connected},
		Spec: PlaneSpec{
			Name: "plane of " + orgA[:2], OTLPEndpoint: "https://otel-" + orgA[:2] + ".example.com",
			GatewayOTLPEndpoint: "https://gateway-otel-" + orgA[:2] + ".example.com:4319", ControllerURL: "https://traces-" + orgA[:2] + ".example.com",
		},
		Status: doc.Status,
	}, doc)
	a.p.core = func() modkit.CoreAPI { return orgFailsCore{planesCore{}} }
	assert.Empty(t, a.planeStatus(t, orgA).Organizations[0].Handle, "with no handle to read the ID shows")
	assert.Contains(t, a.logs.String(), "reading the plane owner's handle failed")
	a.p.core = func() modkit.CoreAPI { return planesCore{} }

	second := a.open(t, made.Credential, "q-1")
	assert.Equal(t, []string{orgA}, a.moved(), "a plane's later connections move nothing")
	sharedConn.quiet("the organization left the shared plane once")

	gone := a.call(a.p.disconnect, orgA, "", "")
	require.Equal(t, http.StatusNoContent, gone.code, gone.body)
	assert.Equal(t, sharedSeen, a.setupOf(t, shared, orgA), "disconnecting moves the organization back at once")
	assert.Equal(t, []string{orgA, orgA}, a.moved())
	assert.Equal(t, websocket.ClosePolicyViolation, p.gone())
	assert.Equal(t, websocket.ClosePolicyViolation, second.gone())
	for _, table := range []any{&plane{}, &planeOrg{}} {
		var n int64
		require.NoError(t, db.Model(table).Count(&n).Error)
		assert.Zero(t, n)
	}
	assert.Empty(t, waiting(t, db, made.Plane.Metadata.UID), "the plane's waiting messages are removed")
	var states int64
	require.NoError(t, db.Model(&planeState{}).Where("plane_id = ?", made.Plane.Metadata.UID).Count(&states).Error)
	assert.Zero(t, states)
	status, _, _ := refusal(t, a.url, planeHeaders(made.Credential, "q-0"))
	assert.Equal(t, http.StatusUnauthorized, status, "a disconnected plane's credential is revoked")
	assert.Equal(t, http.StatusNotFound, a.call(a.p.getPlane, orgA, "", "").code)
	assert.Equal(t, made.Plane.Status.CredentialID, gone.details["revokedCredentialId"])
	assert.NotContains(t, a.logs.String(), made.Credential)
}

// TestAPlaneCredentialOpensOnlyItsOwnChannel: each credential opens its own plane's channel and gets its plane's
// messages only; a new credential stops the old one at once and closes its open channel at the next ping.
func TestAPlaneCredentialOpensOnlyItsOwnChannel(t *testing.T) {
	db := queueDB(t)
	core := &fakeCore{}
	a := planesOn(t, db, core, true)
	ctx := context.Background()
	planeA, credA := a.connectPlane(t, orgA)
	planeB, credB := a.connectPlane(t, orgB)
	connA, connB := a.connect(t, credA, "q-0", true), a.connect(t, credB, "q-0", true)
	assert.Equal(t, planeA, connA.fullCopy().Plane)
	assert.Equal(t, planeB, connB.fullCopy().Plane)
	drain(connA)
	drain(connB)

	forA, forB := uuid.NewString(), uuid.NewString()
	require.NoError(t, a.queue(ctx, planeA, outbound{ID: forA, Kind: "test.work"}))
	require.NoError(t, a.queue(ctx, planeB, outbound{ID: forB, Kind: "test.work"}))
	assert.Equal(t, forA, connA.next().ID)
	assert.Equal(t, forB, connB.next().ID)
	connA.confirm(forB)
	connA.quiet("plane A got only its own message")
	assert.Contains(t, waiting(t, db, planeB), forB, "plane A can't confirm plane B's message")

	assert.Equal(t, http.StatusNotFound, a.call(a.p.newCredential, orgC, "", "").code, "an organization with no plane")
	fresh := a.call(a.p.newCredential, orgA, "", "")
	require.Equal(t, http.StatusOK, fresh.code, fresh.body)
	assert.Equal(t, "no-store", fresh.header.Get("Cache-Control"))
	var made PlaneCredential
	require.NoError(t, json.Unmarshal([]byte(fresh.body), &made))
	assert.NotEqual(t, credA, made.Credential)
	assert.Equal(t, websocket.ClosePolicyViolation, connA.gone(), "the old credential's channel closes at the next ping")
	status, _, _ := refusal(t, a.url, planeHeaders(credA, "q-1"))
	assert.Equal(t, http.StatusUnauthorized, status, "the old credential opens nothing")
	again := a.connect(t, made.Credential, "q-0", true)
	assert.Equal(t, planeA, again.fullCopy().Plane, "the new credential opens the same plane")
	connB.quiet("plane B's channel is untouched")
	for k, v := range fresh.details {
		assert.NotContains(t, fmt.Sprint(v), made.Credential, "the audit record's %s holds the credential", k)
	}
	assert.Equal(t, made.Plane.Status.CredentialID, fresh.details["credentialId"])
	assert.NotContains(t, a.logs.String(), made.Credential)
}

// TestEachMessageGoesOnlyToThePlaneThatServesItsOrganization: with two connected planes and the shared plane, every kind
// of message about an organization reaches the plane that serves it and no other.
func TestEachMessageGoesOnlyToThePlaneThatServesItsOrganization(t *testing.T) {
	db := queueDB(t)
	core := &fakeCore{}
	a := planesOn(t, db, core, true)
	// A key request takes its key.sign back when its wait ends, so each call waits until its plane has the message.
	a.keys.wait = time.Minute
	ctx := context.Background()
	shared := a.open(t, core.newCredential(ControllerWorkload, ""), "q-shared")
	_, credA := a.connectPlane(t, orgA)
	_, credB := a.connectPlane(t, orgB)
	connA, connB := a.open(t, credA, "q-0"), a.open(t, credB, "q-0")
	assert.Equal(t, obsproto.KindPlaneOrgs, connA.next().Kind)
	assert.Equal(t, obsproto.KindPlaneOrgs, connB.next().Kind)
	cancelled := func() string {
		msg := shared.next()
		require.Equal(t, obsproto.KindKeyCancel, msg.Kind)
		var c obsproto.KeyCancel
		require.NoError(t, json.Unmarshal(msg.Body, &c))
		return c.OrgID
	}
	assert.ElementsMatch(t, []string{orgA, orgB}, []string{cancelled(), cancelled()},
		"the shared plane cancels the gateway keys of the organizations that opened their own planes")

	type received struct {
		conn  *testPlane
		kinds map[string]int
	}
	planes := map[string]received{orgA: {connA, map[string]int{}}, orgB: {connB, map[string]int{}}, orgC: {shared, map[string]int{}}}
	read := func(org string, msg obsproto.Message) {
		var named struct {
			OrgID string `json:"orgId"`
		}
		require.NoError(t, json.Unmarshal(msg.Body, &named))
		assert.Equal(t, org, named.OrgID, "a %s about another organization", msg.Kind)
		planes[org].kinds[msg.Kind]++
	}
	// unanswered runs a key call until the organization's plane gets its key.sign, then gives the call up.
	unanswered := func(org string, call func(context.Context) error) {
		callCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		done := make(chan error, 1)
		go func() { done <- call(callCtx) }()
		for {
			msg := planes[org].conn.next()
			read(org, msg)
			if msg.Kind == obsproto.KindKeySign {
				break
			}
		}
		cancel()
		assert.ErrorIs(t, <-done, spankeyv1.ErrNoAnswer)
	}

	agents := map[string]string{orgA: "bot", orgB: "other", orgC: "bot3"}
	agentIDs := map[string]string{orgA: agent1, orgB: agent2, orgC: agent3}
	for _, org := range []string{orgA, orgB, orgC} {
		unanswered(org, func(ctx context.Context) error {
			_, err := a.keys.AgentKey(ctx, spankeyv1.AgentKeyRequest{OrgID: org, Project: "shop", Agent: agents[org]})
			return err
		})
		unanswered(org, func(ctx context.Context) error {
			_, err := a.keys.GatewayKey(ctx, spankeyv1.GatewayKeyRequest{OrgID: org, GatewayID: gateway1})
			return err
		})
		require.NoError(t, a.keys.CancelGatewayKeys(ctx, nil, spankeyv1.GatewayKeyCancel{OrgID: org, GatewayID: gateway1}))
		deleted, err := json.Marshal(map[string]string{"id": agentIDs[org], "orgId": org})
		require.NoError(t, err)
		require.NoError(t, deletes{db: a.db, copy: settingsCopy{db: a.db, hub: a.hub}, log: a.log}.agentDeleted(ctx, modkit.Event{ID: uuid.NewString(), OrgID: org, Data: deleted}))
	}

	want := map[string]int{obsproto.KindKeySign: 2, obsproto.KindKeyCancel: 2, obsproto.KindAgentDeleted: 1}
	for _, org := range []string{orgA, orgB, orgC} {
		p := planes[org]
		for sum(p.kinds) < sum(want) {
			read(org, p.conn.next())
		}
		p.conn.quiet("a message beyond the ones about its organization")
		assert.Equal(t, want, p.kinds,
			"the plane of %s gets an agent key, a gateway key, the abandoned gateway key's cancel, a cancel and a delete", org)
	}
}

// sum is the number of messages kinds counts.
func sum(kinds map[string]int) int {
	n := 0
	for _, v := range kinds {
		n += v
	}
	return n
}

// TestJoinCodes: a join code works once, for an hour, after the plane opened, and not for the plane's own organization
// or one that runs a plane; the plane is told its new organization list.
func TestJoinCodes(t *testing.T) {
	db := queueDB(t)
	core := &fakeCore{}
	a := planesOn(t, db, core, true)
	planeA, credA := a.connectPlane(t, orgA)
	assert.Equal(t, http.StatusConflict, a.call(a.p.makeJoinCode, orgA, "", "").code, "no join code before the plane opens")
	conn := a.open(t, credA, "q-0")
	drain(conn)

	made := a.call(a.p.makeJoinCode, orgA, "", "")
	require.Equal(t, http.StatusCreated, made.code, made.body)
	assert.Equal(t, "no-store", made.header.Get("Cache-Control"))
	var code JoinCode
	require.NoError(t, json.Unmarshal([]byte(made.body), &code))
	assert.True(t, strings.HasPrefix(code.Code, joinCodePrefix))
	assert.WithinDuration(t, time.Now().Add(time.Hour), code.ExpiresAt, time.Minute)
	assert.Equal(t, map[string]any{"expiresIn": int64(3600)}, made.details, "the audit record holds no code")
	var kept plane
	require.NoError(t, db.Where("id = ?", planeA).Take(&kept).Error)
	require.NotNil(t, kept.JoinCodeHash)
	assert.Equal(t, hashJoinCode(code.Code), *kept.JoinCodeHash)
	assert.NotContains(t, *kept.JoinCodeHash, code.Code)

	join := func(org, c string) answer { return a.call(a.p.join, org, `{"code":"`+c+`"}`, "") }
	assert.Equal(t, http.StatusConflict, join(orgA, code.Code).code, "the plane's own organization")
	_, _ = a.connectPlane(t, orgC)
	assert.Equal(t, http.StatusConflict, join(orgC, code.Code).code, "an organization that connected a plane")
	assert.Equal(t, http.StatusBadRequest, a.call(a.p.join, orgB, `{"code":"`+code.Code+`","extra":1}`, "").code)
	assert.Equal(t, http.StatusBadRequest, join(orgB, "not-a-code").code)

	joined := join(orgB, code.Code)
	require.Equal(t, http.StatusOK, joined.code, joined.body)
	assert.Equal(t, map[string]any{"ownerOrgId": orgA}, joined.details)
	var doc PlaneDocument
	require.NoError(t, json.Unmarshal([]byte(joined.body), &doc))
	v := doc.Status
	assert.True(t, v.Serving)
	assert.False(t, v.Owner)
	assert.Empty(t, v.CredentialID, "a member doesn't see the credential's ID")
	assert.Empty(t, v.Organizations, "a member doesn't see the other organizations")
	assert.Equal(t, planeA, a.planeOfOrg(t, orgB))
	assert.Equal(t, []string{orgA, orgB}, a.moved())
	orgs := conn.next()
	assert.Equal(t, obsproto.KindPlaneOrgs, orgs.Kind)
	assert.Equal(t, obsproto.PlaneOrgs{Orgs: []string{orgA, orgB}}, orgsIn(t, orgs.Body))

	assert.Equal(t, http.StatusConflict, a.call(a.p.connect, orgB, connectBodyOf(orgB), "").code,
		"an organization on another organization's plane")
	assert.Equal(t, http.StatusBadRequest, join(orgD, code.Code).code, "a used code")
	expired := a.joinCode(t, orgA)
	require.NoError(t, db.Model(&plane{}).Where("id = ?", planeA).Update("join_code_expires_at", dbx.Now().Add(-time.Second)).Error)
	assert.Equal(t, http.StatusBadRequest, join(orgD, expired).code, "a code older than an hour")
	replaced := a.joinCode(t, orgA)
	assert.Equal(t, http.StatusOK, join(orgD, a.joinCode(t, orgA)).code)
	assert.Equal(t, http.StatusBadRequest, join(orgC, replaced).code, "a new code replaces the last")

	owner := a.planeStatus(t, orgA)
	require.Len(t, owner.Organizations, 3)
	assert.Equal(t, []string{orgA, orgB, orgD}, []string{owner.Organizations[0].ID, owner.Organizations[1].ID, owner.Organizations[2].ID})
	assert.Equal(t, "acme", owner.Organizations[0].Handle, "the owner shows its handle too")
	assert.Equal(t, "globex", owner.Organizations[1].Handle)
	assert.Equal(t, "admin-0a", owner.ConnectedBy)
	assert.Empty(t, a.planeStatus(t, orgB).ConnectedBy, "a member doesn't see who connected the plane")
	assert.NotContains(t, a.logs.String(), code.Code)
	assert.NotContains(t, a.call(a.p.getPlane, orgA, "", "").body, code.Code, "the plane document holds no join code")
}

// TestOwnerCantDisconnectWhileOthersAreOn: the owner removes the other organizations first, only the owner may, and a
// member leaves on its own; each goes back to the shared plane at once.
func TestOwnerCantDisconnectWhileOthersAreOn(t *testing.T) {
	db := queueDB(t)
	core := &fakeCore{}
	a := planesOn(t, db, core, true)
	planeA, credA := a.connectPlane(t, orgA)
	drain(a.open(t, credA, "q-0"))
	require.Equal(t, http.StatusOK, a.call(a.p.join, orgB, `{"code":"`+a.joinCode(t, orgA)+`"}`, "").code)

	assert.Equal(t, http.StatusConflict, a.call(a.p.disconnect, orgA, "", "").code)
	assert.Equal(t, planeA, a.planeOfOrg(t, orgB))
	assert.Equal(t, http.StatusConflict, a.call(a.p.removeOrg, orgA, "", orgA).code, "the owner's own organization")
	assert.Equal(t, http.StatusNotFound, a.call(a.p.removeOrg, orgA, "", orgD).code)
	assert.Equal(t, http.StatusNotFound, a.call(a.p.removeOrg, orgA, "", "acme").code)
	for name, h := range map[string]http.HandlerFunc{"remove": a.p.removeOrg, "join code": a.p.makeJoinCode, "credential": a.p.newCredential} {
		assert.Equal(t, http.StatusForbidden, a.call(h, orgB, "", orgA).code, "a member may not %s", name)
	}

	removed := a.call(a.p.removeOrg, orgA, "", orgB)
	require.Equal(t, http.StatusNoContent, removed.code, removed.body)
	assert.Equal(t, map[string]any{"removedOrgId": orgB}, removed.details)
	assert.Equal(t, obsproto.SharedPlane, a.planeOfOrg(t, orgB))

	require.Equal(t, http.StatusOK, a.call(a.p.join, orgB, `{"code":"`+a.joinCode(t, orgA)+`"}`, "").code)
	left := a.call(a.p.disconnect, orgB, "", "")
	require.Equal(t, http.StatusNoContent, left.code, left.body)
	assert.Equal(t, map[string]any{"left": true}, left.details)
	assert.Equal(t, obsproto.SharedPlane, a.planeOfOrg(t, orgB))
	assert.Equal(t, http.StatusNotFound, a.call(a.p.disconnect, orgB, "", "").code)

	require.Equal(t, http.StatusNoContent, a.call(a.p.disconnect, orgA, "", "").code)
	assert.Equal(t, []string{orgA, orgB, orgB, orgB, orgB, orgA}, a.moved())
}

// TestConnectChecksItsBody: a plane needs a name and three well-formed addresses, and an error never echoes an address.
func TestConnectChecksItsBody(t *testing.T) {
	db := queueDB(t)
	a := planesOn(t, db, &fakeCore{}, true)
	good := map[string]string{
		"name": "Acme", "otlpEndpoint": "https://otel.example.com", "gatewayOtlpEndpoint": "https://gw.example.com:4319",
		"controllerUrl": "https://traces.example.com",
	}
	for field, bad := range map[string]string{
		"name":                "",
		"otlpEndpoint":        "https://user:s3cret@otel.example.com",
		"gatewayOtlpEndpoint": "https://gw.example.com:4319/v1?token=s3cret",
		"controllerUrl":       "http://traces.example.com/s3cret",
		"extra":               "s3cret",
	} {
		spec := map[string]string{}
		for k, v := range good {
			spec[k] = v
		}
		spec[field] = bad
		raw, err := json.Marshal(spec)
		require.NoError(t, err)
		got := a.call(a.p.connect, orgA, planeDoc(string(raw)), "")
		assert.Equal(t, http.StatusBadRequest, got.code, field)
		assert.NotContains(t, got.body, "s3cret", field)
	}
	raw, err := json.Marshal(good)
	require.NoError(t, err)
	for name, body := range map[string]string{
		"another kind":       fmt.Sprintf(`{"apiVersion":%q,"kind":"Monitor","spec":%s}`, apiVersion, raw),
		"another apiVersion": fmt.Sprintf(`{"apiVersion":"v2","kind":%q,"spec":%s}`, kindPlane, raw),
		"a flat body":        string(raw),
	} {
		got := a.call(a.p.connect, orgA, body, "")
		assert.Equal(t, http.StatusBadRequest, got.code, name)
		assert.Contains(t, got.body, `"code":"BAD_REQUEST"`, name)
	}
	assert.Empty(t, a.host.issued, "no credential is made for a refused body")
	var n int64
	require.NoError(t, db.Model(&plane{}).Count(&n).Error)
	assert.Zero(t, n)
}

// TestAStuckPlaneHoldsUpOnlyItself: a plane that stops reading doesn't delay another plane's messages.
func TestAStuckPlaneHoldsUpOnlyItself(t *testing.T) {
	db := queueDB(t)
	core := &fakeCore{}
	a := planesOn(t, db, core, true)
	ctx := context.Background()
	planeA, credA := addPlane(t, db, core, orgA)
	planeB, credB := addPlane(t, db, core, orgB)
	stuck, resp, err := dial(a.url, planeHeaders(credA, "q-0"))
	require.NoError(t, err)
	_ = resp.Body.Close()
	t.Cleanup(func() { _ = stuck.Close() })
	connB := a.open(t, credB, "q-0")
	drain(connB)

	big := strings.Repeat("x", 256<<10)
	for range 100 {
		require.NoError(t, a.queue(ctx, planeA, outbound{ID: uuid.NewString(), Kind: "test.big", Body: big}))
	}
	require.Eventually(t, func() bool {
		a.hub.mu.Lock()
		defer a.hub.mu.Unlock()
		p := a.planes[planeA]
		return p != nil && p.next != nil
	}, 5*time.Second, 10*time.Millisecond, "plane A's sender started")
	time.Sleep(200 * time.Millisecond)

	quick := uuid.NewString()
	start := time.Now()
	require.NoError(t, a.queue(ctx, planeB, outbound{ID: quick, Kind: "test.work"}))
	assert.Equal(t, quick, connB.next().ID)
	assert.Less(t, time.Since(start), 2*time.Second, "plane B waited for plane A")

	// Reading plane A's channel now lets its sender finish, so the test ends quickly.
	go func() {
		for {
			if _, _, err := stuck.ReadMessage(); err != nil {
				return
			}
		}
	}()
}

// TestAConnectedPlanesReportStaysOnItsRow: a connected plane's health report is kept on its row, apart from the shared
// plane's reports and its channel line.
func TestAConnectedPlanesReportStaysOnItsRow(t *testing.T) {
	db := queueDB(t)
	core := &fakeCore{}
	a := planesOn(t, db, core, true)
	planeA, credA := a.connectPlane(t, orgA)
	connA := a.open(t, credA, "q-0")
	reachable := true
	body, err := json.Marshal(obsproto.Report{Store: "clickhouse", StoreReachable: &reachable})
	require.NoError(t, err)
	id := uuid.NewString()
	connA.send(obsproto.Message{ID: id, Kind: obsproto.KindHealthReport, Body: body})
	for {
		if msg := connA.next(); msg.Kind == obsproto.KindConfirm && msg.ID == id {
			break
		}
	}

	v := a.planeStatus(t, orgA)
	require.NotNil(t, v.Report)
	assert.Equal(t, "clickhouse", v.Report.Store)
	assert.Equal(t, &reachable, v.Report.StoreReachable)
	var shared int64
	require.NoError(t, db.Model(&healthReport{}).Count(&shared).Error)
	assert.Zero(t, shared, "the shared plane's reports hold no connected plane's")
	assert.Equal(t, noReport, reports{db: a.db, log: a.log}.health(context.Background(), time.Now())["report"])
	assert.True(t, strings.HasPrefix(channelHealth(context.Background(), db, time.Now()), channelNotConnected),
		"the channel line is the shared plane's, which is not connected")
	assert.NotEqual(t, planeA, obsproto.SharedPlane)
}

// TestAMoveLocksBothPlanesInIDOrder: a join from the shared plane locks the connected plane's row first, as a leave
// does, so the two can't deadlock.
func TestAMoveLocksBothPlanesInIDOrder(t *testing.T) {
	db := queueDB(t)
	a := planesOn(t, db, &fakeCore{}, true)
	planeA, _ := a.connectPlane(t, orgA)
	var mu sync.Mutex
	var locked []string
	require.NoError(t, db.Callback().Update().After("gorm:update").Register("test:plane-locks", func(d *gorm.DB) {
		if d.Statement.Table == (planeState{}).TableName() && len(d.Statement.Vars) > 0 {
			mu.Lock()
			locked = append(locked, fmt.Sprint(d.Statement.Vars[len(d.Statement.Vars)-1]))
			mu.Unlock()
		}
	}))
	require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
		return a.move(context.Background(), tx, orgB, "", planeA)
	}))
	mu.Lock()
	defer mu.Unlock()
	var order []string
	for _, p := range locked {
		if !slices.Contains(order, p) {
			order = append(order, p)
		}
	}
	assert.Equal(t, []string{planeA, obsproto.SharedPlane}, order)
}

// TestAFailedMoveLeavesTheOrganizationWhereItWas: a move whose news can't be recorded is undone with its transaction.
func TestAFailedMoveLeavesTheOrganizationWhereItWas(t *testing.T) {
	db := queueDB(t)
	core := &fakeCore{}
	a := planesOn(t, db, core, true)
	planeA, credA := a.connectPlane(t, orgA)
	a.mu.Lock()
	a.failMoves = true
	a.mu.Unlock()
	status, _, _ := refusal(t, a.url, planeHeaders(credA, "q-0"))
	assert.Equal(t, http.StatusServiceUnavailable, status)
	assert.Equal(t, obsproto.SharedPlane, a.planeOfOrg(t, orgA))
	var row plane
	require.NoError(t, db.Where("id = ?", planeA).Take(&row).Error)
	assert.Nil(t, row.FirstOpenedAt, "the first open is recorded with the move or not at all")
	assert.Empty(t, waiting(t, db, obsproto.SharedPlane))
}

// sqlRecorder keeps the SQL a session runs, in order.
type sqlRecorder struct {
	logger.Interface
	mu  sync.Mutex
	sql []string
}

func (r *sqlRecorder) Trace(ctx context.Context, begin time.Time, fc func() (string, int64), err error) {
	statement, _ := fc()
	r.mu.Lock()
	r.sql = append(r.sql, statement)
	r.mu.Unlock()
}

// first is the index of the first statement that starts with verb and names table, or -1.
func (r *sqlRecorder) first(verb, table string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.IndexFunc(r.sql, func(q string) bool {
		return strings.HasPrefix(strings.ToUpper(strings.TrimSpace(q)), verb) && strings.Contains(q, table)
	})
}

// TestAPlanesOrganizationsAreReadUnderItsLock: the plane's row lock is taken before its list of organizations is read,
// so of two moves at once the later message holds the later committed list.
func TestAPlanesOrganizationsAreReadUnderItsLock(t *testing.T) {
	db := queueDB(t)
	core := &fakeCore{}
	h := newHub(func() *gorm.DB { return db }, slog.New(slog.DiscardHandler), nil)
	planeID, _ := addPlane(t, db, core, orgA)
	require.NoError(t, db.Create(&planeOrg{OrgID: orgA, PlaneID: planeID, JoinedAt: dbx.Now()}).Error)

	rec := &sqlRecorder{Interface: logger.Discard}
	require.NoError(t, db.Session(&gorm.Session{Logger: rec}).Transaction(func(tx *gorm.DB) error {
		return h.tellOrgs(context.Background(), tx, planeID)
	}))
	lock, read := rec.first("UPDATE", (planeState{}).TableName()), rec.first("SELECT", (planeOrg{}).TableName())
	require.NotEqual(t, -1, lock, "the plane's row is locked")
	require.NotEqual(t, -1, read, "the list is read")
	assert.Less(t, lock, read, "the lock comes before the read")
	msgs := waiting(t, db, planeID)
	require.Len(t, msgs, 1)
	var row planeMessage
	require.NoError(t, db.Where("id = ?", msgs[0]).Take(&row).Error)
	assert.Equal(t, obsproto.KindPlaneOrgs, row.Kind)
	assert.Equal(t, obsproto.PlaneOrgs{Orgs: []string{orgA}}, orgsIn(t, json.RawMessage(row.Body)))
}

// TestAPlaneHasAtMostConnsPerPlaneConnectionsToACopy: a plane's next connection past the cap is refused before the
// upgrade, with no credential logged; a reconnect of an open instance and another plane still get in.
func TestAPlaneHasAtMostConnsPerPlaneConnectionsToACopy(t *testing.T) {
	db := queueDB(t)
	core := &fakeCore{}
	a := planesOn(t, db, core, true)
	shared := core.newCredential(ControllerWorkload, "")
	// given back: no connection is still holding a place while it opens.
	givenBack := func() bool {
		a.hub.mu.Lock()
		defer a.hub.mu.Unlock()
		return len(a.opening) == 0
	}
	for i := range connsPerPlane {
		a.open(t, shared, fmt.Sprintf("q-%d", i))
	}
	require.Eventually(t, func() bool { return a.connected() == connsPerPlane && givenBack() }, 5*time.Second, 10*time.Millisecond)

	status, code, _ := refusal(t, a.url, planeHeaders(shared, "q-extra"))
	assert.Equal(t, http.StatusTooManyRequests, status)
	assert.Equal(t, "too_many_connections", code)
	assert.Equal(t, connsPerPlane, a.connected())
	assert.Contains(t, a.logs.String(), "as many open connections as it may")
	assert.NotContains(t, a.logs.String(), shared)

	a.open(t, shared, "q-0")
	require.Eventually(t, func() bool { return a.connected() == connsPerPlane && givenBack() }, 5*time.Second, 10*time.Millisecond, "a reconnect replaces its old connection")
	_, credential := addPlane(t, db, core, orgA)
	a.open(t, credential, "q-0")
	require.Eventually(t, func() bool { return a.connected() == connsPerPlane+1 }, 5*time.Second, 10*time.Millisecond, "another plane has its own cap")
	require.Eventually(t, givenBack, 5*time.Second, 10*time.Millisecond, "every place reserved was given back")
}

// TestASettingChangedWhileItsOrganizationMovesReachesTheNewPlane: a move that commits while a change waits for the old
// plane's lock, simulated here inside the change's transaction, also gets the change queued for the new plane.
func TestASettingChangedWhileItsOrganizationMovesReachesTheNewPlane(t *testing.T) {
	db := queueDB(t)
	a := planesOn(t, db, &fakeCore{}, true)
	planeID, _ := a.connectPlane(t, orgA)
	org, _ := orgKey(orgA)
	moved := false
	require.NoError(t, db.Callback().Update().Before("gorm:update").Register("test:move-meanwhile", func(tx *gorm.DB) {
		if moved || tx.Statement.Table != "mod_observability_plane_states" {
			return
		}
		moved = true
		row := planeOrg{OrgID: org, PlaneID: planeID, JoinedAt: dbx.Now()}
		require.NoError(t, tx.Session(&gorm.Session{NewDB: true}).Create(&row).Error)
	}))

	monitor := uuid.NewString()
	require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
		return settingsCopy{db: a.db, hub: a.hub}.changed(context.Background(), tx, orgA, obsproto.SettingMonitor, monitor)
	}))
	require.True(t, moved)
	var planes []string
	require.NoError(t, db.Model(&planeMessage{}).Where("kind = ?", obsproto.KindSettingChanged).Order("plane_id").Pluck("plane_id", &planes).Error)
	assert.ElementsMatch(t, []string{obsproto.SharedPlane, planeID}, planes)
}

// TestACopyOfAPlaneThatConnectsLaterGetsItsNewestOrganizations: a list one copy of the plane confirmed still reaches a
// copy that connects afterwards, through another acp copy.
func TestACopyOfAPlaneThatConnectsLaterGetsItsNewestOrganizations(t *testing.T) {
	db := queueDB(t)
	core := &fakeCore{}
	a := planesOn(t, db, core, true)
	_, credential := a.connectPlane(t, orgA)
	first := a.open(t, credential, "q-0")
	drain(first)

	code := a.joinCode(t, orgA)
	got := a.call(a.p.join, orgB, `{"code":"`+code+`"}`, "")
	require.Equal(t, http.StatusOK, got.code, got.body)
	confirmed := 0
	for _, msg := range drain(first) {
		if msg.Kind == obsproto.KindPlaneOrgs {
			first.confirm(msg.ID)
			confirmed++
		}
	}
	require.Equal(t, 1, confirmed)
	drain(first)

	second := planesOn(t, db, core, true).open(t, credential, "q-1")
	var lists []obsproto.PlaneOrgs
	for _, msg := range drain(second) {
		if msg.Kind == obsproto.KindPlaneOrgs {
			lists = append(lists, orgsIn(t, msg.Body))
		}
	}
	assert.Equal(t, []obsproto.PlaneOrgs{{Orgs: []string{orgA, orgB}}}, lists)
}

// TestEveryConnectionOfAPlaneGetsItsOrganizations: each copy of a plane keeps its own list, so a join reaches every
// connection of the plane, while other messages go to its newest only.
func TestEveryConnectionOfAPlaneGetsItsOrganizations(t *testing.T) {
	db := queueDB(t)
	core := &fakeCore{}
	a := planesOn(t, db, core, true)
	_, credential := a.connectPlane(t, orgA)
	older := a.open(t, credential, "q-0")
	newer := a.open(t, credential, "q-1")
	drain(older)
	drain(newer)

	code := a.joinCode(t, orgA)
	got := a.call(a.p.join, orgB, `{"code":"`+code+`"}`, "")
	require.Equal(t, http.StatusOK, got.code, got.body)
	for name, conn := range map[string]*testPlane{"older": older, "newer": newer} {
		var lists []obsproto.PlaneOrgs
		for _, msg := range drain(conn) {
			if msg.Kind == obsproto.KindPlaneOrgs {
				lists = append(lists, orgsIn(t, msg.Body))
			}
		}
		assert.Equal(t, []obsproto.PlaneOrgs{{Orgs: []string{orgA, orgB}}}, lists, "the %s connection's lists", name)
	}

	_, err := a.keys.GatewayKey(context.Background(), spankeyv1.GatewayKeyRequest{OrgID: orgB, GatewayID: gateway1})
	assert.ErrorIs(t, err, spankeyv1.ErrNoAnswer)
	assert.Equal(t, obsproto.KindKeySign, newer.next().Kind)
	older.quiet("a key request goes to the newest connection only")
}

// TestPlaneRoutesRefuseACallerThatNamesNoOrganization: every plane route answers 400 without an organization.
func TestPlaneRoutesRefuseACallerThatNamesNoOrganization(t *testing.T) {
	a := planesOn(t, queueDB(t), &fakeCore{}, true)
	for name, call := range map[string]func() answer{
		"get":        func() answer { return a.call(a.p.getPlane, "no-org", "", "") },
		"connect":    func() answer { return a.call(a.p.connect, "no-org", connectBodyOf(orgA), "") },
		"credential": func() answer { return a.call(a.p.newCredential, "no-org", "", "") },
		"join code":  func() answer { return a.call(a.p.makeJoinCode, "no-org", "", "") },
		"join":       func() answer { return a.call(a.p.join, "no-org", `{"code":"`+joinCodePrefix+`x"}`, "") },
		"remove":     func() answer { return a.call(a.p.removeOrg, "no-org", "", orgB) },
		"disconnect": func() answer { return a.call(a.p.disconnect, "no-org", "", "") },
	} {
		got := call()
		assert.Equal(t, http.StatusBadRequest, got.code, name)
		assert.Contains(t, got.body, "the caller names no organization", name)
	}
}

// TestConnectRefusesAMissingOrOverlongAddress: each address is required and at most maxAddress long.
func TestConnectRefusesAMissingOrOverlongAddress(t *testing.T) {
	a := planesOn(t, queueDB(t), &fakeCore{}, true)
	body := func(otlp string) string {
		return planeDoc(fmt.Sprintf(`{"name":"plane","otlpEndpoint":%q,"gatewayOtlpEndpoint":"https://gw.example.com:4319","controllerUrl":"https://traces.example.com"}`, otlp))
	}
	got := a.call(a.p.connect, orgA, body(""), "")
	assert.Equal(t, http.StatusBadRequest, got.code)
	assert.Contains(t, got.body, "otlpEndpoint is required")
	got = a.call(a.p.connect, orgA, body("https://"+strings.Repeat("a", maxAddress)+".example.com"), "")
	assert.Equal(t, http.StatusBadRequest, got.code)
	assert.Contains(t, got.body, fmt.Sprintf("otlpEndpoint is longer than %d characters", maxAddress))
}

// TestJoiningThePlaneTheOrganizationIsOnIsRefused: a second join of the same plane answers 409.
func TestJoiningThePlaneTheOrganizationIsOnIsRefused(t *testing.T) {
	a := planesOn(t, queueDB(t), &fakeCore{}, true)
	_, credential := a.connectPlane(t, orgA)
	drain(a.open(t, credential, "q-0"))
	got := a.call(a.p.join, orgB, `{"code":"`+a.joinCode(t, orgA)+`"}`, "")
	require.Equal(t, http.StatusOK, got.code, got.body)
	got = a.call(a.p.join, orgB, `{"code":"`+a.joinCode(t, orgA)+`"}`, "")
	assert.Equal(t, http.StatusConflict, got.code)
	assert.Contains(t, got.body, "the organization is on this plane already")
}

// TestThePlaneViewShowsItsLastReport: a plane with no live connection shows when it last reported, and the report.
func TestThePlaneViewShowsItsLastReport(t *testing.T) {
	db := queueDB(t)
	a := planesOn(t, db, &fakeCore{}, true)
	planeID, _ := a.connectPlane(t, orgA)
	reported, newest := time.Now().Add(-time.Minute).UTC().Truncate(time.Second), time.Now().Add(-2*time.Minute).UTC().Truncate(time.Second)
	require.NoError(t, db.Model(&plane{}).Where("id = ?", planeID).Updates(map[string]any{
		"store": "clickhouse", "store_reachable": false, "reported_at": reported, "newest_span": newest, "report_error": "the store didn't answer",
	}).Error)
	v := a.planeStatus(t, orgA)
	require.NotNil(t, v.LastSeenAt)
	assert.True(t, v.LastSeenAt.Equal(reported))
	assert.False(t, v.Connected)
	require.NotNil(t, v.Report)
	require.NotNil(t, v.Report.NewestSpan)
	assert.True(t, v.Report.NewestSpan.Equal(newest))
	assert.Equal(t, "the store didn't answer", v.Report.Error)
}
