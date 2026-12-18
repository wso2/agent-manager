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

// Package controllers serves Shadow AI Discovery's routes, under /api/v2/shadow-ai-discovery. It is main's
// controllers/shadow_agent_controller.go, ported to the module: the organization is the caller's (modkit.OrgID), and
// the types are the API spec's (pkg/apiv1).
package controllers

// These are main's controller tests (controllers/shadow_agent_controller_unit_test.go) for the routes the module
// has; the source code scan routes' tests come with those routes.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/shadowaidiscovery/models"
	"github.com/wso2/agent-manager/agent-manager-service/modules/shadowaidiscovery/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/modules/shadowaidiscovery/services"
	sa "github.com/wso2/agent-manager/agent-manager-service/modules/shadowaidiscovery/shadowagents"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
)

// cancelScanService answers CancelScan only.
type cancelScanService struct {
	services.ShadowAgentService
	err    error
	orgID  string
	called bool
}

func (s *cancelScanService) CancelScan(_ context.Context, orgID string, scanID uuid.UUID) (*models.ShadowScan, error) {
	s.orgID, s.called = orgID, true
	if s.err != nil {
		return nil, s.err
	}
	return &models.ShadowScan{ID: scanID, OrgID: orgID, Status: models.ShadowScanFailed, Results: []models.ShadowScanConnectionResult{
		{ConnectionID: uuid.NewString(), Outcome: "failed", Message: models.ShadowScanCancelledMessage},
	}}, nil
}

func orgScanRequest(path, scanID, body string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/shadow-ai-discovery/scans/"+scanID+path, strings.NewReader(body))
	r.SetPathValue(PathParamShadowScanID, scanID)
	return r.WithContext(modkit.WithOrgID(r.Context(), "ou-acme"))
}

// newTestController is the controller with an organization that exists.
func newTestController(svc services.ShadowAgentService) ShadowAgentController {
	return NewShadowAgentController(svc, func(*http.Request, string) error { return nil },
		slog.New(slog.NewTextHandler(io.Discard, nil)))
}

type deadlineRecorder struct {
	*httptest.ResponseRecorder
	read, write time.Time
}

func (d *deadlineRecorder) SetReadDeadline(t time.Time) error {
	d.read = t
	return nil
}

func (d *deadlineRecorder) SetWriteDeadline(t time.Time) error {
	d.write = t
	return nil
}

// A source code scan results upload and an inventory upload
// get the longer read and write deadlines before the body is read, so the
// sender does not time out on a save that later commits.
// An inventory upload gets the longer read and write deadlines before the
// body is read, so the sender does not time out on a save that later
// commits. A server whose own timeouts are longer keeps its own.
func TestShadowUploads_ExtendDeadlines(t *testing.T) {
	cases := map[string]struct{ server, wantRead, wantWrite time.Duration }{
		"server defaults": {0, shadowUploadReadTimeout, shadowUploadWriteTimeout},
		"longer":          {time.Hour, time.Hour, time.Hour},
		"shorter":         {time.Second, shadowUploadReadTimeout, shadowUploadWriteTimeout},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			inventory, inventoryType := multipartBody(t, map[string][]byte{"file": []byte("id,name\na,A\n")}, "agents.csv")
			id := uuid.NewString()
			r := httptest.NewRequest(http.MethodPost, "/shadow-ai-discovery/connections/"+id+"/inventory", inventory)
			r.Header.Set("Content-Type", inventoryType)
			r.SetPathValue(PathParamShadowConnectionID, id)
			ctx := modkit.WithOrgID(r.Context(), "ou-acme")
			if tc.server > 0 {
				ctx = context.WithValue(ctx, http.ServerContextKey, &http.Server{ReadTimeout: tc.server, WriteTimeout: tc.server})
			}
			r = r.WithContext(ctx)
			w := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
			before := time.Now()
			newTestController(&inventoryService{}).UploadInventory(w, r)
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			assert.WithinRange(t, w.read, before.Add(tc.wantRead), time.Now().Add(tc.wantRead))
			assert.WithinRange(t, w.write, before.Add(tc.wantWrite), time.Now().Add(tc.wantWrite))
		})
	}
}

func TestShadowCancelScan(t *testing.T) {
	cancel := func(svc services.ShadowAgentService, scanID string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		newTestController(svc).CancelScan(w, orgScanRequest("/cancel", scanID, ""))
		return w
	}
	svc := &cancelScanService{}
	id := uuid.NewString()
	w := cancel(svc, id)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, "ou-acme", svc.orgID)
	var resp apiv1.ShadowScanResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, id, resp.Id)
	assert.Equal(t, models.ShadowScanFailed, resp.Status)
	require.Len(t, resp.Results, 1)
	assert.Equal(t, models.ShadowScanCancelledMessage, resp.Results[0].GetMessage())

	assert.Equal(t, http.StatusConflict,
		cancel(&cancelScanService{err: fmt.Errorf("%w: its results were already uploaded", models.ErrShadowScanNotPending)}, id).Code)
	assert.Equal(t, http.StatusConflict,
		cancel(&cancelScanService{err: fmt.Errorf("%w: succeeded", models.ErrShadowScanFinished)}, id).Code)
	assert.Equal(t, http.StatusNotFound, cancel(&cancelScanService{err: models.ErrShadowScanNotFound}, id).Code)
	notCalled := &cancelScanService{}
	assert.Equal(t, http.StatusNotFound, cancel(notCalled, "nope").Code)
	assert.False(t, notCalled.called)
}

// scanReadService answers GetScan and ListScans with one source code scan,
// and records the page ListScans was asked for.
type scanReadService struct {
	services.ShadowAgentService
	scan          models.ShadowScan
	total         int
	listCalled    bool
	limit, offset int
}

func (s *scanReadService) GetScan(context.Context, string, uuid.UUID) (*models.ShadowScan, error) {
	sc := s.scan
	return &sc, nil
}

func (s *scanReadService) ListScans(_ context.Context, _ string, limit, offset int) ([]models.ShadowScan, int, error) {
	s.listCalled, s.limit, s.offset = true, limit, offset
	return []models.ShadowScan{s.scan}, s.total, nil
}

// A running scan shows each connection's progress, with when it started and
// ended.
func TestShadowScanShowsProgress(t *testing.T) {
	started := time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)
	finished := started.Add(time.Minute)
	svc := &scanReadService{scan: models.ShadowScan{
		ID: uuid.New(), Status: models.ShadowScanRunning, ConnectionIDs: []string{"a", "b", "c"},
		Results: []models.ShadowScanConnectionResult{
			{
				ConnectionID: "a", ConnectionName: "A", Provider: "openai", Outcome: "ok", FindingsCount: 1,
				Calls: []models.ShadowScanCallResult{{Call: "GET /v1/agents", Outcome: "ok", Items: 1}}, StartedAt: &started, FinishedAt: &finished,
			},
			{
				ConnectionID: "b", ConnectionName: "B", Provider: "anthropic", Outcome: models.ShadowConnectionRunning,
				Calls: []models.ShadowScanCallResult{{Call: "GET /v1/agents", Outcome: "ok"}}, StartedAt: &started,
			},
			{ConnectionID: "c", Outcome: models.ShadowConnectionQueued, Calls: []models.ShadowScanCallResult{}},
		},
	}}
	r := httptest.NewRequest(http.MethodGet, "/shadow-ai-discovery/scans/"+svc.scan.ID.String(), nil)
	r.SetPathValue(PathParamShadowScanID, svc.scan.ID.String())
	w := httptest.NewRecorder()
	newTestController(svc).GetScan(w, r)
	require.Equal(t, http.StatusOK, w.Code)
	resp := decodeJSON[apiv1.ShadowScanResponse](t, w.Body.Bytes())
	require.Len(t, resp.Results, 3)
	assert.Equal(t, started, resp.Results[0].GetStartedAt())
	assert.Equal(t, finished, resp.Results[0].GetFinishedAt())
	assert.Equal(t, models.ShadowConnectionRunning, resp.Results[1].Outcome)
	assert.Len(t, resp.Results[1].Calls, 1)
	assert.Nil(t, resp.Results[1].FinishedAt)
	assert.Equal(t, models.ShadowConnectionQueued, resp.Results[2].Outcome)
	assert.Nil(t, resp.Results[2].StartedAt)
}

// Only the scan detail carries the repository lists, which can run to
// thousands of names.
func TestShadowScanRepositoriesOnlyInTheDetail(t *testing.T) {
	svc := &scanReadService{scan: models.ShadowScan{
		ID: uuid.New(), Status: models.ShadowScanPartial, ConnectionIDs: []string{"c"},
		Results: []models.ShadowScanConnectionResult{{
			ConnectionID: "c", Outcome: "partial", Calls: []models.ShadowScanCallResult{},
			ScannedRepositories: []string{"a"},
			FailedRepositories:  []models.ShadowScanFailedRepository{{Name: "b", Message: "clone failed"}},
		}},
	}}
	ctrl := newTestController(svc)

	r := httptest.NewRequest(http.MethodGet, "/shadow-ai-discovery/scans/"+svc.scan.ID.String(), nil)
	r.SetPathValue(PathParamShadowScanID, svc.scan.ID.String())
	w := httptest.NewRecorder()
	ctrl.GetScan(w, r)
	require.Equal(t, http.StatusOK, w.Code)
	detail := decodeJSON[apiv1.ShadowScanResponse](t, w.Body.Bytes())
	require.Len(t, detail.Results, 1)
	assert.Equal(t, []string{"a"}, detail.Results[0].ScannedRepositories)
	assert.Equal(t, []apiv1.ShadowScanFailedRepository{{Name: "b", Message: "clone failed"}}, detail.Results[0].FailedRepositories)

	w = httptest.NewRecorder()
	ctrl.ListScans(w, httptest.NewRequest(http.MethodGet, "/shadow-ai-discovery/scans", nil))
	require.Equal(t, http.StatusOK, w.Code)
	assert.NotContains(t, w.Body.String(), "scannedRepositories")
	assert.NotContains(t, w.Body.String(), "failedRepositories")
}

// The scan list is paged with limit and offset, and says how many scans the
// org has.
func TestShadowListScansPages(t *testing.T) {
	list := func(svc *scanReadService, query string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		newTestController(svc).ListScans(w, httptest.NewRequest(http.MethodGet, "/shadow-ai-discovery/scans"+query, nil))
		return w
	}

	svc := &scanReadService{scan: models.ShadowScan{ID: uuid.New(), Status: models.ShadowScanSucceeded}, total: 42}
	w := list(svc, "?limit=5&offset=10")
	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, 5, svc.limit)
	assert.Equal(t, 10, svc.offset)
	resp := decodeJSON[apiv1.ShadowScanListResponse](t, w.Body.Bytes())
	assert.Len(t, resp.Scans, 1)
	assert.EqualValues(t, 42, resp.Total)
	assert.EqualValues(t, 5, resp.Limit)
	assert.EqualValues(t, 10, resp.Offset)

	svc = &scanReadService{total: 1}
	require.Equal(t, http.StatusOK, list(svc, "").Code)
	assert.Equal(t, 20, svc.limit, "the default page size")
	assert.Equal(t, 0, svc.offset)

	for _, q := range []string{"?offset=-1", "?offset=x", "?offset=2147483648", "?limit=0", "?limit=101"} {
		svc = &scanReadService{}
		assert.Equal(t, http.StatusBadRequest, list(svc, q).Code, q)
		assert.False(t, svc.listCalled, q)
	}
}

// deleteScanService answers DeleteScan with err.
type deleteScanService struct {
	services.ShadowAgentService
	err    error
	called bool
	id     uuid.UUID
}

func (s *deleteScanService) DeleteScan(_ context.Context, _ string, id uuid.UUID) error {
	s.called, s.id = true, id
	return s.err
}

// Deleting a scan answers 204; a scan that is not finished must be cancelled
// first.
func TestShadowDeleteScan(t *testing.T) {
	del := func(svc *deleteScanService, scanID string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodDelete, "/shadow-ai-discovery/scans/"+scanID, nil)
		r.SetPathValue(PathParamShadowScanID, scanID)
		w := httptest.NewRecorder()
		newTestController(svc).DeleteScan(w, r)
		return w
	}
	id := uuid.New()

	ok := &deleteScanService{}
	w := del(ok, id.String())
	assert.Equal(t, http.StatusNoContent, w.Code)
	assert.Empty(t, w.Body.String())
	assert.Equal(t, id, ok.id)

	assert.Equal(t, http.StatusNotFound, del(&deleteScanService{err: models.ErrShadowScanNotFound}, id.String()).Code)
	w = del(&deleteScanService{err: models.ErrShadowScanActive}, id.String())
	assert.Equal(t, http.StatusConflict, w.Code)
	assert.Contains(t, w.Body.String(), "cancel it before deleting it")
	assert.Equal(t, http.StatusInternalServerError, del(&deleteScanService{err: errors.New("db down")}, id.String()).Code)

	notCalled := &deleteScanService{}
	assert.Equal(t, http.StatusNotFound, del(notCalled, "nope").Code)
	assert.False(t, notCalled.called)
}

// findingListService answers ListFindings only.
type findingListService struct {
	services.ShadowAgentService
	rows []repositories.ShadowFindingRow
}

func (s *findingListService) ListFindings(
	context.Context, string, repositories.ShadowFindingFilter,
) ([]repositories.ShadowFindingRow, int, error) {
	return s.rows, len(s.rows), nil
}

// The list says who confirmed a code agent, so the console can mark agents
// confirmed by AI review; other kinds never carry it.
func TestShadowListFindings_ReviewedBy(t *testing.T) {
	row := func(kind string, attrs map[string]any) repositories.ShadowFindingRow {
		return repositories.ShadowFindingRow{ShadowFinding: models.ShadowFinding{
			ID: uuid.New(), ConnectionID: uuid.New(), Kind: kind, ExternalID: uuid.NewString(), Attributes: attrs,
		}}
	}
	svc := &findingListService{rows: []repositories.ShadowFindingRow{
		row(models.ShadowKindCodeAgent, map[string]any{"reviewedBy": "ai_review"}),
		row(models.ShadowKindCodeAgent, map[string]any{"reviewedBy": "rules"}),
		row(models.ShadowKindCodeAgent, map[string]any{"reviewedBy": ""}),
		row(models.ShadowKindCodeAgent, map[string]any{"reviewedBy": true}),
		row(models.ShadowKindPlatformAgent, map[string]any{"reviewedBy": "ai_review"}),
	}}
	w := httptest.NewRecorder()
	newTestController(svc).ListFindings(w,
		httptest.NewRequest(http.MethodGet, "/shadow-ai-discovery/findings", nil))
	require.Equal(t, http.StatusOK, w.Code)
	list := decodeJSON[apiv1.ShadowFindingListResponse](t, w.Body.Bytes())
	require.Len(t, list.Findings, 5)
	got := make([]*string, 0, len(list.Findings))
	for _, f := range list.Findings {
		got = append(got, f.ReviewedBy)
	}
	aiReview, rules := "ai_review", "rules"
	assert.Equal(t, []*string{&aiReview, &rules, nil, nil, nil}, got)
}

func decodeJSON[T any](t *testing.T, b []byte) T {
	t.Helper()
	var v T
	require.NoError(t, json.Unmarshal(b, &v), string(b))
	return v
}

// handlerService answers the connection, scan, summary and agent calls the
// handlers below make, and records what it was asked.
type handlerService struct {
	services.ShadowAgentService
	err     error
	orgID   string
	id      uuid.UUID
	in      services.ShadowConnectionInput
	ids     []uuid.UUID
	filter  repositories.ShadowFindingFilter
	project string
	agent   string
	conn    *services.ShadowConnectionView
	scan    *models.ShadowScan
	finding *services.ShadowFindingView
	test    *models.ShadowConnectionTestInfo
	summary repositories.ShadowSummary
	rows    []repositories.ShadowFindingRow
	count   int
	called  bool
}

func (s *handlerService) record(orgID string, id uuid.UUID) {
	s.orgID, s.id, s.called = orgID, id, true
}

func (s *handlerService) ListConnections(_ context.Context, orgID string) ([]services.ShadowConnectionView, error) {
	s.record(orgID, uuid.Nil)
	if s.err != nil {
		return nil, s.err
	}
	return []services.ShadowConnectionView{*s.conn}, nil
}

func (s *handlerService) GetConnection(_ context.Context, orgID string, id uuid.UUID) (*services.ShadowConnectionView, error) {
	s.record(orgID, id)
	return s.conn, s.err
}

func (s *handlerService) CreateConnection(
	_ context.Context, orgID string, in services.ShadowConnectionInput,
) (*services.ShadowConnectionView, error) {
	s.record(orgID, uuid.Nil)
	s.in = in
	return s.conn, s.err
}

func (s *handlerService) UpdateConnection(
	_ context.Context, orgID string, id uuid.UUID, in services.ShadowConnectionInput,
) (*services.ShadowConnectionView, error) {
	s.record(orgID, id)
	s.in = in
	return s.conn, s.err
}

func (s *handlerService) DeleteConnection(_ context.Context, orgID string, id uuid.UUID) error {
	s.record(orgID, id)
	return s.err
}

func (s *handlerService) TestConnection(_ context.Context, orgID string, id uuid.UUID) (*models.ShadowConnectionTestInfo, error) {
	s.record(orgID, id)
	return s.test, s.err
}

func (s *handlerService) CreateScan(_ context.Context, orgID string, ids []uuid.UUID) (*models.ShadowScan, error) {
	s.record(orgID, uuid.Nil)
	s.ids = ids
	return s.scan, s.err
}

func (s *handlerService) GetScan(_ context.Context, orgID string, id uuid.UUID) (*models.ShadowScan, error) {
	s.record(orgID, id)
	return s.scan, s.err
}

func (s *handlerService) ClearScans(_ context.Context, orgID string) (int, error) {
	s.record(orgID, uuid.Nil)
	return s.count, s.err
}

func (s *handlerService) Summary(_ context.Context, orgID string) (repositories.ShadowSummary, *models.ShadowScan, error) {
	s.record(orgID, uuid.Nil)
	return s.summary, s.scan, s.err
}

func (s *handlerService) ListFindings(
	_ context.Context, orgID string, f repositories.ShadowFindingFilter,
) ([]repositories.ShadowFindingRow, int, error) {
	s.record(orgID, uuid.Nil)
	s.filter = f
	return s.rows, len(s.rows), s.err
}

func (s *handlerService) GetFinding(_ context.Context, orgID string, id uuid.UUID) (*services.ShadowFindingView, error) {
	s.record(orgID, id)
	return s.finding, s.err
}

func (s *handlerService) DeleteFinding(_ context.Context, orgID string, id uuid.UUID) error {
	s.record(orgID, id)
	return s.err
}

func (s *handlerService) DeleteFindings(_ context.Context, orgID string) (int, error) {
	s.record(orgID, uuid.Nil)
	return s.count, s.err
}

func (s *handlerService) Onboard(
	_ context.Context, orgID string, id uuid.UUID, projectName, agentName string,
) (*services.ShadowFindingView, error) {
	s.record(orgID, id)
	s.project, s.agent = projectName, agentName
	return s.finding, s.err
}

// serve calls handler with a request of the org ou-acme, with the path
// parameter param set to value when param is not empty.
func serve(handler http.HandlerFunc, method, target, body, param, value string) *httptest.ResponseRecorder {
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	r := httptest.NewRequest(method, target, rd)
	if param != "" {
		r.SetPathValue(param, value)
	}
	w := httptest.NewRecorder()
	handler(w, r.WithContext(modkit.WithOrgID(r.Context(), "ou-acme")))
	return w
}

func testConnectionView() *services.ShadowConnectionView {
	created, tested := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC), time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
	by := "admin"
	return &services.ShadowConnectionView{
		Connection: models.ShadowConnection{
			ID: uuid.New(), OrgID: "ou-acme", Name: "Bedrock prod", Provider: models.ShadowProviderBedrock,
			SecretHints: map[string]string{"secretAccessKey": "…a1b2"}, LastTestedAt: &tested,
			LastTestResult: &models.ShadowConnectionTestInfo{OK: true, Checks: []models.ShadowConnectionCheck{
				{Name: "List agents", Outcome: "ok"},
			}},
			CreatedBy: &by, CreatedAt: created, UpdatedAt: created,
		},
		Settings: map[string]any{"region": "us-east-1"},
	}
}

// The connection handlers pass the org, the path's ID and the decoded body to
// the service, and map its connection to the response.
func TestShadowConnectionHandlers(t *testing.T) {
	view := testConnectionView()
	id := view.Connection.ID.String()

	t.Run("list", func(t *testing.T) {
		svc := &handlerService{conn: view}
		w := serve(newTestController(svc).ListConnections, http.MethodGet, "/shadow-ai-discovery/connections", "", "", "")
		require.Equal(t, http.StatusOK, w.Code)
		list := decodeJSON[apiv1.ShadowConnectionListResponse](t, w.Body.Bytes())
		require.Len(t, list.Connections, 1)
		got := list.Connections[0]
		assert.Equal(t, id, got.Id)
		assert.Equal(t, "Bedrock prod", got.Name)
		assert.Equal(t, models.ShadowProviderBedrock, got.Provider)
		assert.Equal(t, "admin", got.CreatedBy)
		assert.Equal(t, map[string]string{"secretAccessKey": "…a1b2"}, got.SecretHints)
		assert.Equal(t, map[string]string{}, got.Endpoints, "no endpoints is an empty map, not null")
		assert.Equal(t, []string{}, got.EndpointWarnings, "no warnings is an empty list, not null")
		require.NotNil(t, got.LastTest)
		assert.True(t, got.LastTest.Ok)
		assert.Equal(t, "ou-acme", svc.orgID)
	})

	t.Run("create", func(t *testing.T) {
		svc := &handlerService{conn: view}
		var ensured string
		ctl := NewShadowAgentController(svc, func(_ *http.Request, orgID string) error { ensured = orgID; return nil },
			slog.New(slog.NewTextHandler(io.Discard, nil)))
		w := serve(ctl.CreateConnection, http.MethodPost, "/shadow-ai-discovery/connections",
			`{"name":"Bedrock prod","provider":"bedrock","endpoints":{"api":"https://bedrock.example.com"},"removeSecrets":["sessionToken"]}`, "", "")
		require.Equal(t, http.StatusCreated, w.Code)
		assert.Equal(t, id, decodeJSON[apiv1.ShadowConnectionResponse](t, w.Body.Bytes()).Id)
		assert.Equal(t, "ou-acme", ensured, "the org is created in the core before its first connection")
		assert.Equal(t, services.ShadowConnectionInput{
			Name: "Bedrock prod", Provider: "bedrock", Endpoints: map[string]string{"api": "https://bedrock.example.com"},
			Settings: map[string]any{}, RemoveSecrets: []string{"sessionToken"},
		}, svc.in)
	})

	t.Run("create when the org cannot be created", func(t *testing.T) {
		svc := &handlerService{conn: view}
		ctl := NewShadowAgentController(svc, func(*http.Request, string) error { return errors.New("core down") },
			slog.New(slog.NewTextHandler(io.Discard, nil)))
		w := serve(ctl.CreateConnection, http.MethodPost, "/shadow-ai-discovery/connections", `{"name":"x","provider":"bedrock"}`, "", "")
		assert.Equal(t, http.StatusInternalServerError, w.Code)
		assert.False(t, svc.called)
	})

	t.Run("create with a bad body", func(t *testing.T) {
		svc := &handlerService{conn: view}
		w := serve(newTestController(svc).CreateConnection, http.MethodPost, "/shadow-ai-discovery/connections", "{", "", "")
		assert.Equal(t, http.StatusBadRequest, w.Code)
		assert.False(t, svc.called)
	})

	t.Run("get", func(t *testing.T) {
		svc := &handlerService{conn: view}
		w := serve(newTestController(svc).GetConnection, http.MethodGet, "/shadow-ai-discovery/connections/"+id, "",
			PathParamShadowConnectionID, id)
		require.Equal(t, http.StatusOK, w.Code)
		assert.Equal(t, "Bedrock prod", decodeJSON[apiv1.ShadowConnectionResponse](t, w.Body.Bytes()).Name)
		assert.Equal(t, view.Connection.ID, svc.id)
	})

	t.Run("update", func(t *testing.T) {
		svc := &handlerService{conn: view}
		w := serve(newTestController(svc).UpdateConnection, http.MethodPut, "/shadow-ai-discovery/connections/"+id,
			`{"name":"Bedrock","provider":"bedrock","settings":{"region":"eu-west-1"}}`, PathParamShadowConnectionID, id)
		require.Equal(t, http.StatusOK, w.Code)
		assert.Equal(t, view.Connection.ID, svc.id)
		assert.Equal(t, "Bedrock", svc.in.Name)
		assert.Equal(t, map[string]any{"region": "eu-west-1"}, svc.in.Settings)
	})

	t.Run("update with a bad body", func(t *testing.T) {
		svc := &handlerService{conn: view}
		w := serve(newTestController(svc).UpdateConnection, http.MethodPut, "/shadow-ai-discovery/connections/"+id, "[",
			PathParamShadowConnectionID, id)
		assert.Equal(t, http.StatusBadRequest, w.Code)
		assert.False(t, svc.called)
	})

	t.Run("delete", func(t *testing.T) {
		svc := &handlerService{}
		w := serve(newTestController(svc).DeleteConnection, http.MethodDelete, "/shadow-ai-discovery/connections/"+id, "",
			PathParamShadowConnectionID, id)
		assert.Equal(t, http.StatusNoContent, w.Code)
		assert.Empty(t, w.Body.String())
		assert.Equal(t, view.Connection.ID, svc.id)
	})

	t.Run("test", func(t *testing.T) {
		svc := &handlerService{test: &models.ShadowConnectionTestInfo{OK: false, Checks: []models.ShadowConnectionCheck{
			{Name: "List agents", Outcome: "failed", Message: "access denied", Unlocks: []string{"agents"}},
			{Name: "List guardrails", Outcome: "ok"},
		}}}
		w := serve(newTestController(svc).TestConnection, http.MethodPost, "/shadow-ai-discovery/connections/"+id+"/test", "",
			PathParamShadowConnectionID, id)
		require.Equal(t, http.StatusOK, w.Code)
		got := decodeJSON[apiv1.ShadowConnectionTest](t, w.Body.Bytes())
		assert.False(t, got.Ok)
		require.Len(t, got.Checks, 2)
		require.NotNil(t, got.Checks[0].Message)
		assert.Equal(t, "access denied", *got.Checks[0].Message)
		assert.Equal(t, []string{"agents"}, got.Checks[0].Unlocks)
		assert.Nil(t, got.Checks[1].Message, "an empty message is left out")
	})

	// A path ID that is not a UUID is a connection that does not exist, and
	// never reaches the service.
	for name, h := range map[string]func(ShadowAgentController) http.HandlerFunc{
		"get":    func(c ShadowAgentController) http.HandlerFunc { return c.GetConnection },
		"update": func(c ShadowAgentController) http.HandlerFunc { return c.UpdateConnection },
		"delete": func(c ShadowAgentController) http.HandlerFunc { return c.DeleteConnection },
		"test":   func(c ShadowAgentController) http.HandlerFunc { return c.TestConnection },
	} {
		t.Run(name+" with a bad ID", func(t *testing.T) {
			svc := &handlerService{conn: view}
			w := serve(h(newTestController(svc)), http.MethodGet, "/shadow-ai-discovery/connections/nope", "{}",
				PathParamShadowConnectionID, "nope")
			assert.Equal(t, http.StatusNotFound, w.Code)
			assert.Equal(t, "Connection not found", errorMessage(t, w))
			assert.False(t, svc.called)
		})
	}
}

// Each error the service returns gets its own status and message; anything
// else is a 500 with the handler's fallback message, never the error's text.
func TestShadowErrorStatuses(t *testing.T) {
	cases := []struct {
		err     error
		status  int
		message string
	}{
		{models.ErrShadowConnectionNotFound, http.StatusNotFound, "Connection not found"},
		{models.ErrShadowScanNotFound, http.StatusNotFound, "Scan not found"},
		{models.ErrShadowFindingNotFound, http.StatusNotFound, "Agent not found"},
		{models.ErrShadowConnectionNameTaken, http.StatusConflict, "A connection with this name already exists"},
		{models.ErrShadowScanInProgress, http.StatusConflict, "A scan is already queued or running"},
		{models.ErrShadowScanNotPending, http.StatusConflict, models.ErrShadowScanNotPending.Error()},
		{models.ErrShadowScanSuperseded, http.StatusConflict, models.ErrShadowScanSuperseded.Error()},
		{models.ErrShadowScanFinished, http.StatusConflict, models.ErrShadowScanFinished.Error()},
		{models.ErrShadowScanActive, http.StatusConflict, models.ErrShadowScanActive.Error()},
		{models.ErrShadowNoConnections, http.StatusBadRequest, "Add a platform before running a scan"},
		{models.ErrAgentNotFound, http.StatusNotFound, "The registered agent was not found in the project"},
		{models.ErrShadowAlreadyOnboarded, http.StatusConflict, "The agent is already onboarded"},
		{models.ErrShadowScanCommandUnavailable, http.StatusServiceUnavailable, models.ErrShadowScanCommandUnavailable.Error()},
		{fmt.Errorf("%w: name is required", models.ErrInvalidInput), http.StatusBadRequest, "invalid input: name is required"},
		{errors.New("db down"), http.StatusInternalServerError, "Failed to list connections"},
	}
	for _, tc := range cases {
		t.Run(tc.err.Error(), func(t *testing.T) {
			w := serve(newTestController(&handlerService{err: tc.err}).ListConnections, http.MethodGet,
				"/shadow-ai-discovery/connections", "", "", "")
			assert.Equal(t, tc.status, w.Code)
			assert.Equal(t, tc.message, errorMessage(t, w))
		})
	}
}

// The summary counts the org's agents and connections, and carries the
// latest scan only when there is one.
func TestShadowSummary(t *testing.T) {
	sum := repositories.ShadowSummary{
		Total: 7, ByProvider: map[string]int{"bedrock": 5, "github": 2}, Onboarded: 3, Connections: 2,
	}
	svc := &handlerService{summary: sum, scan: &models.ShadowScan{ID: uuid.New(), Status: models.ShadowScanSucceeded}}
	w := serve(newTestController(svc).GetSummary, http.MethodGet, "/shadow-ai-discovery/summary", "", "", "")
	require.Equal(t, http.StatusOK, w.Code)
	got := decodeJSON[apiv1.ShadowAgentSummary](t, w.Body.Bytes())
	assert.Equal(t, int32(7), got.TotalFindings)
	assert.Equal(t, map[string]int32{"bedrock": 5, "github": 2}, got.ByProvider)
	assert.Equal(t, int32(3), got.Onboarded)
	assert.Equal(t, int32(2), got.Connections)
	require.NotNil(t, got.LatestScan)
	assert.Equal(t, models.ShadowScanSucceeded, got.LatestScan.Status)
	assert.Equal(t, "ou-acme", svc.orgID)

	w = serve(newTestController(&handlerService{summary: sum}).GetSummary, http.MethodGet, "/shadow-ai-discovery/summary", "", "", "")
	require.Equal(t, http.StatusOK, w.Code)
	assert.Nil(t, decodeJSON[apiv1.ShadowAgentSummary](t, w.Body.Bytes()).LatestScan)

	w = serve(newTestController(&handlerService{err: errors.New("db down")}).GetSummary, http.MethodGet,
		"/shadow-ai-discovery/summary", "", "", "")
	assert.Equal(t, http.StatusInternalServerError, w.Code)
}

// A scan of every connection takes no body; a scan of some names them by ID.
func TestShadowCreateScan(t *testing.T) {
	scan := &models.ShadowScan{ID: uuid.New(), Status: models.ShadowScanQueued}
	post := func(svc *handlerService, body string) *httptest.ResponseRecorder {
		return serve(newTestController(svc).CreateScan, http.MethodPost, "/shadow-ai-discovery/scans", body, "", "")
	}

	all := &handlerService{scan: scan}
	w := post(all, "")
	require.Equal(t, http.StatusAccepted, w.Code)
	got := decodeJSON[apiv1.ShadowScanResponse](t, w.Body.Bytes())
	assert.Equal(t, scan.ID.String(), got.Id)
	assert.Equal(t, models.ShadowScanQueued, got.Status)
	assert.Equal(t, []string{}, got.ConnectionIds)
	assert.Empty(t, all.ids)

	a, b := uuid.New(), uuid.New()
	some := &handlerService{scan: scan}
	require.Equal(t, http.StatusAccepted, post(some, fmt.Sprintf(`{"connectionIds":[%q,%q]}`, a, b)).Code)
	assert.Equal(t, []uuid.UUID{a, b}, some.ids)

	for name, body := range map[string]string{"malformed": "{", "not an ID": `{"connectionIds":["nope"]}`} {
		t.Run(name, func(t *testing.T) {
			svc := &handlerService{scan: scan}
			assert.Equal(t, http.StatusBadRequest, post(svc, body).Code)
			assert.False(t, svc.called)
		})
	}

	assert.Equal(t, http.StatusBadRequest, post(&handlerService{err: models.ErrShadowNoConnections}, "").Code)
	assert.Equal(t, http.StatusConflict, post(&handlerService{err: models.ErrShadowScanInProgress}, "").Code)
}

// GetScan answers 404 for an ID that is not a UUID or a scan of another org.
func TestShadowGetScan_NotFound(t *testing.T) {
	svc := &handlerService{}
	w := serve(newTestController(svc).GetScan, http.MethodGet, "/shadow-ai-discovery/scans/nope", "", PathParamShadowScanID, "nope")
	assert.Equal(t, http.StatusNotFound, w.Code)
	assert.False(t, svc.called)

	id := uuid.NewString()
	w = serve(newTestController(&handlerService{err: models.ErrShadowScanNotFound}).GetScan, http.MethodGet,
		"/shadow-ai-discovery/scans/"+id, "", PathParamShadowScanID, id)
	assert.Equal(t, http.StatusNotFound, w.Code)
	assert.Equal(t, "Scan not found", errorMessage(t, w))
}

// Clearing scans and deleting every agent answer how many were deleted.
func TestShadowClearCounts(t *testing.T) {
	w := serve(newTestController(&handlerService{count: 4}).ClearScans, http.MethodDelete, "/shadow-ai-discovery/scans", "", "", "")
	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, int32(4), decodeJSON[apiv1.ShadowScanClearResponse](t, w.Body.Bytes()).Deleted)

	w = serve(newTestController(&handlerService{count: 9}).DeleteFindings, http.MethodDelete, "/shadow-ai-discovery/findings", "", "", "")
	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, int32(9), decodeJSON[apiv1.ShadowFindingClearResponse](t, w.Body.Bytes()).Deleted)

	for name, h := range map[string]func(ShadowAgentController) http.HandlerFunc{
		"clear scans":   func(c ShadowAgentController) http.HandlerFunc { return c.ClearScans },
		"delete agents": func(c ShadowAgentController) http.HandlerFunc { return c.DeleteFindings },
	} {
		t.Run(name+" fails", func(t *testing.T) {
			w := serve(h(newTestController(&handlerService{err: errors.New("db down")})), http.MethodDelete, "/", "", "", "")
			assert.Equal(t, http.StatusInternalServerError, w.Code)
		})
	}
}

// The agent list's query parameters become the service's filter, and a value
// out of range is refused before the service is called.
func TestShadowListFindings_Filters(t *testing.T) {
	conn, scan := uuid.New(), uuid.New()
	svc := &handlerService{}
	target := fmt.Sprintf("/shadow-ai-discovery/findings?provider=bedrock&search=support&onboarded=false"+
		"&connectionId=%s&scanId=%s&limit=10&offset=20", conn, scan)
	w := serve(newTestController(svc).ListFindings, http.MethodGet, target, "", "", "")
	require.Equal(t, http.StatusOK, w.Code)
	notOnboarded := false
	assert.Equal(t, repositories.ShadowFindingFilter{
		Provider: "bedrock", Search: "support", Onboarded: &notOnboarded, ConnectionID: &conn, ScanID: &scan,
		Limit: 10, Offset: 20,
	}, svc.filter)
	got := decodeJSON[apiv1.ShadowFindingListResponse](t, w.Body.Bytes())
	assert.Equal(t, int32(10), got.Limit)
	assert.Equal(t, int32(20), got.Offset)
	assert.Equal(t, []apiv1.ShadowFindingSummary{}, got.Findings)

	onboarded := &handlerService{}
	serve(newTestController(onboarded).ListFindings, http.MethodGet, "/shadow-ai-discovery/findings?onboarded=true", "", "", "")
	require.NotNil(t, onboarded.filter.Onboarded)
	assert.True(t, *onboarded.filter.Onboarded)
	assert.Equal(t, 50, onboarded.filter.Limit, "the default page is 50 agents")

	for _, query := range []string{
		"onboarded=maybe", "connectionId=nope", "scanId=nope", "limit=0", "limit=201", "limit=x", "offset=-1",
	} {
		t.Run(query, func(t *testing.T) {
			svc := &handlerService{}
			w := serve(newTestController(svc).ListFindings, http.MethodGet, "/shadow-ai-discovery/findings?"+query, "", "", "")
			assert.Equal(t, http.StatusBadRequest, w.Code)
			assert.False(t, svc.called)
		})
	}

	w = serve(newTestController(&handlerService{err: errors.New("db down")}).ListFindings, http.MethodGet,
		"/shadow-ai-discovery/findings", "", "", "")
	assert.Equal(t, http.StatusInternalServerError, w.Code)
}

func testFindingView() *services.ShadowFindingView {
	agentID, at := uuid.New(), time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)
	name, by := "Support bot", "admin"
	return &services.ShadowFindingView{
		Row: repositories.ShadowFindingRow{
			ShadowFinding: models.ShadowFinding{
				ID: uuid.New(), ConnectionID: uuid.New(), Provider: models.ShadowProviderBedrock,
				Kind: models.ShadowKindPlatformAgent, ExternalID: "AGENT123", DisplayName: &name, Present: true,
				LinkedAgentID: &agentID, OnboardedAt: &at, OnboardedBy: &by,
				FirstSeenAt: at, LastSeenAt: at,
			},
			ConnectionName: "Bedrock prod",
			FoundBy:        []repositories.ShadowFindingSource{{FindingID: "f1", ConnectionID: "c1", ConnectionName: "Bedrock prod", Present: true}},
		},
		Signals: []models.ShadowFindingSignal{
			{Code: sa.Defs()[0].Code, Source: "scan", DetectedAt: at},
			{Code: "not.a.signal", Source: "scan", DetectedAt: at},
		},
		Related: []services.ShadowRelationView{{
			ShadowFindingRelation: models.ShadowFindingRelation{FindingID: "f2", Relation: "same_agent", Reason: "same name"},
			DisplayName:           "Support bot (copy)", Provider: models.ShadowProviderBedrock,
		}},
		LinkedProject: "it-support", LinkedAgent: "support-bot",
	}
}

// An agent's detail carries what it was onboarded as, its related agents,
// and the signals this version knows, named from the catalog.
func TestShadowGetFinding(t *testing.T) {
	view := testFindingView()
	id := view.Row.ID.String()
	svc := &handlerService{finding: view}
	w := serve(newTestController(svc).GetFinding, http.MethodGet, "/shadow-ai-discovery/findings/"+id, "", PathParamShadowFindingID, id)
	require.Equal(t, http.StatusOK, w.Code)
	got := decodeJSON[apiv1.ShadowFindingDetail](t, w.Body.Bytes())
	assert.Equal(t, id, got.Id)
	assert.Equal(t, "Support bot", got.DisplayName)
	assert.Equal(t, "Bedrock prod", got.ConnectionName)
	assert.True(t, got.Onboarded)
	require.NotNil(t, got.LinkedAgentId)
	assert.Equal(t, view.Row.LinkedAgentID.String(), *got.LinkedAgentId)
	require.NotNil(t, got.LinkedProject)
	assert.Equal(t, "it-support", *got.LinkedProject)
	require.NotNil(t, got.LinkedAgent)
	assert.Equal(t, "support-bot", *got.LinkedAgent)
	require.NotNil(t, got.OnboardedBy)
	assert.Equal(t, "admin", *got.OnboardedBy)
	require.Len(t, got.FoundBy, 1)
	require.Len(t, got.Related, 1)
	assert.Equal(t, "same_agent", got.Related[0].Relation)
	require.NotNil(t, got.Related[0].DisplayName)
	assert.Equal(t, "Support bot (copy)", *got.Related[0].DisplayName)
	require.Len(t, got.Signals, 1, "a signal this version does not know is left out")
	assert.Equal(t, sa.Defs()[0].Name, got.Signals[0].Name)
	assert.Equal(t, map[string]any{}, got.Signals[0].Observed)
	assert.Equal(t, view.Row.ID, svc.id)

	notCalled := &handlerService{}
	w = serve(newTestController(notCalled).GetFinding, http.MethodGet, "/shadow-ai-discovery/findings/nope", "",
		PathParamShadowFindingID, "nope")
	assert.Equal(t, http.StatusNotFound, w.Code)
	assert.Equal(t, "Agent not found", errorMessage(t, w))
	assert.False(t, notCalled.called)

	w = serve(newTestController(&handlerService{err: models.ErrShadowFindingNotFound}).GetFinding, http.MethodGet,
		"/shadow-ai-discovery/findings/"+id, "", PathParamShadowFindingID, id)
	assert.Equal(t, http.StatusNotFound, w.Code)
}

// Deleting an agent answers 204, and a bad ID never reaches the service.
func TestShadowDeleteFinding(t *testing.T) {
	id := uuid.New()
	svc := &handlerService{}
	w := serve(newTestController(svc).DeleteFinding, http.MethodDelete, "/shadow-ai-discovery/findings/"+id.String(), "",
		PathParamShadowFindingID, id.String())
	assert.Equal(t, http.StatusNoContent, w.Code)
	assert.Equal(t, id, svc.id)

	notCalled := &handlerService{}
	w = serve(newTestController(notCalled).DeleteFinding, http.MethodDelete, "/shadow-ai-discovery/findings/nope", "",
		PathParamShadowFindingID, "nope")
	assert.Equal(t, http.StatusNotFound, w.Code)
	assert.False(t, notCalled.called)

	w = serve(newTestController(&handlerService{err: models.ErrShadowFindingNotFound}).DeleteFinding, http.MethodDelete,
		"/shadow-ai-discovery/findings/"+id.String(), "", PathParamShadowFindingID, id.String())
	assert.Equal(t, http.StatusNotFound, w.Code)
}

// Onboarding passes the project and agent named in the body, and answers the
// agent's detail.
func TestShadowOnboardFinding(t *testing.T) {
	view := testFindingView()
	id := view.Row.ID.String()
	onboard := func(svc *handlerService, findingID, body string) *httptest.ResponseRecorder {
		return serve(newTestController(svc).OnboardFinding, http.MethodPost, "/shadow-ai-discovery/findings/"+findingID+"/onboard",
			body, PathParamShadowFindingID, findingID)
	}

	svc := &handlerService{finding: view}
	w := onboard(svc, id, `{"projectName":"it-support","agentName":"support-bot"}`)
	require.Equal(t, http.StatusOK, w.Code)
	assert.True(t, decodeJSON[apiv1.ShadowFindingDetail](t, w.Body.Bytes()).Onboarded)
	assert.Equal(t, "it-support", svc.project)
	assert.Equal(t, "support-bot", svc.agent)
	assert.Equal(t, view.Row.ID, svc.id)

	bad := &handlerService{finding: view}
	assert.Equal(t, http.StatusBadRequest, onboard(bad, id, "{").Code)
	assert.False(t, bad.called)
	assert.Equal(t, http.StatusNotFound, onboard(&handlerService{}, "nope", "{}").Code)

	w = onboard(&handlerService{err: models.ErrShadowAlreadyOnboarded}, id, `{"projectName":"p","agentName":"a"}`)
	assert.Equal(t, http.StatusConflict, w.Code)
	w = onboard(&handlerService{err: models.ErrAgentNotFound}, id, `{"projectName":"p","agentName":"a"}`)
	assert.Equal(t, http.StatusNotFound, w.Code)
	assert.Equal(t, "The registered agent was not found in the project", errorMessage(t, w))
}
