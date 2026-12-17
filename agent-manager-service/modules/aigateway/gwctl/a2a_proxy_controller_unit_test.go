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

package gwctl

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwutil"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/middleware"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsvc"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// proxyServiceStub stands in for the proxy service; the hooks are nil, so calling one would panic.
type proxyServiceStub struct {
	gwsvc.A2AProxyHooks
	GetFunc  func(ctx context.Context, ouID, projectName, agentName, envName string) (*gwmodels.A2AProxyStatus, error)
	ListFunc func(ctx context.Context, ouID, projectName, envName string, limit, offset int) ([]gwmodels.A2AProxyStatus, int, error)
	SetFunc  func(ctx context.Context, ouID, projectName, agentName, envName string, mode gwsvc.A2AProxyWrite, auth *gwmodels.A2AProxyAuthUpdate) error
}

func (s *proxyServiceStub) GetA2AProxy(ctx context.Context, ouID, projectName, agentName, envName string) (*gwmodels.A2AProxyStatus, error) {
	return s.GetFunc(ctx, ouID, projectName, agentName, envName)
}

func (s *proxyServiceStub) ListA2AProxies(ctx context.Context, ouID, projectName, envName string, limit, offset int) ([]gwmodels.A2AProxyStatus, int, error) {
	return s.ListFunc(ctx, ouID, projectName, envName, limit, offset)
}

func (s *proxyServiceStub) SetA2AProxy(
	ctx context.Context, ouID, projectName, agentName, envName string, mode gwsvc.A2AProxyWrite, auth *gwmodels.A2AProxyAuthUpdate,
) error {
	return s.SetFunc(ctx, ouID, projectName, agentName, envName, mode, auth)
}

func (s *proxyServiceStub) DeleteA2AProxy(context.Context, string, string, string, string) error {
	panic("not used")
}

func (s *proxyServiceStub) RefreshA2AProxy(context.Context, string, string, string, string) error {
	panic("not used")
}

// agentEnvRequest targets resource under the checkout/weather agent in a resolved org.
func agentEnvRequest(method, resource, body string) *http.Request {
	req := httptest.NewRequest(method, "/agents/weather/"+resource+"?project=checkout",
		strings.NewReader(body))
	req.SetPathValue(gwutil.PathParamAgentName, "weather")
	return withOrg(req)
}

// proxyRequest targets /a2a-proxies, or the weather proxy of the checkout project when item is set.
func proxyRequest(method string, item bool, body string) *http.Request {
	target := "/a2a-proxies"
	if item {
		target += "/weather?project=checkout"
	} else if method == http.MethodGet {
		target += "?project=checkout"
	}
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if item {
		req.SetPathValue(gwutil.PathParamProxyName, "weather")
	}
	return withOrg(req)
}

func withOrg(req *http.Request) *http.Request {
	return req.WithContext(modkit.WithOrgID(middleware.WithResolvedOrg(req.Context(), middleware.ResolvedOrg{OUID: "ou-org"}), "ou-org"))
}

// a2aProxyBody is a document for the checkout/weather proxy with spec.upstream set to upstream ("" for none).
func a2aProxyBody(upstream string) string {
	spec := `"agent":"weather"`
	if upstream != "" {
		spec += `,"upstream":` + upstream
	}
	return `{"apiVersion":"ai-control-plane.choreolabs.com/v1","kind":"A2aProxy",` +
		`"metadata":{"name":"weather","annotations":{"ai-control-plane.choreolabs.com/project-id":"checkout"}},` +
		`"spec":{` + spec + `}}`
}

func weatherStatus() *gwmodels.A2AProxyStatus {
	return &gwmodels.A2AProxyStatus{
		AgentName: "weather", AgentDisplayName: "Weather",
		Status: gwmodels.DeploymentStatusFailed, StatusReason: "DEPLOYMENT_TIMEOUT", UpstreamAuthHeader: "X-Key",
		GatewayURL: "https://agents.example.com/weather",
	}
}

func getsWeather(context.Context, string, string, string, string) (*gwmodels.A2AProxyStatus, error) {
	return weatherStatus(), nil
}

// The document has no field the secret could leak through.
func TestGetA2AProxyReturnsTheHeaderButNoSecret(t *testing.T) {
	rec := httptest.NewRecorder()

	NewA2AProxyController(&proxyServiceStub{GetFunc: getsWeather}).GetA2AProxy(rec, proxyRequest(http.MethodGet, true, ""))

	require.Equal(t, http.StatusOK, rec.Code)
	var body map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	assert.Equal(t, "A2aProxy", body["kind"])
	assert.Equal(t, map[string]any{
		"agent": "weather", "displayName": "Weather", "protocol": "a2a",
		"upstream": map[string]any{"auth": map[string]any{"header": "X-Key"}},
	}, body["spec"])
	assert.Equal(t, map[string]any{
		"state": "FAILED", "reason": "DEPLOYMENT_TIMEOUT", "gatewayUrl": "https://agents.example.com/weather",
	}, body["status"])
}

func TestA2AProxyWritesKeepTheThreeAuthCasesApart(t *testing.T) {
	v := "v"
	cases := map[string]struct {
		upstream string
		want     *gwmodels.A2AProxyAuthUpdate
	}{
		"no upstream clears it":           {"", nil},
		"a header alone keeps the secret": {`{"auth":{"header":"X-Key"}}`, &gwmodels.A2AProxyAuthUpdate{Header: "X-Key"}},
		"a value replaces it":             {`{"auth":{"header":"X-Key","value":"v"}}`, &gwmodels.A2AProxyAuthUpdate{Header: "X-Key", Value: &v}},
	}
	for name, tc := range cases {
		for _, op := range []struct {
			name string
			item bool
			mode gwsvc.A2AProxyWrite
			code int
		}{
			{"create", false, gwsvc.A2AProxyCreate, http.StatusCreated},
			{"update", true, gwsvc.A2AProxyUpdate, http.StatusOK},
		} {
			t.Run(op.name+"/"+name, func(t *testing.T) {
				var got *gwmodels.A2AProxyAuthUpdate
				stub := &proxyServiceStub{GetFunc: getsWeather, SetFunc: func(
					_ context.Context, ouID, project, agent, _ string, mode gwsvc.A2AProxyWrite, auth *gwmodels.A2AProxyAuthUpdate,
				) error {
					assert.Equal(t, []string{"ou-org", "checkout", "weather"}, []string{ouID, project, agent})
					assert.Equal(t, op.mode, mode)
					got = auth
					return nil
				}}
				rec := httptest.NewRecorder()
				ctrl := NewA2AProxyController(stub)
				method := map[bool]string{false: http.MethodPost, true: http.MethodPut}[op.item]
				req := proxyRequest(method, op.item, a2aProxyBody(tc.upstream))
				if op.item {
					ctrl.UpdateA2AProxy(rec, req)
				} else {
					ctrl.CreateA2AProxy(rec, req)
				}
				require.Equal(t, op.code, rec.Code, rec.Body.String())
				assert.Equal(t, tc.want, got)
			})
		}
	}
}

func TestA2AProxyDocumentIsChecked(t *testing.T) {
	for name, body := range map[string]string{
		"wrong kind":        strings.Replace(a2aProxyBody(""), `"A2aProxy"`, `"McpProxy"`, 1),
		"no project":        strings.Replace(a2aProxyBody(""), `"ai-control-plane.choreolabs.com/project-id":"checkout"`, ``, 1),
		"agent is not name": strings.Replace(a2aProxyBody(""), `"agent":"weather"`, `"agent":"other"`, 1),
		"unknown protocol":  strings.Replace(a2aProxyBody(""), `"agent":"weather"`, `"agent":"weather","protocol":"mcp"`, 1),
		"not json":          `{`,
	} {
		t.Run(name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			NewA2AProxyController(&proxyServiceStub{}).CreateA2AProxy(rec, proxyRequest(http.MethodPost, false, body))
			assert.Equal(t, http.StatusBadRequest, rec.Code)
		})
	}
}

// A put names the proxy in its path; a document naming another is refused before the service runs.
func TestUpdateA2AProxyRefusesADocumentForAnotherProxy(t *testing.T) {
	body := strings.ReplaceAll(a2aProxyBody(""), `"weather"`, `"cart"`)
	rec := httptest.NewRecorder()

	NewA2AProxyController(&proxyServiceStub{}).UpdateA2AProxy(rec, proxyRequest(http.MethodPut, true, body))

	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestListA2AProxiesReturnsAPage(t *testing.T) {
	stub := &proxyServiceStub{ListFunc: func(_ context.Context, _, project, _ string, limit, offset int) ([]gwmodels.A2AProxyStatus, int, error) {
		assert.Equal(t, "checkout", project)
		assert.Equal(t, []int{20, 0}, []int{limit, offset})
		return []gwmodels.A2AProxyStatus{*weatherStatus()}, 3, nil
	}}
	rec := httptest.NewRecorder()

	NewA2AProxyController(stub).ListA2AProxies(rec, proxyRequest(http.MethodGet, false, ""))

	require.Equal(t, http.StatusOK, rec.Code)
	var body struct {
		Count      int              `json:"count"`
		List       []map[string]any `json:"list"`
		Pagination map[string]int   `json:"pagination"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	assert.Equal(t, 1, body.Count)
	assert.Equal(t, map[string]int{"limit": 20, "offset": 0, "total": 3}, body.Pagination)
	assert.Equal(t, "weather", body.List[0]["metadata"].(map[string]any)["name"])
}

func TestA2AProxyErrorsMapToStatusCodes(t *testing.T) {
	for sentinel, code := range map[error]int{
		gwerr.ErrEnvironmentNotProxied:          http.StatusNotFound,
		gwerr.ErrA2AProxyNeedsCardSource:        http.StatusConflict,
		gwerr.ErrA2AProxyExists:                 http.StatusConflict,
		gwerr.ErrA2ACardURLNotProxyable:         http.StatusBadRequest,
		gwerr.ErrA2AProxyUpstreamAuthNeedsHTTPS: http.StatusBadRequest,
		gwerr.ErrInvalidUpstreamAuth:            http.StatusBadRequest,
		gwerr.ErrA2AProxyAgentNotExternal:       http.StatusBadRequest,
		gwerr.ErrAgentNotA2A:                    http.StatusBadRequest,
		httpx.ErrForbidden:                      http.StatusForbidden,
	} {
		t.Run(sentinel.Error(), func(t *testing.T) {
			stub := &proxyServiceStub{SetFunc: func(context.Context, string, string, string, string, gwsvc.A2AProxyWrite, *gwmodels.A2AProxyAuthUpdate) error {
				return fmt.Errorf("wrapped: %w", sentinel)
			}}
			rec := httptest.NewRecorder()
			NewA2AProxyController(stub).CreateA2AProxy(rec, proxyRequest(http.MethodPost, false, a2aProxyBody("")))
			assert.Equal(t, code, rec.Code)
		})
	}
}

// projectScopes records the project a handler names for its audit record and its event.
type projectScopes struct{ audit, event string }

func (p *projectScopes) AuditDetail(string, any)                                    {}
func (p *projectScopes) AuditResource(string, string, string)                       {}
func (p *projectScopes) AuditEnvironment(string)                                    {}
func (p *projectScopes) AuditProject(name string)                                   { p.audit = name }
func (p *projectScopes) AuditInternalCaller(context.Context, modkit.InternalCaller) {}
func (p *projectScopes) EventEnvironment(string)                                    {}
func (p *projectScopes) EventProject(name string)                                   { p.event = name }
func (p *projectScopes) EventData(string, any)                                      {}
func (p *projectScopes) EventAlso(string, map[string]any)                           {}

// A create names its project only in the body, so the handler hands it to the audit record and the event.
func TestCreateA2AProxyNamesItsProjectForAuditAndEvents(t *testing.T) {
	scopes := &projectScopes{}
	req := proxyRequest(http.MethodPost, false, a2aProxyBody(""))
	ctx := modkit.WithEventScope(modkit.WithAuditScope(req.Context(), scopes), scopes)
	stub := &proxyServiceStub{GetFunc: getsWeather, SetFunc: func(
		context.Context, string, string, string, string, gwsvc.A2AProxyWrite, *gwmodels.A2AProxyAuthUpdate,
	) error {
		return nil
	}}
	rec := httptest.NewRecorder()

	NewA2AProxyController(stub).CreateA2AProxy(rec, req.WithContext(ctx))

	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	assert.Equal(t, projectScopes{audit: "checkout", event: "checkout"}, *scopes)
}

// A saved write is answered as saved when reading it back fails, so a retried create does not meet a 409.
func TestA2AProxyWriteAnswersWhenTheReadBackFails(t *testing.T) {
	stub := &proxyServiceStub{
		GetFunc: func(context.Context, string, string, string, string) (*gwmodels.A2AProxyStatus, error) {
			return nil, fmt.Errorf("gateway lookup failed")
		},
		SetFunc: func(context.Context, string, string, string, string, gwsvc.A2AProxyWrite, *gwmodels.A2AProxyAuthUpdate) error {
			return nil
		},
	}
	rec := httptest.NewRecorder()

	NewA2AProxyController(stub).CreateA2AProxy(rec,
		proxyRequest(http.MethodPost, false, a2aProxyBody(`{"auth":{"header":"X-Key","value":"secret"}}`)))

	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	assert.NotContains(t, rec.Body.String(), "secret")
	var body map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	assert.Nil(t, body["status"])
	assert.Equal(t, map[string]any{
		"agent": "weather", "protocol": "a2a", "upstream": map[string]any{"auth": map[string]any{"header": "X-Key"}},
	}, body["spec"])
}
