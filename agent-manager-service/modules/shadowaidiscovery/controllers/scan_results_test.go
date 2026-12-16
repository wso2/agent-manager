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

// These are main's controller tests (controllers/shadow_agent_controller_unit_test.go)
// for the scan command and the console upload of its results; the tests of
// the scan token and the scan publisher endpoint are left out, as amp-2.x has
// neither.

import (
	"context"
	"encoding/json"
	"fmt"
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
	"github.com/wso2/agent-manager/agent-manager-service/modules/shadowaidiscovery/services"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
)

// runnerScanService answers CreateRunnerScan only.
type runnerScanService struct {
	services.ShadowAgentService
	result *services.ShadowRunnerScan
	err    error
	orgID  string
	opts   models.ShadowScanOptions
	called bool
}

func (s *runnerScanService) CreateRunnerScan(
	_ context.Context, orgID string, _ uuid.UUID, opts models.ShadowScanOptions,
) (*services.ShadowRunnerScan, error) {
	s.orgID, s.opts, s.called = orgID, opts, true
	return s.result, s.err
}

func postRunnerScan(t *testing.T, svc services.ShadowAgentService, body string) *httptest.ResponseRecorder {
	t.Helper()
	id := uuid.New().String()
	r := httptest.NewRequest(http.MethodPost, "/shadow-ai-discovery/connections/"+id+"/runner-scans",
		strings.NewReader(body))
	r.SetPathValue(PathParamShadowConnectionID, id)
	r = r.WithContext(modkit.WithOrgID(r.Context(), "ou-acme"))
	w := httptest.NewRecorder()
	newTestController(svc).CreateRunnerScan(w, r)
	return w
}

// The response has the scan and the image, and no token.
func TestShadowCreateRunnerScan_ReturnsTheParts(t *testing.T) {
	svc := &runnerScanService{result: &services.ShadowRunnerScan{ScanID: uuid.New(), Image: "scanner:dev"}}
	w := postRunnerScan(t, svc, `{"aiReview":true}`)
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	assert.Equal(t, "ou-acme", svc.orgID)
	assert.Equal(t, models.ShadowScanOptions{AIReview: true}, svc.opts)
	var body map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.Equal(t, map[string]any{"scanId": svc.result.ScanID.String(), "image": "scanner:dev"}, body)
}

func TestShadowCreateRunnerScan_ErrorStatuses(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want int
	}{
		{"invalid input", fmt.Errorf("%w: bad", models.ErrInvalidInput), http.StatusBadRequest},
		{"not found", models.ErrShadowConnectionNotFound, http.StatusNotFound},
		{"not set up", fmt.Errorf("%w: set it", models.ErrShadowScanCommandUnavailable), http.StatusServiceUnavailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := postRunnerScan(t, &runnerScanService{err: tc.err}, `{"aiReview":false}`)
			assert.Equal(t, tc.want, w.Code)
		})
	}
}

func TestShadowCreateRunnerScan_MalformedBody(t *testing.T) {
	svc := &runnerScanService{}
	w := postRunnerScan(t, svc, `{"aiReview":`)
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.False(t, svc.called, "a malformed body never reaches the service")
}

// uploadScanService answers UploadScanResults only.
type uploadScanService struct {
	services.ShadowAgentService
	err    error
	orgID  string
	req    *models.PublishShadowScanRequest
	called bool
}

func (s *uploadScanService) UploadScanResults(
	_ context.Context, orgID string, scanID uuid.UUID, req *models.PublishShadowScanRequest,
) (*models.PublishShadowScanResponse, error) {
	s.orgID, s.req, s.called = orgID, req, true
	if s.err != nil {
		return nil, s.err
	}
	return &models.PublishShadowScanResponse{ScanID: scanID.String(), Status: models.ShadowScanPartial, FindingsCount: 2}, nil
}

func uploadScanResults(svc services.ShadowAgentService, scanID, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	newTestController(svc).UploadScanResults(w, orgScanRequest("/results", scanID, body))
	return w
}

// The upload takes the org from the signed-in user's request.
func TestShadowUploadScanResults_DecodesTheBody(t *testing.T) {
	svc := &uploadScanService{}
	body := `{"complete":true,"scannedRepositories":["a"],"failedRepositories":[],
		"agents":[{"externalId":"e","name":"n","repository":"a","attributes":{"reviewedBy":"rules"},
		"evidence":[{"code":"github.d1_agent_dependency","source":"requirements.txt","observed":{"n":1}}]}]}`
	w := uploadScanResults(svc, uuid.NewString(), body)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.True(t, svc.called)
	assert.Equal(t, "ou-acme", svc.orgID)
	require.Len(t, svc.req.Agents, 1)
	var resp apiv1.ShadowScanResultsResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, models.ShadowScanPartial, resp.Status)
	assert.Equal(t, int32(2), resp.FindingsCount)
}

// A newer scan command's results file may have fields this server does not
// know; they are ignored rather than failing the upload.
func TestShadowUploadScanResults_IgnoresUnknownFields(t *testing.T) {
	svc := &uploadScanService{}
	w := uploadScanResults(svc, uuid.NewString(),
		`{"complete":true,"runnerVersion":"2","agents":[{"externalId":"e","score":0.9,"repository":"a"}]}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.True(t, svc.called)
	require.Len(t, svc.req.Agents, 1)
	assert.Equal(t, "e", svc.req.Agents[0].ExternalID)
}

func TestShadowUploadScanResults_RejectsBadBodies(t *testing.T) {
	cases := []struct {
		name string
		body string
		want int
	}{
		{"malformed", `{"complete":`, http.StatusBadRequest},
		{"trailing data", `{"complete":true} {}`, http.StatusBadRequest},
		{
			"too large", `{"scannedRepositories":["` + strings.Repeat("a", maxShadowResultsBodyBytes) + `"]}`,
			http.StatusRequestEntityTooLarge,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := &uploadScanService{}
			w := uploadScanResults(svc, uuid.NewString(), tc.body)
			assert.Equal(t, tc.want, w.Code)
			assert.False(t, svc.called, "a bad body never reaches the service")
		})
	}
	svc := &uploadScanService{}
	assert.Equal(t, http.StatusNotFound, uploadScanResults(svc, "not-a-uuid", `{}`).Code)
	assert.False(t, svc.called)
}

func TestShadowUploadScanResults_ErrorStatuses(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want int
	}{
		{"invalid agent", fmt.Errorf("%w: agent 0 has no evidence", models.ErrInvalidInput), http.StatusBadRequest},
		{"scan of another org or not a source code scan", models.ErrShadowScanNotFound, http.StatusNotFound},
		{"cancelled", fmt.Errorf("%w: %s", models.ErrShadowScanNotPending, models.ShadowScanCancelledMessage), http.StatusConflict},
		{"newer scan has results", models.ErrShadowScanSuperseded, http.StatusConflict},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := uploadScanResults(&uploadScanService{err: tc.err}, uuid.NewString(), `{"complete":true}`)
			assert.Equal(t, tc.want, w.Code)
		})
	}
}

// A results upload gets the longer read and write deadlines before the body
// is read, as an inventory upload does.
func TestShadowUploadScanResults_ExtendsDeadlines(t *testing.T) {
	w := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
	before := time.Now()
	newTestController(&uploadScanService{}).UploadScanResults(w, orgScanRequest("/results", uuid.NewString(), `{"complete":true}`))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.WithinRange(t, w.read, before.Add(shadowUploadReadTimeout), time.Now().Add(shadowUploadReadTimeout))
	assert.WithinRange(t, w.write, before.Add(shadowUploadWriteTimeout), time.Now().Add(shadowUploadWriteTimeout))
}
