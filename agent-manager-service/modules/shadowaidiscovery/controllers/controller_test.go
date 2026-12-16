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

// Package controllers serves Shadow AI Discovery's routes, under /api/v1/shadow-ai-discovery. It is main's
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

// A source code scan publish, its console upload and an inventory upload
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
