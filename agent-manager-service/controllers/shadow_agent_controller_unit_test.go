// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs licenses this file to you under the Apache License,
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

package controllers

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/middleware"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/jwtassertion"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/repositories/repomocks"
	"github.com/wso2/agent-manager/agent-manager-service/services"
	"github.com/wso2/agent-manager/agent-manager-service/spec"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// runnerScanService answers CreateRunnerScan only.
type runnerScanService struct {
	services.ShadowAgentService
	result *services.ShadowRunnerScan
	err    error
	opts   models.ShadowScanOptions
	called bool
}

func (s *runnerScanService) CreateRunnerScan(
	_ context.Context, _ string, _ uuid.UUID, opts models.ShadowScanOptions,
) (*services.ShadowRunnerScan, error) {
	s.opts, s.called = opts, true
	return s.result, s.err
}

func postRunnerScan(t *testing.T, svc services.ShadowAgentService, body string) *httptest.ResponseRecorder {
	t.Helper()
	id := uuid.New().String()
	r := httptest.NewRequest(http.MethodPost, "/orgs/acme/shadow-agents/connections/"+id+"/runner-scans",
		strings.NewReader(body))
	r.SetPathValue(PathParamShadowConnectionID, id)
	w := httptest.NewRecorder()
	NewShadowAgentController(svc).CreateRunnerScan(w, r)
	return w
}

func TestShadowCreateRunnerScan_ResponseIsNeverCached(t *testing.T) {
	exp := time.Date(2026, 11, 17, 11, 0, 0, 0, time.UTC)
	svc := &runnerScanService{result: &services.ShadowRunnerScan{
		ScanID: uuid.New(), Token: "tok", ExpiresAt: exp, AMPURL: "https://amp.example.com", Image: "img",
	}}
	w := postRunnerScan(t, svc, `{"aiReview":true,"directUpload":true}`)
	require.Equal(t, http.StatusCreated, w.Code)
	assert.Equal(t, "no-store", w.Header().Get("Cache-Control"))
	assert.Equal(t, models.ShadowScanOptions{AIReview: true, DirectUpload: true}, svc.opts)

	var resp spec.ShadowRunnerScanResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, svc.result.ScanID.String(), resp.ScanId)
	require.NotNil(t, resp.Token)
	assert.Equal(t, "tok", *resp.Token)
	require.NotNil(t, resp.ExpiresAt)
	assert.True(t, exp.Equal(*resp.ExpiresAt))
	assert.Equal(t, "https://amp.example.com", resp.AmpUrl)
	assert.Equal(t, "img", resp.Image)
}

// Without direct upload (the default) the response has no token or expiry.
func TestShadowCreateRunnerScan_WithoutDirectUploadHasNoToken(t *testing.T) {
	svc := &runnerScanService{result: &services.ShadowRunnerScan{
		ScanID: uuid.New(), AMPURL: "https://amp.example.com", Image: "img",
	}}
	w := postRunnerScan(t, svc, `{"aiReview":false}`)
	require.Equal(t, http.StatusCreated, w.Code)
	assert.Equal(t, "no-store", w.Header().Get("Cache-Control"))
	assert.Equal(t, models.ShadowScanOptions{}, svc.opts)

	var body map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.NotContains(t, body, "token")
	assert.NotContains(t, body, "expiresAt")
	assert.Equal(t, svc.result.ScanID.String(), body["scanId"])
}

func TestShadowCreateRunnerScan_ErrorStatuses(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want int
	}{
		{"invalid input", fmt.Errorf("%w: bad", utils.ErrInvalidInput), http.StatusBadRequest},
		{"not found", utils.ErrShadowConnectionNotFound, http.StatusNotFound},
		{"not set up", fmt.Errorf("%w: set it", utils.ErrShadowScanCommandUnavailable), http.StatusServiceUnavailable},
		{"identity provider down", fmt.Errorf("%w: down", utils.ErrServiceUnavailable), http.StatusServiceUnavailable},
		{"too many scan commands", fmt.Errorf("%w: wait", utils.ErrShadowScanCommandLimit), http.StatusTooManyRequests},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := postRunnerScan(t, &runnerScanService{err: tc.err}, `{"aiReview":false}`)
			assert.Equal(t, tc.want, w.Code)
			assert.Equal(t, "no-store", w.Header().Get("Cache-Control"))
		})
	}
}

// connectionTestService answers TestConnection only.
type connectionTestService struct {
	services.ShadowAgentService
	err error
}

func (s *connectionTestService) TestConnection(
	context.Context, string, uuid.UUID,
) (*models.ShadowConnectionTestInfo, error) {
	return nil, s.err
}

func TestShadowTestConnection_TooManyTestsIs429(t *testing.T) {
	id := uuid.New().String()
	r := httptest.NewRequest(http.MethodPost, "/orgs/acme/shadow-agents/connections/"+id+"/test", nil)
	r.SetPathValue(PathParamShadowConnectionID, id)
	w := httptest.NewRecorder()
	svc := &connectionTestService{err: fmt.Errorf("%w: wait", utils.ErrShadowSourceTestLimit)}
	NewShadowAgentController(svc).TestConnection(w, r)
	assert.Equal(t, http.StatusTooManyRequests, w.Code)
	assert.Contains(t, w.Body.String(), "Too many source tests in the last minute")
}

func (s *connectionTestService) TestConnectionDraft(
	context.Context, string, *uuid.UUID, services.ShadowConnectionInput,
) (*models.ShadowConnectionTestInfo, error) {
	return nil, s.err
}

// Testing a form shares the source test limit, and says so the same way.
func TestShadowTestConnectionDraft_TooManyTestsIs429(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/orgs/acme/shadow-agents/connections/test",
		strings.NewReader(`{"provider":"openai","settings":{}}`))
	w := httptest.NewRecorder()
	svc := &connectionTestService{err: fmt.Errorf("%w: wait", utils.ErrShadowSourceTestLimit)}
	NewShadowAgentController(svc).TestConnectionDraft(w, r)
	assert.Equal(t, http.StatusTooManyRequests, w.Code)
	assert.Contains(t, w.Body.String(), "Too many source tests in the last minute")
}

// While the server runs as many source tests as it may, both test routes
// answer 503 with Retry-After: 10.
func TestShadowTestConnection_BusyIs503(t *testing.T) {
	svc := &connectionTestService{err: utils.ErrShadowSourceTestBusy}
	routes := map[string]func(w http.ResponseWriter){
		"saved source": func(w http.ResponseWriter) {
			r := httptest.NewRequest(http.MethodPost, "/", nil)
			r.SetPathValue(PathParamShadowConnectionID, uuid.NewString())
			NewShadowAgentController(svc).TestConnection(w, withOrg(r, "ou-acme"))
		},
		"form": func(w http.ResponseWriter) {
			r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"provider":"openai"}`))
			NewShadowAgentController(svc).TestConnectionDraft(w, withOrg(r, "ou-acme"))
		},
	}
	for name, serve := range routes {
		t.Run(name, func(t *testing.T) {
			w := httptest.NewRecorder()
			serve(w)
			assert.Equal(t, http.StatusServiceUnavailable, w.Code, w.Body.String())
			assert.Equal(t, "10", w.Header().Get("Retry-After"))
			assert.Equal(t, "Agent Manager is busy testing other sources. Try again in a few seconds.",
				errorMessage(t, w))
		})
	}
}

func TestShadowCreateRunnerScan_MalformedBody(t *testing.T) {
	svc := &runnerScanService{}
	w := postRunnerScan(t, svc, `{"aiReview":`)
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.False(t, svc.called, "a malformed body never reaches the service")
	assert.Equal(t, "no-store", w.Header().Get("Cache-Control"))
}

// publishScanService answers PublishRunnerScan only.
type publishScanService struct {
	services.ShadowAgentService
	err    error
	ouID   string
	req    *models.PublishShadowScanRequest
	sum    []byte
	called bool
}

func (s *publishScanService) CountResultUpload(string) error { return nil }

func (s *publishScanService) CheckRunnerScanToken(context.Context, string, uuid.UUID) error {
	return nil
}

func (s *publishScanService) PublishRunnerScan(
	_ context.Context, ouID string, scanID uuid.UUID, req *models.PublishShadowScanRequest, bodySHA256 []byte,
) (*models.PublishShadowScanResponse, error) {
	s.ouID, s.req, s.sum, s.called = ouID, req, bodySHA256, true
	if s.err != nil {
		return nil, s.err
	}
	return &models.PublishShadowScanResponse{ScanID: scanID.String(), Status: models.ShadowScanSucceeded, FindingsCount: 1}, nil
}

func postScanResults(t *testing.T, svc services.ShadowAgentService, scanID, body string) *httptest.ResponseRecorder {
	t.Helper()
	scanClientInTest(t)
	r := httptest.NewRequest(http.MethodPost, "/shadow-agent-publisher/scans/"+scanID+"/results", strings.NewReader(body))
	r.SetPathValue(PathParamShadowScanID, scanID)
	w := httptest.NewRecorder()
	NewShadowAgentController(svc).PublishScanResults(w, withScanToken(r, "ou-acme"))
	return w
}

func TestShadowPublishScanResults_DecodesTheBody(t *testing.T) {
	svc := &publishScanService{}
	body := `{"complete":true,"scannedRepositories":["a"],"failedRepositories":[{"name":"b","reason":"x"}],
		"agents":[{"externalId":"e","name":"n","repository":"a","attributes":{"reviewedBy":"rules"},
		"evidence":[{"code":"github.d1_agent_dependency","source":"requirements.txt","observed":{"n":1}}]}]}`
	w := postScanResults(t, svc, uuid.NewString(), body)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.True(t, svc.called)
	assert.Equal(t, "ou-acme", svc.ouID, "the org comes only from the scan token")
	assert.True(t, svc.req.Complete)
	require.Len(t, svc.req.Agents, 1)
	assert.Equal(t, "github.d1_agent_dependency", svc.req.Agents[0].Evidence[0].Code)
	want := sha256.Sum256([]byte(body))
	assert.Equal(t, want[:], svc.sum, "the service gets the SHA-256 of the raw body")
	var resp models.PublishShadowScanResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, 1, resp.FindingsCount)
}

func TestShadowPublishScanResults_RejectsBadBodies(t *testing.T) {
	cases := []struct {
		name string
		body string
		want int
	}{
		{"malformed", `{"complete":`, http.StatusBadRequest},
		{"trailing data", `{"complete":true} {"complete":false}`, http.StatusBadRequest},
		{"a closing brace after the object", `{"complete":true}}`, http.StatusBadRequest},
		{"a closing bracket after the object", `{"complete":true}]`, http.StatusBadRequest},
		{
			"too large", `{"scannedRepositories":["` + strings.Repeat("a", maxShadowPublishBodyBytes) + `"]}`,
			http.StatusRequestEntityTooLarge,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := &publishScanService{}
			w := postScanResults(t, svc, uuid.NewString(), tc.body)
			assert.Equal(t, tc.want, w.Code)
			assert.False(t, svc.called, "a bad body never reaches the service")
		})
	}

	svc := &publishScanService{}
	w := postScanResults(t, svc, "not-a-uuid", `{}`)
	assert.Equal(t, http.StatusNotFound, w.Code)
	assert.False(t, svc.called)

	// An invalid scan ID is not found before the publish holds the
	// organization, takes an upload slot or counts: every slot is in use, so
	// taking one would be answered busy.
	counts := &uploadCountService{}
	c := &shadowAgentController{svc: counts, uploads: make(chan struct{}, 1), orgUploads: newShadowOrgUploads()}
	c.uploads <- struct{}{}
	w = httptest.NewRecorder()
	c.PublishScanResults(w, publishToScan("/results", "not-a-uuid", "ou-acme", `{}`))
	assert.Equal(t, http.StatusNotFound, w.Code, w.Body.String())
	assert.Empty(t, counts.counted, "an invalid scan ID does not count")
	assert.Empty(t, c.orgUploads.orgs, "and holds no organization")
}

// Results over a publish limit are refused while the body is read, with
// their real count and what to do, before the service is called.
func TestShadowPublishScanResults_RefusesResultsOverTheLimits(t *testing.T) {
	body := `{"agents":[` + strings.TrimSuffix(strings.Repeat(`{"externalId":"e"},`, 5200), ",") + `]}`
	routes := map[string]func(string) (*httptest.ResponseRecorder, bool){
		"publish": func(body string) (*httptest.ResponseRecorder, bool) {
			svc := &publishScanService{}
			return postScanResults(t, svc, uuid.NewString(), body), svc.called
		},
		"upload": func(body string) (*httptest.ResponseRecorder, bool) {
			svc := &uploadScanService{}
			return uploadScanResults(svc, uuid.NewString(), body), svc.called
		},
	}
	for name, post := range routes {
		t.Run(name, func(t *testing.T) {
			w, called := post(body)
			assert.Equal(t, http.StatusBadRequest, w.Code)
			assert.False(t, called)
			assert.Equal(t, "These results list 5200 agents. One scan can take at most 5000. "+
				"Split the repositories across more than one GitHub source.", errorMessage(t, w))
		})
	}
}

// A newer scan command may send fields this server does not know; they are
// ignored rather than failing a long scan.
func TestShadowPublishScanResults_IgnoresUnknownFields(t *testing.T) {
	svc := &publishScanService{}
	w := postScanResults(t, svc, uuid.NewString(),
		`{"complete":true,"runnerVersion":"2","agents":[{"externalId":"e","score":0.9,"repository":"a"}]}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.True(t, svc.called)
	require.Len(t, svc.req.Agents, 1)
	assert.Equal(t, "e", svc.req.Agents[0].ExternalID)
}

func TestShadowPublishScanResults_ErrorStatuses(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want int
	}{
		{"invalid agent", fmt.Errorf("%w: agent 0 has no evidence", utils.ErrInvalidInput), http.StatusBadRequest},
		{"scan not found", utils.ErrShadowScanNotFound, http.StatusNotFound},
		{"connection deleted", utils.ErrShadowConnectionNotFound, http.StatusNotFound},
		{"turned off", services.ErrShadowScanPublishDisabled, http.StatusNotFound},
		{"already published", fmt.Errorf("%w: already published", utils.ErrShadowScanNotPending), http.StatusConflict},
		{"newer scan published", utils.ErrShadowScanSuperseded, http.StatusConflict},
		{"scan token outlived", utils.ErrShadowScanTokenExpired, http.StatusConflict},
		{"token of another scan", utils.ErrShadowScanTokenNotForScan, http.StatusForbidden},
		{"audit trail down", audit.ErrRecorderUnavailable, http.StatusServiceUnavailable},
		{"other", fmt.Errorf("db down"), http.StatusInternalServerError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := postScanResults(t, &publishScanService{err: tc.err}, uuid.NewString(), `{"complete":true}`)
			assert.Equal(t, tc.want, w.Code)
			var body map[string]any
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
			assert.NotEmpty(t, body["message"])
		})
	}
}

// uploadScanService answers UploadRunnerScanResults and CancelRunnerScan only.
type uploadScanService struct {
	services.ShadowAgentService
	err    error
	ouID   string
	req    *models.PublishShadowScanRequest
	called bool
}

func (s *uploadScanService) CountResultUpload(string) error { return nil }

func (s *uploadScanService) UploadRunnerScanResults(
	_ context.Context, ouID string, scanID uuid.UUID, req *models.PublishShadowScanRequest,
) (*models.PublishShadowScanResponse, error) {
	s.ouID, s.req, s.called = ouID, req, true
	if s.err != nil {
		return nil, s.err
	}
	return &models.PublishShadowScanResponse{ScanID: scanID.String(), Status: models.ShadowScanPartial, FindingsCount: 2}, nil
}

func (s *uploadScanService) CancelRunnerScan(_ context.Context, ouID string, scanID uuid.UUID) (*models.ShadowScan, error) {
	s.ouID, s.called = ouID, true
	if s.err != nil {
		return nil, s.err
	}
	return &models.ShadowScan{ID: scanID, OUID: ouID, Status: models.ShadowScanFailed, Results: []models.ShadowScanConnectionResult{
		{ConnectionID: uuid.NewString(), Outcome: "failed", Message: models.ShadowScanCancelledMessage},
	}}, nil
}

func orgScanRequest(path, scanID, body string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/orgs/acme/shadow-agents/scans/"+scanID+path, strings.NewReader(body))
	r.SetPathValue(PathParamShadowScanID, scanID)
	return r.WithContext(middleware.WithResolvedOrg(r.Context(), middleware.ResolvedOrg{OUID: "ou-acme"}))
}

func uploadScanResults(svc services.ShadowAgentService, scanID, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	NewShadowAgentController(svc).UploadScanResults(w, orgScanRequest("/results", scanID, body))
	return w
}

// The upload takes the org from the signed-in user's request, and the body
// of the scan publisher endpoint.
func TestShadowUploadScanResults_DecodesTheBody(t *testing.T) {
	svc := &uploadScanService{}
	body := `{"complete":true,"scannedRepositories":["a"],"failedRepositories":[],
		"agents":[{"externalId":"e","name":"n","repository":"a","attributes":{"reviewedBy":"rules"},
		"evidence":[{"code":"github.d1_agent_dependency","source":"requirements.txt","observed":{"n":1}}]}]}`
	w := uploadScanResults(svc, uuid.NewString(), body)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.True(t, svc.called)
	assert.Equal(t, "ou-acme", svc.ouID)
	require.Len(t, svc.req.Agents, 1)
	var resp models.PublishShadowScanResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, models.ShadowScanPartial, resp.Status)
	assert.Equal(t, 2, resp.FindingsCount)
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
			"too large", `{"scannedRepositories":["` + strings.Repeat("a", maxShadowPublishBodyBytes) + `"]}`,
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

// deadlineRecorder is a response recorder that can set deadlines, as the
// server's connection writer can, and records them. read is the first read
// deadline, set before the body is read; lastRead is the last one, which the
// body moves as it arrives.
type deadlineRecorder struct {
	*httptest.ResponseRecorder
	read, lastRead, write time.Time
}

func (d *deadlineRecorder) SetReadDeadline(t time.Time) error {
	if d.read.IsZero() {
		d.read = t
	}
	d.lastRead = t
	return nil
}

func (d *deadlineRecorder) SetWriteDeadline(t time.Time) error {
	d.write = t
	return nil
}

// A source code scan publish, its console upload and an inventory upload
// get the longer read and write deadlines before the body is read, so the
// sender does not time out on a save that later commits.
func TestShadowUploads_ExtendDeadlines(t *testing.T) {
	scanClientInTest(t)
	results := `{"complete":true}`
	inventory, inventoryType := multipartBody(t, map[string][]byte{"file": []byte("id,name\na,A\n")}, "agents.csv")
	routes := map[string]func(http.ResponseWriter){
		"publish": func(w http.ResponseWriter) {
			scanID := uuid.NewString()
			r := httptest.NewRequest(http.MethodPost, "/shadow-agent-publisher/scans/"+scanID+"/results",
				strings.NewReader(results))
			r.SetPathValue(PathParamShadowScanID, scanID)
			NewShadowAgentController(&publishScanService{}).PublishScanResults(w, withScanToken(r, "ou-acme"))
		},
		"upload": func(w http.ResponseWriter) {
			NewShadowAgentController(&uploadScanService{}).UploadScanResults(w,
				orgScanRequest("/results", uuid.NewString(), results))
		},
		"inventory": func(w http.ResponseWriter) {
			id := uuid.NewString()
			r := httptest.NewRequest(http.MethodPost, "/orgs/acme/shadow-agents/connections/"+id+"/inventory", inventory)
			r.Header.Set("Content-Type", inventoryType)
			r.SetPathValue(PathParamShadowConnectionID, id)
			r = r.WithContext(middleware.WithResolvedOrg(r.Context(), middleware.ResolvedOrg{OUID: "ou-acme"}))
			NewShadowAgentController(&inventoryService{}).UploadInventory(w, r)
		},
	}
	for name, serve := range routes {
		t.Run(name, func(t *testing.T) {
			w := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
			before := time.Now()
			serve(w)
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			assert.WithinRange(t, w.read, before.Add(shadowUploadReadTimeout), time.Now().Add(shadowUploadReadTimeout))
			assert.False(t, w.lastRead.After(w.read), "the body never moves the read deadline later")
			assert.WithinRange(t, w.write, before.Add(shadowUploadWriteTimeout), time.Now().Add(shadowUploadWriteTimeout))
		})
	}
}

// A server whose own timeouts are longer than the extended ones keeps its
// own; shorter ones are extended.
func TestShadowUploads_KeepLongerServerDeadlines(t *testing.T) {
	scanClientInTest(t)
	cases := map[string]struct{ server, wantRead, wantWrite time.Duration }{
		"longer":  {time.Hour, time.Hour, time.Hour},
		"shorter": {time.Second, shadowUploadReadTimeout, shadowUploadWriteTimeout},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			srv := &http.Server{ReadTimeout: tc.server, WriteTimeout: tc.server}
			scanID := uuid.NewString()
			r := httptest.NewRequest(http.MethodPost, "/shadow-agent-publisher/scans/"+scanID+"/results",
				strings.NewReader(`{"complete":true}`))
			r = r.WithContext(context.WithValue(r.Context(), http.ServerContextKey, srv))
			r.SetPathValue(PathParamShadowScanID, scanID)
			w := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
			before := time.Now()
			NewShadowAgentController(&publishScanService{}).PublishScanResults(w, withScanToken(r, "ou-acme"))
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			assert.WithinRange(t, w.read, before.Add(tc.wantRead), time.Now().Add(tc.wantRead))
			assert.WithinRange(t, w.write, before.Add(tc.wantWrite), time.Now().Add(tc.wantWrite))
		})
	}
}

func TestShadowUploadScanResults_ErrorStatuses(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want int
	}{
		{"invalid agent", fmt.Errorf("%w: agent 0 has no evidence", utils.ErrInvalidInput), http.StatusBadRequest},
		{"scan of another org or not a source code scan", utils.ErrShadowScanNotFound, http.StatusNotFound},
		{"turned off", services.ErrShadowScanPublishDisabled, http.StatusNotFound},
		{"cancelled", fmt.Errorf("%w: %s", utils.ErrShadowScanNotPending, models.ShadowScanCancelledMessage), http.StatusConflict},
		{"newer scan published", utils.ErrShadowScanSuperseded, http.StatusConflict},
		{"audit trail down", audit.ErrRecorderUnavailable, http.StatusServiceUnavailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := uploadScanResults(&uploadScanService{err: tc.err}, uuid.NewString(), `{"complete":true}`)
			assert.Equal(t, tc.want, w.Code)
		})
	}
}

func TestShadowCancelScan(t *testing.T) {
	cancel := func(svc services.ShadowAgentService, scanID string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		NewShadowAgentController(svc).CancelScan(w, orgScanRequest("/cancel", scanID, ""))
		return w
	}
	svc := &uploadScanService{}
	id := uuid.NewString()
	w := cancel(svc, id)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, "ou-acme", svc.ouID)
	var resp spec.ShadowScanResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, id, resp.Id)
	assert.Equal(t, models.ShadowScanFailed, resp.Status)
	require.Len(t, resp.Results, 1)
	assert.Equal(t, models.ShadowScanCancelledMessage, resp.Results[0].GetMessage())

	assert.Equal(t, http.StatusConflict,
		cancel(&uploadScanService{err: fmt.Errorf("%w: already published", utils.ErrShadowScanNotPending)}, id).Code)
	assert.Equal(t, http.StatusConflict,
		cancel(&uploadScanService{err: fmt.Errorf("%w: succeeded", utils.ErrShadowScanFinished)}, id).Code)
	assert.Equal(t, http.StatusNotFound, cancel(&uploadScanService{err: utils.ErrShadowScanNotFound}, id).Code)
	notCalled := &uploadScanService{}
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
	r := httptest.NewRequest(http.MethodGet, "/orgs/acme/shadow-agents/scans/"+svc.scan.ID.String(), nil)
	r.SetPathValue(PathParamShadowScanID, svc.scan.ID.String())
	w := httptest.NewRecorder()
	NewShadowAgentController(svc).GetScan(w, r)
	require.Equal(t, http.StatusOK, w.Code)
	resp := decodeJSON[spec.ShadowScanResponse](t, w.Body.Bytes())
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
	ctrl := NewShadowAgentController(svc)

	r := httptest.NewRequest(http.MethodGet, "/orgs/acme/shadow-agents/scans/"+svc.scan.ID.String(), nil)
	r.SetPathValue(PathParamShadowScanID, svc.scan.ID.String())
	w := httptest.NewRecorder()
	ctrl.GetScan(w, r)
	require.Equal(t, http.StatusOK, w.Code)
	detail := decodeJSON[spec.ShadowScanResponse](t, w.Body.Bytes())
	require.Len(t, detail.Results, 1)
	assert.Equal(t, []string{"a"}, detail.Results[0].ScannedRepositories)
	assert.Equal(t, []spec.ShadowScanFailedRepository{{Name: "b", Message: "clone failed"}}, detail.Results[0].FailedRepositories)

	w = httptest.NewRecorder()
	ctrl.ListScans(w, httptest.NewRequest(http.MethodGet, "/orgs/acme/shadow-agents/scans", nil))
	require.Equal(t, http.StatusOK, w.Code)
	assert.NotContains(t, w.Body.String(), "scannedRepositories")
	assert.NotContains(t, w.Body.String(), "failedRepositories")
}

// The scan list is paged with limit and offset, and says how many scans the
// org has.
func TestShadowListScansPages(t *testing.T) {
	list := func(svc *scanReadService, query string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		NewShadowAgentController(svc).ListScans(w, httptest.NewRequest(http.MethodGet, "/orgs/acme/shadow-agents/scans"+query, nil))
		return w
	}

	svc := &scanReadService{scan: models.ShadowScan{ID: uuid.New(), Status: models.ShadowScanSucceeded}, total: 42}
	w := list(svc, "?limit=5&offset=10")
	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, 5, svc.limit)
	assert.Equal(t, 10, svc.offset)
	resp := decodeJSON[spec.ShadowScanListResponse](t, w.Body.Bytes())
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
		r := httptest.NewRequest(http.MethodDelete, "/orgs/acme/shadow-agents/scans/"+scanID, nil)
		r.SetPathValue(PathParamShadowScanID, scanID)
		w := httptest.NewRecorder()
		NewShadowAgentController(svc).DeleteScan(w, r)
		return w
	}
	id := uuid.New()

	ok := &deleteScanService{}
	w := del(ok, id.String())
	assert.Equal(t, http.StatusNoContent, w.Code)
	assert.Empty(t, w.Body.String())
	assert.Equal(t, id, ok.id)

	assert.Equal(t, http.StatusNotFound, del(&deleteScanService{err: utils.ErrShadowScanNotFound}, id.String()).Code)
	w = del(&deleteScanService{err: utils.ErrShadowScanActive}, id.String())
	assert.Equal(t, http.StatusConflict, w.Code)
	assert.Contains(t, w.Body.String(), "cancel it before deleting it")
	assert.Equal(t, http.StatusInternalServerError, del(&deleteScanService{err: errors.New("db down")}, id.String()).Code)

	notCalled := &deleteScanService{}
	assert.Equal(t, http.StatusNotFound, del(notCalled, "nope").Code)
	assert.False(t, notCalled.called)
}

// connectionChangeService answers UpdateConnection and DeleteConnection with
// err.
type connectionChangeService struct {
	services.ShadowAgentService
	err error
}

func (s *connectionChangeService) UpdateConnection(
	context.Context, string, uuid.UUID, services.ShadowConnectionInput,
) (*services.ShadowConnectionView, error) {
	return nil, s.err
}

func (s *connectionChangeService) DeleteConnection(context.Context, string, uuid.UUID) error {
	return s.err
}

// A source that a queued or running scan includes cannot be deleted, nor its
// credentials or endpoints changed: the answer is 409 and names the next step.
func TestShadowConnectionChangeWhileScanned(t *testing.T) {
	id := uuid.NewString()
	request := func(method, body string) *http.Request {
		r := httptest.NewRequest(method, "/orgs/acme/shadow-agents/connections/"+id, strings.NewReader(body))
		r.SetPathValue(PathParamShadowConnectionID, id)
		return r
	}

	w := httptest.NewRecorder()
	NewShadowAgentController(&connectionChangeService{err: utils.ErrShadowConnectionScanActive}).
		DeleteConnection(w, request(http.MethodDelete, ""))
	assert.Equal(t, http.StatusConflict, w.Code)
	assert.Contains(t, w.Body.String(), "Cancel the scan first, then try again.")

	w = httptest.NewRecorder()
	NewShadowAgentController(&connectionChangeService{err: utils.ErrShadowConnectionCredentialScanActive}).
		UpdateConnection(w, request(http.MethodPut, `{"name":"OpenAI","provider":"openai","settings":{}}`))
	assert.Equal(t, http.StatusConflict, w.Code)
	assert.Contains(t, w.Body.String(), "Cancel the scan first, then change its credentials or endpoints.")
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
	NewShadowAgentController(svc).ListFindings(w,
		httptest.NewRequest(http.MethodGet, "/orgs/acme/shadow-agents/findings", nil))
	require.Equal(t, http.StatusOK, w.Code)
	list := decodeJSON[spec.ShadowFindingListResponse](t, w.Body.Bytes())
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

// When every upload slot is taken, a publish, a results upload and an
// inventory upload are answered 503 with Retry-After without decoding or
// saving their body; a slot is free again once its request is answered.
func TestShadowUploads_BusyWhenEverySlotIsTaken(t *testing.T) {
	scanClientInTest(t)
	inventory := func() *http.Request {
		body, ct := multipartBody(t, map[string][]byte{"file": []byte("id,name\na,A\n")}, "agents.csv")
		id := uuid.NewString()
		r := httptest.NewRequest(http.MethodPost, "/orgs/acme/shadow-agents/connections/"+id+"/inventory", body)
		r.Header.Set("Content-Type", ct)
		r.SetPathValue(PathParamShadowConnectionID, id)
		return r.WithContext(middleware.WithResolvedOrg(r.Context(), middleware.ResolvedOrg{OUID: "ou-acme"}))
	}
	publish := func() *http.Request {
		scanID := uuid.NewString()
		r := httptest.NewRequest(http.MethodPost, "/shadow-agent-publisher/scans/"+scanID+"/results",
			strings.NewReader(`{"complete":true}`))
		r.SetPathValue(PathParamShadowScanID, scanID)
		return withScanToken(r, "ou-acme")
	}
	routes := map[string]func(c *shadowAgentController, w http.ResponseWriter) bool{
		"publish": func(c *shadowAgentController, w http.ResponseWriter) bool {
			svc := &publishScanService{}
			c.svc = svc
			c.PublishScanResults(w, publish())
			return svc.called
		},
		"upload": func(c *shadowAgentController, w http.ResponseWriter) bool {
			svc := &uploadScanService{}
			c.svc = svc
			c.UploadScanResults(w, orgScanRequest("/results", uuid.NewString(), `{"complete":true}`))
			return svc.called
		},
		"inventory": func(c *shadowAgentController, w http.ResponseWriter) bool {
			svc := &inventoryService{}
			c.svc = svc
			c.UploadInventory(w, inventory())
			return svc.called
		},
	}
	for name, serve := range routes {
		t.Run(name, func(t *testing.T) {
			c := &shadowAgentController{uploads: make(chan struct{}, 1), orgUploads: newShadowOrgUploads()}
			c.uploads <- struct{}{}
			w := httptest.NewRecorder()
			assert.False(t, serve(c, w), "a busy server never decodes or saves the body")
			assert.Equal(t, http.StatusServiceUnavailable, w.Code)
			assert.Equal(t, "30", w.Header().Get("Retry-After"))
			assert.Equal(t, "Agent Manager is busy saving other uploads. Try again in a few seconds.", errorMessage(t, w))
			assert.Equal(t, "SHADOW_UPLOAD_BUSY", errorCode(t, w))

			<-c.uploads
			w = httptest.NewRecorder()
			assert.True(t, serve(c, w))
			assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
			w = httptest.NewRecorder()
			assert.True(t, serve(c, w), "the slot was given back")
			assert.Empty(t, c.uploads)
		})
	}
}

// Every controller of a process shares the same upload slots.
func TestShadowUploads_SlotsArePerProcess(t *testing.T) {
	a := NewShadowAgentController(nil).(*shadowAgentController)
	b := NewShadowAgentController(nil).(*shadowAgentController)
	assert.Equal(t, a.uploads, b.uploads)
	assert.Same(t, a.orgUploads, b.orgUploads, "and the same organization holds")
	assert.Equal(t, 2, cap(a.uploads), "SHADOW_AGENTS_MAX_CONCURRENT_UPLOADS defaults to 2")
}

// orgUploadService saves every upload and records the organization it
// counted and saved. The first save waits until release is closed.
type orgUploadService struct {
	services.ShadowAgentService
	started, release chan struct{}
	mu               sync.Mutex
	waited           bool
	counted, saved   []string
}

func (s *orgUploadService) record(list *[]string, v string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	*list = append(*list, v)
}

func (s *orgUploadService) save(ouID string) {
	s.mu.Lock()
	first := !s.waited
	s.waited = true
	s.saved = append(s.saved, ouID)
	s.mu.Unlock()
	if first {
		close(s.started)
		<-s.release
	}
}

func (s *orgUploadService) CountInventoryUpload(ouID string) error {
	s.record(&s.counted, ouID)
	return nil
}

func (s *orgUploadService) CountResultUpload(ouID string) error {
	s.record(&s.counted, ouID)
	return nil
}

func (s *orgUploadService) CheckRunnerScanToken(context.Context, string, uuid.UUID) error { return nil }

func (s *orgUploadService) UploadRunnerScanResults(
	_ context.Context, ouID string, scanID uuid.UUID, _ *models.PublishShadowScanRequest,
) (*models.PublishShadowScanResponse, error) {
	s.save(ouID)
	return &models.PublishShadowScanResponse{ScanID: scanID.String(), Status: models.ShadowScanSucceeded}, nil
}

func (s *orgUploadService) PublishRunnerScan(
	_ context.Context, ouID string, scanID uuid.UUID, _ *models.PublishShadowScanRequest, _ []byte,
) (*models.PublishShadowScanResponse, error) {
	s.save(ouID)
	return &models.PublishShadowScanResponse{ScanID: scanID.String(), Status: models.ShadowScanSucceeded}, nil
}

func (s *orgUploadService) UploadInventory(
	_ context.Context, ouID string, id uuid.UUID, _ string, _ []byte,
) (*services.ShadowInventoryUpload, error) {
	s.save(ouID)
	return &services.ShadowInventoryUpload{Scan: &models.ShadowScan{
		ID: uuid.New(), Status: models.ShadowScanSucceeded, ConnectionIDs: []string{id.String()},
	}}, nil
}

// An organization has at most one upload in flight: while one is being
// saved, another upload of the same organization, of any kind, is answered
// 503 with Retry-After and counts nothing, and another organization still
// gets a free slot.
func TestShadowUploads_OneInFlightPerOrganization(t *testing.T) {
	scanClientInTest(t)
	inventory := func(ouID string) *http.Request {
		body, ct := multipartBody(t, map[string][]byte{"file": []byte("id,name\na,A\n")}, "agents.csv")
		id := uuid.NewString()
		r := httptest.NewRequest(http.MethodPost, "/orgs/acme/shadow-agents/connections/"+id+"/inventory", body)
		r.Header.Set("Content-Type", ct)
		r.SetPathValue(PathParamShadowConnectionID, id)
		return r.WithContext(middleware.WithResolvedOrg(r.Context(), middleware.ResolvedOrg{OUID: ouID}))
	}
	upload := func(ouID string) *http.Request {
		r := orgScanRequest("/results", uuid.NewString(), `{"complete":true}`)
		return r.WithContext(middleware.WithResolvedOrg(r.Context(), middleware.ResolvedOrg{OUID: ouID}))
	}
	routes := map[string]func(c ShadowAgentController, w http.ResponseWriter, ouID string){
		"console upload": func(c ShadowAgentController, w http.ResponseWriter, ouID string) {
			c.UploadScanResults(w, upload(ouID))
		},
		"publish": func(c ShadowAgentController, w http.ResponseWriter, ouID string) {
			c.PublishScanResults(w, publishWithScanToken("/results", ouID, `{"complete":true}`))
		},
		"publish part": func(c ShadowAgentController, w http.ResponseWriter, ouID string) {
			c.PublishScanResultParts(w, publishWithScanToken("/result-parts", ouID,
				`{"complete":true,"part":1,"parts":2,"resultsId":"r1"}`))
		},
		"inventory": func(c ShadowAgentController, w http.ResponseWriter, ouID string) {
			c.UploadInventory(w, inventory(ouID))
		},
	}
	for holder, hold := range routes {
		for name, serve := range routes {
			t.Run(holder+" then "+name, func(t *testing.T) {
				svc := &orgUploadService{started: make(chan struct{}), release: make(chan struct{})}
				c := &shadowAgentController{svc: svc, uploads: make(chan struct{}, 2), orgUploads: newShadowOrgUploads()}
				held := make(chan *httptest.ResponseRecorder)
				go func() {
					w := httptest.NewRecorder()
					hold(c, w, "ou-acme")
					held <- w
				}()
				<-svc.started

				w := httptest.NewRecorder()
				serve(c, w, "ou-acme")
				assert.Equal(t, http.StatusServiceUnavailable, w.Code, w.Body.String())
				assert.Equal(t, "30", w.Header().Get("Retry-After"))
				assert.Equal(t, "Another upload in this organization is being saved. Try again in a few seconds.",
					errorMessage(t, w))
				assert.Equal(t, "SHADOW_UPLOAD_ORG_BUSY", errorCode(t, w))
				assert.Len(t, c.uploads, 1, "a refused upload holds no slot")

				w = httptest.NewRecorder()
				serve(c, w, "ou-other")
				assert.Equal(t, http.StatusOK, w.Code, w.Body.String())

				close(svc.release)
				assert.Equal(t, http.StatusOK, (<-held).Code)
				w = httptest.NewRecorder()
				serve(c, w, "ou-acme")
				assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
				assert.Equal(t, []string{"ou-acme", "ou-other", "ou-acme"}, svc.counted,
					"an upload answered as busy does not count")
				assert.Equal(t, []string{"ou-acme", "ou-other", "ou-acme"}, svc.saved)
				assert.Empty(t, c.uploads, "every slot was given back")
				assert.Empty(t, c.orgUploads.orgs, "every organization hold was given back")
			})
		}
	}
}

// An organization whose upload finds every slot taken gives its hold back,
// so its next upload gets a slot once one is free.
func TestShadowUploads_BusySlotsGiveTheOrganizationHoldBack(t *testing.T) {
	c := &shadowAgentController{
		svc: &uploadScanService{}, uploads: make(chan struct{}, 1), orgUploads: newShadowOrgUploads(),
	}
	c.uploads <- struct{}{}
	w := httptest.NewRecorder()
	c.UploadScanResults(w, orgScanRequest("/results", uuid.NewString(), `{"complete":true}`))
	assert.Equal(t, http.StatusServiceUnavailable, w.Code, w.Body.String())
	assert.Equal(t, "SHADOW_UPLOAD_BUSY", errorCode(t, w))
	assert.Empty(t, c.orgUploads.orgs)

	<-c.uploads
	w = httptest.NewRecorder()
	c.UploadScanResults(w, orgScanRequest("/results", uuid.NewString(), `{"complete":true}`))
	assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
}

// A scan command that tries a publish again while its first publish is
// still being saved waits for that save, then gets its own answer, instead
// of being answered busy.
func TestShadowUploads_RetryOfTheSameScanWaits(t *testing.T) {
	scanClientInTest(t)
	for _, path := range []string{"/results", "/result-parts"} {
		t.Run(path, func(t *testing.T) {
			body := `{"complete":true,"part":1,"parts":2,"resultsId":"r1"}`
			svc := &orgUploadService{started: make(chan struct{}), release: make(chan struct{})}
			c := &shadowAgentController{svc: svc, uploads: make(chan struct{}, 2), orgUploads: newShadowOrgUploads()}
			serve := func(w http.ResponseWriter, r *http.Request) {
				if path == "/results" {
					c.PublishScanResults(w, r)
				} else {
					c.PublishScanResultParts(w, r)
				}
			}
			scanID := uuid.NewString()
			first, retry := make(chan *httptest.ResponseRecorder), make(chan *httptest.ResponseRecorder)
			go func() {
				w := httptest.NewRecorder()
				serve(w, publishToScan(path, scanID, "ou-acme", body))
				first <- w
			}()
			<-svc.started
			go func() {
				w := httptest.NewRecorder()
				serve(w, publishToScan(path, scanID, "ou-acme", body))
				retry <- w
			}()
			select {
			case w := <-retry:
				t.Fatalf("the retry was answered %d while the first publish was saved", w.Code)
			case <-time.After(100 * time.Millisecond):
			}
			assert.Len(t, c.uploads, 1, "a waiting retry holds no slot")

			close(svc.release)
			assert.Equal(t, http.StatusOK, (<-first).Code)
			w := <-retry
			assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
			assert.Equal(t, []string{"ou-acme", "ou-acme"}, svc.saved, "the retry was saved after the first")
			assert.Empty(t, c.uploads)
			assert.Empty(t, c.orgUploads.orgs)
		})
	}
}

// Only a publish to the same scan waits: a publish to another scan of the
// organization and a console upload of the same scan are answered busy at once.
func TestShadowUploads_OtherUploadsOfABusyOrganizationDoNotWait(t *testing.T) {
	scanClientInTest(t)
	svc := &orgUploadService{started: make(chan struct{}), release: make(chan struct{})}
	c := &shadowAgentController{svc: svc, uploads: make(chan struct{}, 2), orgUploads: newShadowOrgUploads()}
	scanID := uuid.NewString()
	held := make(chan *httptest.ResponseRecorder)
	go func() {
		w := httptest.NewRecorder()
		c.PublishScanResults(w, publishToScan("/results", scanID, "ou-acme", `{"complete":true}`))
		held <- w
	}()
	<-svc.started
	t.Cleanup(func() {
		close(svc.release)
		<-held
	})

	others := map[string]func(w http.ResponseWriter){
		"publish to another scan": func(w http.ResponseWriter) {
			c.PublishScanResults(w, publishWithScanToken("/results", "ou-acme", `{"complete":true}`))
		},
		"console upload of the same scan": func(w http.ResponseWriter) {
			c.UploadScanResults(w, withOrg(orgScanRequest("/results", scanID, `{"complete":true}`), "ou-acme"))
		},
	}
	for name, serve := range others {
		t.Run(name, func(t *testing.T) {
			w := httptest.NewRecorder()
			start := time.Now()
			serve(w)
			assert.Less(t, time.Since(start), time.Second, "answered at once")
			assert.Equal(t, http.StatusServiceUnavailable, w.Code, w.Body.String())
			assert.Equal(t, "30", w.Header().Get("Retry-After"))
			assert.Equal(t, "SHADOW_UPLOAD_ORG_BUSY", errorCode(t, w))
		})
	}
	assert.Equal(t, []string{"ou-acme"}, svc.counted, "a busy answer counts nothing")
}

// A publish whose scan token was not issued for the scan in its path is
// refused with the answer the publish itself gives, before it holds the
// organization, takes an upload slot or counts. It does not wait for a
// publish in flight to that scan either.
func TestShadowPublishScanResults_TokenOfAnotherScanTakesNoSlot(t *testing.T) {
	scanClientInTest(t)
	body := `{"complete":true,"part":1,"parts":2,"resultsId":"r1"}`
	for _, path := range []string{"/results", "/result-parts"} {
		t.Run(path, func(t *testing.T) {
			svc := &uploadCountService{tokenErr: utils.ErrShadowScanTokenNotForScan}
			c := &shadowAgentController{svc: svc, uploads: make(chan struct{}, 1), orgUploads: newShadowOrgUploads()}
			serve := func(r *http.Request) *httptest.ResponseRecorder {
				w := httptest.NewRecorder()
				if path == "/results" {
					c.PublishScanResults(w, r)
				} else {
					c.PublishScanResultParts(w, r)
				}
				return w
			}
			w := serve(publishWithScanToken(path, "ou-acme", body))
			assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
			assert.Equal(t, "The scan token was not issued for this scan", errorMessage(t, w))
			assert.Empty(t, svc.counted, "a refused publish does not count")
			assert.Empty(t, c.uploads, "and takes no upload slot")
			assert.Empty(t, c.orgUploads.orgs, "and holds no organization")

			// Another publish to the scan is being saved.
			scanID := uuid.NewString()
			h, _ := c.orgUploads.hold(context.Background(), "ou-acme", scanID, time.Minute)
			require.NotNil(t, h)
			start := time.Now()
			w = serve(publishToScan(path, scanID, "ou-acme", body))
			assert.Less(t, time.Since(start), time.Second, "answered at once")
			assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
			assert.Same(t, h, c.orgUploads.orgs["ou-acme"], "the publish in flight keeps its hold")
			assert.Empty(t, svc.counted)
			c.orgUploads.release("ou-acme", h)
		})
	}
}

// With the service, a token whose hash is not the scan's is refused, and a
// scan the organization does not have is not found, before the count: the
// organization's next publish still gets its upload.
func TestShadowPublishScanResults_TokenCheckedBeforeTheCount(t *testing.T) {
	scanClientInTest(t)
	cfg := config.GetConfig()
	prev := cfg.ShadowAgentsResultUploadsPerHour
	t.Cleanup(func() { cfg.ShadowAgentsResultUploadsPerHour = prev })
	cfg.ShadowAgentsResultUploadsPerHour = 1
	own, unknown := uuid.New(), uuid.New()
	repo := &repomocks.ShadowAgentRepositoryMock{
		GetScanTokenSHA256Func: func(_ context.Context, ouID string, id uuid.UUID) ([]byte, error) {
			switch id {
			case own:
				sum := sha256.Sum256([]byte(scanTokenOf(ouID)))
				return sum[:], nil
			case unknown:
				return nil, gorm.ErrRecordNotFound
			}
			sum := sha256.Sum256([]byte("the token of another scan"))
			return sum[:], nil
		},
	}
	c := NewShadowAgentController(services.NewShadowAgentService(repo, services.ShadowConnectors{},
		nil, nil, slog.New(slog.DiscardHandler)))
	serve := func(scanID uuid.UUID) int {
		w := httptest.NewRecorder()
		// The body is invalid, so the publish never reaches the save.
		c.PublishScanResults(w, publishToScan("/results", scanID.String(), "ou-tokens", `{"complete":`))
		return w.Code
	}
	assert.Equal(t, http.StatusForbidden, serve(uuid.New()), "a scan with another token")
	assert.Equal(t, http.StatusNotFound, serve(unknown), "an unknown scan")
	assert.Equal(t, http.StatusBadRequest, serve(own), "the refusals did not count")
	assert.Equal(t, http.StatusTooManyRequests, serve(own), "a publish with the scan's token counts")
}

// One request at a time waits for a hold: another request for the same scan
// meanwhile gets no hold at once. Giving the hold back wakes the waiter, which
// takes it.
func TestShadowOrgUploads_OneWaiterPerHold(t *testing.T) {
	u := newShadowOrgUploads()
	h, waited := u.hold(context.Background(), "ou-acme", "scan-1", time.Minute)
	require.NotNil(t, h)
	assert.False(t, waited)

	got := make(chan *shadowOrgHold)
	go func() {
		h, waited := u.hold(context.Background(), "ou-acme", "scan-1", time.Minute)
		assert.True(t, waited)
		got <- h
	}()
	require.Eventually(t, func() bool {
		u.mu.Lock()
		defer u.mu.Unlock()
		return h.waiting
	}, time.Second, time.Millisecond)

	for range 3 {
		start := time.Now()
		other, waited := u.hold(context.Background(), "ou-acme", "scan-1", time.Minute)
		assert.Nil(t, other, "a second request for the same scan does not wait")
		assert.False(t, waited)
		assert.Less(t, time.Since(start), time.Second)
	}
	select {
	case <-got:
		t.Fatal("the waiter took the hold before it was given back")
	case <-time.After(50 * time.Millisecond):
	}
	u.release("ou-acme", h)
	next := <-got
	require.NotNil(t, next)
	assert.False(t, next.waiting, "nobody waits for the new hold yet")
	u.release("ou-acme", next)
	assert.Empty(t, u.orgs)
}

// A waiter that gives up lets the next request for the same scan wait.
func TestShadowOrgUploads_WaiterGivingUpFreesTheWait(t *testing.T) {
	u := newShadowOrgUploads()
	h, _ := u.hold(context.Background(), "ou-acme", "scan-1", time.Minute)
	require.NotNil(t, h)
	got, waited := u.hold(context.Background(), "ou-acme", "scan-1", 10*time.Millisecond)
	assert.Nil(t, got)
	assert.True(t, waited)
	assert.False(t, h.waiting)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	got, waited = u.hold(ctx, "ou-acme", "scan-1", time.Minute)
	assert.Nil(t, got)
	assert.True(t, waited, "the next request waited")
	assert.False(t, h.waiting)
	u.release("ou-acme", h)
}

// A third publish to a scan while one publish is saved and a retry waits is
// answered as a busy organization at once, and counts nothing.
func TestShadowUploads_OneRetryOfTheSameScanWaits(t *testing.T) {
	scanClientInTest(t)
	svc := &orgUploadService{started: make(chan struct{}), release: make(chan struct{})}
	c := &shadowAgentController{svc: svc, uploads: make(chan struct{}, 2), orgUploads: newShadowOrgUploads()}
	scanID := uuid.NewString()
	publish := func(out chan<- *httptest.ResponseRecorder) {
		w := httptest.NewRecorder()
		c.PublishScanResults(w, publishToScan("/results", scanID, "ou-acme", `{"complete":true}`))
		out <- w
	}
	first, retry := make(chan *httptest.ResponseRecorder), make(chan *httptest.ResponseRecorder)
	go publish(first)
	<-svc.started
	go publish(retry)
	require.Eventually(t, func() bool {
		c.orgUploads.mu.Lock()
		defer c.orgUploads.mu.Unlock()
		return c.orgUploads.orgs["ou-acme"].waiting
	}, time.Second, time.Millisecond)

	w := httptest.NewRecorder()
	start := time.Now()
	c.PublishScanResults(w, publishToScan("/results", scanID, "ou-acme", `{"complete":true}`))
	assert.Less(t, time.Since(start), time.Second, "answered at once")
	assert.Equal(t, http.StatusServiceUnavailable, w.Code, w.Body.String())
	assert.Equal(t, "30", w.Header().Get("Retry-After"))
	assert.Equal(t, "SHADOW_UPLOAD_ORG_BUSY", errorCode(t, w))

	close(svc.release)
	assert.Equal(t, http.StatusOK, (<-first).Code)
	assert.Equal(t, http.StatusOK, (<-retry).Code)
	assert.Equal(t, []string{"ou-acme", "ou-acme"}, svc.counted, "the busy answer counts nothing")
	assert.Empty(t, c.uploads)
	assert.Empty(t, c.orgUploads.orgs)
}

// A waiter gives up when its request ends or its wait is over, and leaves
// the hold as it was.
func TestShadowOrgUploads_WaiterGivesUp(t *testing.T) {
	u := newShadowOrgUploads()
	h, _ := u.hold(context.Background(), "ou-acme", "scan-1", time.Minute)
	require.NotNil(t, h)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan *shadowOrgHold)
	go func() {
		got, _ := u.hold(ctx, "ou-acme", "scan-1", time.Minute)
		done <- got
	}()
	cancel()
	assert.Nil(t, <-done, "a cancelled request gets no hold")

	got, waited := u.hold(context.Background(), "ou-acme", "scan-1", 10*time.Millisecond)
	assert.Nil(t, got, "a wait that is over gets no hold")
	assert.True(t, waited)

	assert.Same(t, h, u.orgs["ou-acme"], "the hold in flight is kept")
	u.release("ou-acme", h)
	assert.Empty(t, u.orgs)
	h, waited = u.hold(context.Background(), "ou-acme", "scan-1", time.Minute)
	assert.NotNil(t, h, "the organization can be held again")
	assert.False(t, waited)
}

// A publish whose request ends while it waits is answered busy, holds no
// slot and counts nothing.
func TestShadowUploads_RetryWhoseRequestEndsGivesUp(t *testing.T) {
	scanClientInTest(t)
	svc := &orgUploadService{started: make(chan struct{}), release: make(chan struct{})}
	c := &shadowAgentController{svc: svc, uploads: make(chan struct{}, 2), orgUploads: newShadowOrgUploads()}
	scanID := uuid.NewString()
	held := make(chan *httptest.ResponseRecorder)
	go func() {
		w := httptest.NewRecorder()
		c.PublishScanResults(w, publishToScan("/results", scanID, "ou-acme", `{"complete":true}`))
		held <- w
	}()
	<-svc.started

	r := publishToScan("/results", scanID, "ou-acme", `{"complete":true}`)
	ctx, cancel := context.WithTimeout(r.Context(), 50*time.Millisecond)
	defer cancel()
	w := httptest.NewRecorder()
	c.PublishScanResults(w, r.WithContext(ctx))
	assert.Equal(t, http.StatusServiceUnavailable, w.Code, w.Body.String())
	assert.Len(t, c.uploads, 1, "only the first publish holds a slot")
	assert.Equal(t, []string{"ou-acme"}, svc.counted)

	close(svc.release)
	assert.Equal(t, http.StatusOK, (<-held).Code)
	assert.Empty(t, c.uploads)
	assert.Empty(t, c.orgUploads.orgs)
}

// An upload without an organization is refused, holds nothing and counts
// nothing: every such upload would otherwise share one hold.
func TestShadowUploads_RefuseAnUploadWithoutAnOrganization(t *testing.T) {
	svc := &uploadCountService{}
	c := &shadowAgentController{svc: svc, uploads: make(chan struct{}, 1), orgUploads: newShadowOrgUploads()}
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"complete":true}`))
	r.SetPathValue(PathParamShadowScanID, uuid.NewString())
	c.UploadScanResults(w, r)
	assert.Equal(t, http.StatusInternalServerError, w.Code, w.Body.String())
	assert.Empty(t, svc.counted)
	assert.Empty(t, c.uploads)
	assert.Empty(t, c.orgUploads.orgs)
}

// A count that panics gives the slot and the organization hold back.
func TestShadowUploads_CountPanicGivesTheSlotBack(t *testing.T) {
	c := &shadowAgentController{uploads: make(chan struct{}, 1), orgUploads: newShadowOrgUploads()}
	w := httptest.NewRecorder()
	r := withOrg(httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{}`)), "ou-acme")
	assert.Panics(t, func() {
		_, _ = c.startUpload(w, r, "ou-acme", "", maxShadowPublishBodyBytes, time.Now().Add(time.Minute),
			func() error { panic("count failed") })
	})
	assert.Empty(t, c.uploads)
	assert.Empty(t, c.orgUploads.orgs)
}

// The other JSON routes read at most 1 MiB of body.
func TestShadowRequests_BodyLimit(t *testing.T) {
	big := `{"name":"` + strings.Repeat("a", maxShadowRequestBodyBytes) + `"}`
	id := uuid.NewString()
	routes := map[string]func(c ShadowAgentController, w http.ResponseWriter, r *http.Request){
		"create connection": func(c ShadowAgentController, w http.ResponseWriter, r *http.Request) {
			c.CreateConnection(w, r)
		},
		"update connection": func(c ShadowAgentController, w http.ResponseWriter, r *http.Request) {
			r.SetPathValue(PathParamShadowConnectionID, id)
			c.UpdateConnection(w, r)
		},
		"runner scan": func(c ShadowAgentController, w http.ResponseWriter, r *http.Request) {
			r.SetPathValue(PathParamShadowConnectionID, id)
			c.CreateRunnerScan(w, r)
		},
		"start scan": func(c ShadowAgentController, w http.ResponseWriter, r *http.Request) { c.CreateScan(w, r) },
		"test unsaved connection": func(c ShadowAgentController, w http.ResponseWriter, r *http.Request) {
			c.TestConnectionDraft(w, r)
		},
		"onboarding": func(c ShadowAgentController, w http.ResponseWriter, r *http.Request) {
			r.SetPathValue(PathParamShadowFindingID, id)
			c.OnboardFinding(w, r)
		},
	}
	for name, serve := range routes {
		t.Run(name, func(t *testing.T) {
			w := httptest.NewRecorder()
			// The service is never reached: calling it would panic.
			serve(NewShadowAgentController(nil), w, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(big)))
			assert.Equal(t, http.StatusRequestEntityTooLarge, w.Code)

			w = httptest.NewRecorder()
			padded := `{"name":"a"}` + strings.Repeat(" ", maxShadowRequestBodyBytes)
			serve(NewShadowAgentController(nil), w, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(padded)))
			assert.Equal(t, http.StatusRequestEntityTooLarge, w.Code, "the limit counts the bytes after the value too")

			w = httptest.NewRecorder()
			serve(NewShadowAgentController(nil), w, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{`)))
			assert.Equal(t, http.StatusBadRequest, w.Code)
		})
	}
}

// A busy answer reads past a large body first: the server would otherwise
// close the connection under it, and a client that sends its whole body
// before reading the answer, as the scan command does, would never see the
// 503 or its Retry-After.
func TestShadowUploads_BusyAnswerReachesAClientSendingALargeBody(t *testing.T) {
	scanClientInTest(t)
	c := &shadowAgentController{
		svc: &uploadCountService{}, uploads: make(chan struct{}, 1), orgUploads: newShadowOrgUploads(),
	}
	c.uploads <- struct{}{}
	results := `{"complete":true,"scannedRepositories":["` + strings.Repeat("a", 6<<20) + `"]}`
	file, ct := multipartBody(t, map[string][]byte{"file": bytes.Repeat([]byte("a,A\n"), 1<<20)}, "agents.csv")
	routes := map[string]struct {
		serve       http.HandlerFunc
		body        []byte
		contentType string
	}{
		"publish": {func(w http.ResponseWriter, r *http.Request) {
			r.SetPathValue(PathParamShadowScanID, uuid.NewString())
			c.PublishScanResults(w, withScanToken(r, "ou-acme"))
		}, []byte(results), "application/json"},
		"upload": {func(w http.ResponseWriter, r *http.Request) {
			r.SetPathValue(PathParamShadowScanID, uuid.NewString())
			c.UploadScanResults(w, withOrg(r, "ou-acme"))
		}, []byte(results), "application/json"},
		"inventory": {func(w http.ResponseWriter, r *http.Request) {
			r.SetPathValue(PathParamShadowConnectionID, uuid.NewString())
			c.UploadInventory(w, withOrg(r, "ou-acme"))
		}, file.Bytes(), ct},
	}
	for name, route := range routes {
		t.Run(name, func(t *testing.T) {
			require.Greater(t, len(route.body), 1<<20, "well past what the server reads by itself")
			srv := httptest.NewServer(route.serve)
			defer srv.Close()
			conn, err := net.Dial("tcp", srv.Listener.Addr().String())
			require.NoError(t, err)
			defer func() { _ = conn.Close() }()
			req, err := http.NewRequest(http.MethodPost, srv.URL, bytes.NewReader(route.body))
			require.NoError(t, err)
			req.Header.Set("Content-Type", route.contentType)
			require.NoError(t, req.Write(conn), "the whole body is sent before the answer is read")
			resp, err := http.ReadResponse(bufio.NewReader(conn), req)
			require.NoError(t, err)
			defer func() { _ = resp.Body.Close() }()
			assert.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)
			assert.Equal(t, "30", resp.Header.Get("Retry-After"))
		})
	}
}

// Results refused for a limit before the end of their body still give the
// client the refusal: the rest of the body is read first.
func TestShadowScanResults_LimitRefusalReachesAClientSendingALargeBody(t *testing.T) {
	scanClientInTest(t)
	body := `{"scannedRepositories":[` + strings.TrimSuffix(strings.Repeat(`"r",`, 5001), ",") +
		`],"note":"` + strings.Repeat("a", 6<<20) + `"}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.SetPathValue(PathParamShadowScanID, uuid.NewString())
		// Only the upload is counted: any other call would panic.
		NewShadowAgentController(&uploadCountService{}).PublishScanResults(w, withScanToken(r, "ou-acme"))
	}))
	defer srv.Close()
	conn, err := net.Dial("tcp", srv.Listener.Addr().String())
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()
	req, err := http.NewRequest(http.MethodPost, srv.URL, strings.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	require.NoError(t, req.Write(conn), "the whole body is sent before the answer is read")
	resp, err := http.ReadResponse(bufio.NewReader(conn), req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	msg, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Contains(t, string(msg), "These results list 5001 scanned repositories.")
}

// Results refused before the end of a body that is also over the size limit
// are refused as too large, as before the body was read one agent at a time.
// Within the limit they keep their own 400.
func TestShadowScanResults_RefusalOfABodyOverTheSizeLimitIs413(t *testing.T) {
	scanClientInTest(t)
	overLimit := strings.Repeat(" ", maxShadowPublishBodyBytes)
	repos := `{"scannedRepositories":[` + strings.TrimSuffix(strings.Repeat(`"r",`, 5001), ",") + `]}`
	cases := map[string]struct {
		body string
		want int
	}{
		"limit refusal":            {repos + overLimit, http.StatusRequestEntityTooLarge},
		"trailing data":            {`{}x` + overLimit, http.StatusRequestEntityTooLarge},
		"invalid JSON":             {`{"complete":tru` + overLimit, http.StatusRequestEntityTooLarge},
		"limit refusal, in limit":  {repos, http.StatusBadRequest},
		"trailing data, in limit":  {`{}x`, http.StatusBadRequest},
		"invalid JSON, in limit":   {`{"complete":tru`, http.StatusBadRequest},
		"over the limit, no error": {`{"note":"` + overLimit + `"}`, http.StatusRequestEntityTooLarge},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(tc.body))
			r.SetPathValue(PathParamShadowScanID, uuid.NewString())
			w := httptest.NewRecorder()
			// Only the upload is counted: any other call would panic.
			NewShadowAgentController(&uploadCountService{}).PublishScanResults(w, withScanToken(r, "ou-acme"))
			assert.Equal(t, tc.want, w.Code)
		})
	}
}

// A request gives its slot back however it ends: a bad body, an error from
// the service, or success.
func TestShadowUploads_EveryAnswerGivesTheSlotBack(t *testing.T) {
	scanClientInTest(t)
	failed := errors.New("the database is down")
	inventory := func(file []byte) *http.Request {
		body, ct := multipartBody(t, map[string][]byte{"file": file}, "agents.csv")
		id := uuid.NewString()
		r := httptest.NewRequest(http.MethodPost, "/orgs/acme/shadow-agents/connections/"+id+"/inventory", body)
		r.Header.Set("Content-Type", ct)
		r.SetPathValue(PathParamShadowConnectionID, id)
		return r.WithContext(middleware.WithResolvedOrg(r.Context(), middleware.ResolvedOrg{OUID: "ou-acme"}))
	}
	publish := func(body string) *http.Request {
		scanID := uuid.NewString()
		r := httptest.NewRequest(http.MethodPost, "/shadow-agent-publisher/scans/"+scanID+"/results",
			strings.NewReader(body))
		r.SetPathValue(PathParamShadowScanID, scanID)
		return withScanToken(r, "ou-acme")
	}
	cases := map[string]struct {
		serve func(c *shadowAgentController, w http.ResponseWriter)
		want  int
	}{
		"publish, bad body": {func(c *shadowAgentController, w http.ResponseWriter) {
			c.svc = &publishScanService{}
			c.PublishScanResults(w, publish(`{"complete":true}]`))
		}, http.StatusBadRequest},
		"publish, service error": {func(c *shadowAgentController, w http.ResponseWriter) {
			c.svc = &publishScanService{err: failed}
			c.PublishScanResults(w, publish(`{"complete":true}`))
		}, http.StatusInternalServerError},
		"upload, bad body": {func(c *shadowAgentController, w http.ResponseWriter) {
			c.svc = &uploadScanService{}
			c.UploadScanResults(w, orgScanRequest("/results", uuid.NewString(), `{"complete":`))
		}, http.StatusBadRequest},
		"upload, service error": {func(c *shadowAgentController, w http.ResponseWriter) {
			c.svc = &uploadScanService{err: failed}
			c.UploadScanResults(w, orgScanRequest("/results", uuid.NewString(), `{"complete":true}`))
		}, http.StatusInternalServerError},
		"inventory, no file": {func(c *shadowAgentController, w http.ResponseWriter) {
			c.svc = &inventoryService{}
			r := inventory(nil)
			r.Header.Set("Content-Type", "text/plain")
			c.UploadInventory(w, r)
		}, http.StatusBadRequest},
		"inventory, service error": {func(c *shadowAgentController, w http.ResponseWriter) {
			c.svc = &inventoryService{err: failed}
			c.UploadInventory(w, inventory([]byte("id,name\na,A\n")))
		}, http.StatusInternalServerError},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			c := &shadowAgentController{uploads: make(chan struct{}, 1), orgUploads: newShadowOrgUploads()}
			w := httptest.NewRecorder()
			tc.serve(c, w)
			assert.Equal(t, tc.want, w.Code, w.Body.String())
			assert.Empty(t, c.uploads, "the slot was given back")
		})
	}
}

func postScanResultParts(
	t *testing.T, svc services.ShadowAgentService, scanID, body string,
) *httptest.ResponseRecorder {
	t.Helper()
	scanClientInTest(t)
	r := httptest.NewRequest(http.MethodPost, "/shadow-agent-publisher/scans/"+scanID+"/result-parts",
		strings.NewReader(body))
	r.SetPathValue(PathParamShadowScanID, scanID)
	w := httptest.NewRecorder()
	NewShadowAgentController(svc).PublishScanResultParts(w, withScanToken(r, "ou-acme"))
	return w
}

// The parts route takes only a part: the part fields are required, and the
// body is read with the publish's decoder and limits.
func TestShadowPublishScanResultParts(t *testing.T) {
	id := uuid.NewString()
	for name, body := range map[string]string{
		"no part fields":    `{"complete":true}`,
		"part alone":        `{"part":1}`,
		"no resultsId":      `{"part":1,"parts":2}`,
		"a null resultsId":  `{"part":1,"parts":2,"resultsId":null}`,
		"part as a string":  `{"part":"1","parts":2,"resultsId":"r"}`,
		"part as a decimal": `{"part":1.5,"parts":2,"resultsId":"r"}`,
	} {
		t.Run(name, func(t *testing.T) {
			svc := &publishScanService{}
			w := postScanResultParts(t, svc, id, body)
			assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
			assert.False(t, svc.called)
		})
	}

	svc := &publishScanService{}
	body := `{"part":2,"parts":3,"resultsId":"run-1","complete":true,"scannedRepositories":["a"],"agents":[]}`
	w := postScanResultParts(t, svc, id, body)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.True(t, svc.called)
	assert.Equal(t, 2, *svc.req.Part)
	assert.Equal(t, 3, *svc.req.Parts)
	assert.Equal(t, "run-1", *svc.req.ResultsID)
	want := sha256.Sum256([]byte(body))
	assert.Equal(t, want[:], svc.sum)

	// The results route and the console upload take a part too.
	svc = &publishScanService{}
	require.Equal(t, http.StatusOK, postScanResults(t, svc, id, body).Code)
	assert.Equal(t, 2, *svc.req.Part)
	upload := &uploadScanService{}
	require.Equal(t, http.StatusOK, uploadScanResults(upload, id, body).Code)
	assert.Equal(t, 2, *upload.req.Part)

	// The publish's body limit.
	svc = &publishScanService{}
	big := `{"part":1,"parts":1,"resultsId":"r","scannedRepositories":["` +
		strings.Repeat("a", maxShadowPublishBodyBytes) + `"]}`
	w = postScanResultParts(t, svc, id, big)
	assert.Equal(t, http.StatusRequestEntityTooLarge, w.Code)
	assert.False(t, svc.called)
}

func TestShadowPublishScanResultParts_Refusals(t *testing.T) {
	body := `{"part":1,"parts":2,"resultsId":"r","complete":true}`
	cases := []struct {
		err  error
		code int
	}{
		{
			&utils.ShadowScanPartError{Sentinel: utils.ErrShadowScanPartMismatch, Message: "These results are from another run."},
			http.StatusBadRequest,
		},
		{
			&utils.ShadowScanPartError{Sentinel: utils.ErrShadowScanPartConflict, Message: "Part 1 of this scan was already uploaded."},
			http.StatusConflict,
		},
		{utils.ErrShadowScanTokenNotForScan, http.StatusForbidden},
		{utils.ErrShadowScanNotPending, http.StatusConflict},
	}
	for _, tc := range cases {
		w := postScanResultParts(t, &publishScanService{err: tc.err}, uuid.NewString(), body)
		assert.Equal(t, tc.code, w.Code, tc.err.Error())
		var part *utils.ShadowScanPartError
		if errors.As(tc.err, &part) {
			assert.Contains(t, w.Body.String(), part.Message, "the plain message reaches the user")
		}
	}
}

func TestShadowRetryAfterSeconds(t *testing.T) {
	for d, want := range map[time.Duration]int{
		0: 1, time.Nanosecond: 1, time.Second: 1, time.Second + time.Nanosecond: 2, time.Hour: 3600,
	} {
		assert.Equal(t, want, shadowRetryAfterSeconds(d), d.String())
	}
}

// scanClientInTest sets the scan client for one test, so a request with
// publishWithScanToken has a scan token.
func scanClientInTest(t *testing.T) {
	t.Helper()
	cfg := config.GetConfig()
	prevScanClient, prevIDPClient := cfg.ShadowRunner.ClientID, cfg.IDP.ClientID
	t.Cleanup(func() { cfg.ShadowRunner.ClientID, cfg.IDP.ClientID = prevScanClient, prevIDPClient })
	cfg.ShadowRunner.ClientID, cfg.IDP.ClientID = "amp-shadow-scan-client", "amp-api-client"
}

// publishWithScanToken is a publish to path ("/results" or "/result-parts")
// of a new scan, with a scan token of ouID.
func publishWithScanToken(path, ouID, body string) *http.Request {
	return publishToScan(path, uuid.NewString(), ouID, body)
}

// publishToScan is a publish to path of scanID, with a scan token of ouID.
func publishToScan(path, scanID, ouID, body string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/shadow-agent-publisher/scans/"+scanID+path, strings.NewReader(body))
	r.SetPathValue(PathParamShadowScanID, scanID)
	return withScanToken(r, ouID)
}

// withOrg gives r the resolved organization ouID of a signed-in user.
func withOrg(r *http.Request, ouID string) *http.Request {
	return r.WithContext(middleware.WithResolvedOrg(r.Context(), middleware.ResolvedOrg{OUID: ouID}))
}

// withScanToken gives r a scan token of ouID, scanTokenOf(ouID). The test
// calls scanClientInTest.
func withScanToken(r *http.Request, ouID string) *http.Request {
	ctx := jwtassertion.ContextWithJWT(r.Context(), scanTokenOf(ouID))
	return r.WithContext(jwtassertion.ContextWithTokenClaims(ctx, &jwtassertion.TokenClaims{
		ClientID: "amp-shadow-scan-client", Scope: "amp:shadow-agent:publish", OuId: ouID,
	}))
}

// scanTokenOf is the raw scan token withScanToken gives a request of ouID.
func scanTokenOf(ouID string) string { return "scan-token-" + ouID }

// uploadCountService answers the upload counts only, with err, and records
// the organization counted, and answers the scan token check with tokenErr.
// Any other call panics.
type uploadCountService struct {
	services.ShadowAgentService
	err      error
	tokenErr error
	counted  []string
}

func (s *uploadCountService) CheckRunnerScanToken(context.Context, string, uuid.UUID) error {
	return s.tokenErr
}

func (s *uploadCountService) CountInventoryUpload(ouID string) error {
	s.counted = append(s.counted, "inventory:"+ouID)
	return s.err
}

func (s *uploadCountService) CountResultUpload(ouID string) error {
	s.counted = append(s.counted, "results:"+ouID)
	return s.err
}

// createScanService answers CreateScan only, with err.
type createScanService struct {
	services.ShadowAgentService
	err error
}

func (s *createScanService) CreateScan(context.Context, string, []uuid.UUID) (*models.ShadowScan, error) {
	return nil, s.err
}

// Scan now over its organization's hourly limit is refused with 429, the
// limit's message and Retry-After in whole seconds.
func TestShadowCreateScan_OverTheHourlyLimitIs429(t *testing.T) {
	msg := "This organization started 10 scans in the last hour, the most it can. Try again after 11:00 UTC."
	svc := &createScanService{err: &utils.ShadowLimitError{
		Sentinel: utils.ErrShadowScanLimit, Message: msg, RetryAfter: 90*time.Second + time.Millisecond,
	}}
	r := httptest.NewRequest(http.MethodPost, "/orgs/acme/shadow-agents/scans", strings.NewReader(`{}`))
	r = r.WithContext(middleware.WithResolvedOrg(r.Context(), middleware.ResolvedOrg{OUID: "ou-acme"}))
	w := httptest.NewRecorder()
	NewShadowAgentController(svc).CreateScan(w, r)
	assert.Equal(t, http.StatusTooManyRequests, w.Code, w.Body.String())
	assert.Equal(t, msg, errorMessage(t, w))
	assert.Equal(t, "91", w.Header().Get("Retry-After"))
}

// An upload over its organization's hourly limit is refused with 429 and the
// limit's message before the body is read, and gives its upload slot back;
// the publisher routes count against the scan token's organization.
func TestShadowUploads_OverTheHourlyLimitIs429(t *testing.T) {
	scanClientInTest(t)
	publish := func(path string) *http.Request {
		return publishWithScanToken(path, "ou-scan", `{"complete":`)
	}
	resultsMsg := "This organization uploaded 30 scan results in the last hour, the most it can. " +
		"Try again after 14:05 UTC."
	inventoryMsg := "This organization uploaded 10 inventory files in the last hour, the most it can. " +
		"Try again after 14:05 UTC."
	results := &utils.ShadowLimitError{
		Sentinel: utils.ErrShadowResultUploadLimit, Message: resultsMsg,
		RetryAfter: 90*time.Second + time.Millisecond,
	}
	inventory := &utils.ShadowLimitError{
		Sentinel: utils.ErrShadowInventoryUploadLimit, Message: inventoryMsg,
		RetryAfter: 90*time.Second + time.Millisecond,
	}
	cases := map[string]struct {
		err     error
		serve   func(c *shadowAgentController, w http.ResponseWriter)
		counted string
		msg     string
	}{
		"publish": {results, func(c *shadowAgentController, w http.ResponseWriter) {
			c.PublishScanResults(w, publish("/results"))
		}, "results:ou-scan", resultsMsg},
		"publish part": {results, func(c *shadowAgentController, w http.ResponseWriter) {
			c.PublishScanResultParts(w, publish("/result-parts"))
		}, "results:ou-scan", resultsMsg},
		"console upload": {results, func(c *shadowAgentController, w http.ResponseWriter) {
			c.UploadScanResults(w, orgScanRequest("/results", uuid.NewString(), `{"complete":`))
		}, "results:ou-acme", resultsMsg},
		"inventory": {inventory, func(c *shadowAgentController, w http.ResponseWriter) {
			id := uuid.NewString()
			r := httptest.NewRequest(http.MethodPost, "/orgs/acme/shadow-agents/connections/"+id+"/inventory",
				strings.NewReader("not multipart"))
			r.SetPathValue(PathParamShadowConnectionID, id)
			c.UploadInventory(w, r.WithContext(middleware.WithResolvedOrg(r.Context(),
				middleware.ResolvedOrg{OUID: "ou-acme"})))
		}, "inventory:ou-acme", inventoryMsg},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			svc := &uploadCountService{err: tc.err}
			c := &shadowAgentController{svc: svc, uploads: make(chan struct{}, 1), orgUploads: newShadowOrgUploads()}
			w := httptest.NewRecorder()
			tc.serve(c, w)
			assert.Equal(t, http.StatusTooManyRequests, w.Code, w.Body.String())
			assert.Equal(t, tc.msg, errorMessage(t, w))
			assert.Equal(t, "91", w.Header().Get("Retry-After"), "whole seconds until the hour is over, rounded up")
			assert.Equal(t, []string{tc.counted}, svc.counted)
			assert.Empty(t, c.uploads, "the slot was given back")

			// A busy server answers 503 and counts nothing.
			svc.counted = nil
			c.uploads <- struct{}{}
			w = httptest.NewRecorder()
			tc.serve(c, w)
			assert.Equal(t, http.StatusServiceUnavailable, w.Code, w.Body.String())
			assert.Empty(t, svc.counted, "an upload answered as busy does not count")
		})
	}
}

// A console upload, a publish and a part with a scan token share their
// organization's results count, and every attempt counts, even one refused
// as invalid.
func TestShadowUploads_ConsoleAndPublishShareTheResultsCount(t *testing.T) {
	scanClientInTest(t)
	cfg := config.GetConfig()
	prev := cfg.ShadowAgentsResultUploadsPerHour
	t.Cleanup(func() { cfg.ShadowAgentsResultUploadsPerHour = prev })
	cfg.ShadowAgentsResultUploadsPerHour = 3
	// The bodies are invalid, so the repository is reached only for the scan
	// token check, which every scan passes.
	repo := &repomocks.ShadowAgentRepositoryMock{
		GetScanTokenSHA256Func: func(_ context.Context, ouID string, _ uuid.UUID) ([]byte, error) {
			sum := sha256.Sum256([]byte(scanTokenOf(ouID)))
			return sum[:], nil
		},
	}
	svc := services.NewShadowAgentService(repo, services.ShadowConnectors{},
		nil, nil, slog.New(slog.DiscardHandler))
	c := NewShadowAgentController(svc)
	serve := func(serve http.HandlerFunc, r *http.Request) int {
		w := httptest.NewRecorder()
		serve(w, r)
		return w.Code
	}
	assert.Equal(t, http.StatusBadRequest, serve(c.UploadScanResults,
		orgScanRequest("/results", uuid.NewString(), `{"complete":`)))
	assert.Equal(t, http.StatusBadRequest, serve(c.PublishScanResults,
		publishWithScanToken("/results", "ou-acme", `{"complete":`)))
	assert.Equal(t, http.StatusBadRequest, serve(c.PublishScanResultParts,
		publishWithScanToken("/result-parts", "ou-acme", `{"complete":`)))
	assert.Equal(t, http.StatusTooManyRequests, serve(c.UploadScanResults,
		orgScanRequest("/results", uuid.NewString(), `{"complete":`)))
	assert.Equal(t, http.StatusTooManyRequests, serve(c.PublishScanResults,
		publishWithScanToken("/results", "ou-acme", `{"complete":`)))
	assert.Equal(t, http.StatusBadRequest, serve(c.PublishScanResults,
		publishWithScanToken("/results", "ou-other", `{"complete":`)), "another organization has its own count")
}

// An upload refused at the stored agents cap is a conflict (409), not a
// wait (429), with the cap's message.
func TestShadowUploads_StoredAgentsCapIs409(t *testing.T) {
	scanClientInTest(t)
	msg := "This organization stores 50,000 discovered agents, the most it can. Delete the agents it no longer " +
		"needs in Unmanaged agents, or delete a source and its agents in Sources, then upload again."
	capErr := &utils.ShadowLimitError{Sentinel: utils.ErrShadowStoredAgentsLimit, Message: msg}
	results := `{"complete":true,"scannedRepositories":["a"]}`
	cases := map[string]func() *httptest.ResponseRecorder{
		"publish": func() *httptest.ResponseRecorder {
			w := httptest.NewRecorder()
			NewShadowAgentController(&publishScanService{err: capErr}).PublishScanResults(w,
				publishWithScanToken("/results", "ou-scan", results))
			return w
		},
		"console upload": func() *httptest.ResponseRecorder {
			return uploadScanResults(&uploadScanService{err: capErr}, uuid.NewString(), results)
		},
		"inventory": func() *httptest.ResponseRecorder {
			body, ct := multipartBody(t, map[string][]byte{"file": []byte("id,name\na,A\n")}, "agents.csv")
			return postInventory(&inventoryService{err: capErr}, body, ct)
		},
	}
	for name, serve := range cases {
		t.Run(name, func(t *testing.T) {
			w := serve()
			assert.Equal(t, http.StatusConflict, w.Code, w.Body.String())
			assert.Equal(t, msg, errorMessage(t, w))
			assert.Empty(t, w.Header().Get("Retry-After"), "waiting does not help")
		})
	}
}

// An upload has 10 seconds, then the time its bytes take at 64 KiB/s, and
// never past the read deadline of the whole body.
func TestShadowUploadReadDeadline(t *testing.T) {
	start := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	limit := start.Add(2 * time.Minute)
	for read, want := range map[int64]time.Duration{
		0:        10 * time.Second,
		32 << 10: 10*time.Second + 500*time.Millisecond,
		64 << 10: 11 * time.Second,
		1 << 20:  26 * time.Second,
		7 << 20:  2 * time.Minute, // 122 seconds, past the body's deadline
		8 << 20:  2 * time.Minute,
	} {
		assert.Equal(t, start.Add(want), shadowUploadReadDeadline(start, read, limit), read)
	}
}

// slowBody sends data, then fails as a read past the connection's read
// deadline does.
type slowBody struct {
	data []byte
}

func (b *slowBody) Read(p []byte) (int, error) {
	if len(b.data) == 0 {
		return 0, fmt.Errorf("read tcp 127.0.0.1:9000: %w", os.ErrDeadlineExceeded)
	}
	n := copy(p, b.data[:min(len(b.data), 1000)])
	b.data = b.data[n:]
	return n, nil
}

func (b *slowBody) Close() error { return nil }

// The body moves the read deadline as bytes arrive, and a read that fails at
// that deadline fails as too slow. One that fails at the deadline of the
// whole body keeps its error.
func TestShadowRateBody(t *testing.T) {
	start := time.Now()
	limit := start.Add(2 * time.Minute)
	var set []time.Time
	b := &shadowRateBody{
		ReadCloser: &slowBody{data: make([]byte, 64<<10)}, start: start, limit: limit,
		setReadDeadline: func(at time.Time) error { set = append(set, at); return nil },
	}
	b.moveDeadline()
	_, err := io.ReadAll(b)
	require.ErrorIs(t, err, errShadowUploadTooSlow)
	require.ErrorIs(t, err, os.ErrDeadlineExceeded)
	assert.Equal(t, start.Add(10*time.Second), set[0])
	assert.Equal(t, start.Add(11*time.Second), set[len(set)-1], "64 KiB read: one more second")
	for i := 1; i < len(set); i++ {
		assert.False(t, set[i].Before(set[i-1]), "the deadline only moves later")
	}

	// At the end of the body the read deadline goes back to the deadline of
	// the whole body, and stays there.
	set = nil
	done := &shadowRateBody{
		ReadCloser: io.NopCloser(bytes.NewReader(make([]byte, 1000))), start: start, limit: limit,
		setReadDeadline: func(at time.Time) error { set = append(set, at); return nil },
	}
	data, err := io.ReadAll(done)
	require.NoError(t, err)
	assert.Len(t, data, 1000)
	assert.Equal(t, limit, set[len(set)-1])
	n := len(set)
	_, err = done.Read(make([]byte, 10))
	assert.ErrorIs(t, err, io.EOF)
	assert.Len(t, set, n, "not moved after the end")

	atLimit := &shadowRateBody{
		ReadCloser: &slowBody{data: []byte("x")}, start: start, limit: start.Add(5 * time.Second),
		setReadDeadline: func(time.Time) error { return nil },
	}
	atLimit.moveDeadline()
	_, err = io.ReadAll(atLimit)
	require.ErrorIs(t, err, os.ErrDeadlineExceeded)
	assert.NotErrorIs(t, err, errShadowUploadTooSlow)

	// A writer that cannot set deadlines keeps the server's, so a read that
	// fails at a deadline keeps its error.
	w := httptest.NewRecorder()
	notSet := newShadowRateBody(w, &slowBody{data: make([]byte, 64<<10)}, start, limit)
	_, err = io.ReadAll(notSet)
	require.ErrorIs(t, err, os.ErrDeadlineExceeded)
	assert.NotErrorIs(t, err, errShadowUploadTooSlow)
}

// An upload that sends too slowly is answered 408 with a short message, and
// gives its slot and organization hold back at once. Other body errors keep
// their answers.
func TestShadowUploads_TooSlowIs408(t *testing.T) {
	scanClientInTest(t)
	file, ct := multipartBody(t, map[string][]byte{"file": bytes.Repeat([]byte("a,A\n"), 1000)}, "agents.csv")
	routes := map[string]struct {
		body  []byte
		serve func(c *shadowAgentController, w http.ResponseWriter, body io.ReadCloser) bool
	}{
		"publish": {[]byte(`{"complete":true,"agents":[{"externalId":"e"`), func(
			c *shadowAgentController, w http.ResponseWriter, body io.ReadCloser,
		) bool {
			svc := &publishScanService{}
			c.svc = svc
			r := publishWithScanToken("/results", "ou-acme", "")
			r.Body = body
			c.PublishScanResults(w, r)
			return svc.called
		}},
		"console upload": {[]byte(`{"complete":true,"scannedRepositories":["a"`), func(
			c *shadowAgentController, w http.ResponseWriter, body io.ReadCloser,
		) bool {
			svc := &uploadScanService{}
			c.svc = svc
			r := orgScanRequest("/results", uuid.NewString(), "")
			r.Body = body
			c.UploadScanResults(w, r)
			return svc.called
		}},
		"inventory": {file.Bytes()[:file.Len()/2], func(
			c *shadowAgentController, w http.ResponseWriter, body io.ReadCloser,
		) bool {
			svc := &inventoryService{}
			c.svc = svc
			id := uuid.NewString()
			r := httptest.NewRequest(http.MethodPost, "/orgs/acme/shadow-agents/connections/"+id+"/inventory", body)
			r.Header.Set("Content-Type", ct)
			r.SetPathValue(PathParamShadowConnectionID, id)
			c.UploadInventory(w, withOrg(r, "ou-acme"))
			return svc.called
		}},
	}
	for name, route := range routes {
		t.Run(name, func(t *testing.T) {
			c := &shadowAgentController{uploads: make(chan struct{}, 1), orgUploads: newShadowOrgUploads()}
			// The server's connection writer can set the read deadline the
			// body moves.
			w := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
			called := route.serve(c, w, &slowBody{data: route.body})
			assert.False(t, called)
			assert.Equal(t, http.StatusRequestTimeout, w.Code, w.Body.String())
			assert.Equal(t, "The upload was sent too slowly; try again on a faster connection, "+
				"or upload the file in the console", errorMessage(t, w.ResponseRecorder))
			assert.Empty(t, c.uploads, "the slot was given back")
			assert.Empty(t, c.orgUploads.orgs, "and the organization hold")

			// A body that ends early is answered as before.
			w = &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
			route.serve(c, w, io.NopCloser(bytes.NewReader(route.body)))
			assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
		})
	}
}
