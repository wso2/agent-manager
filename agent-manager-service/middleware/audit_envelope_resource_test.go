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

package middleware

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
)

// serveRouted runs handler behind a real ServeMux, so path values are set as in
// production, and returns the one envelope event recorded.
func serveRouted(t *testing.T, pattern string, perm rbac.Permission, method, url, body string,
	handler http.HandlerFunc,
) audit.Event {
	t.Helper()
	rec := &captureRecorder{}
	meta := audit.NewRouteMeta(pattern, audit.ExtractPathParams(pattern), []rbac.Permission{perm})
	mux := http.NewServeMux()
	mux.HandleFunc(pattern, WithAudit(rec, meta)(handler))
	mux.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(method, url, strings.NewReader(body)))
	require.Len(t, rec.events, 1)
	return rec.events[0]
}

func writeJSON(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}
}

func TestEnvelopeNamesTheCreatedObjectFromTheResponse(t *testing.T) {
	e := serveRouted(t, "POST /orgs/{orgName}/llm-providers", rbac.LLMProviderCreate, http.MethodPost,
		"/orgs/acme/llm-providers", `{"id":"aud-openai","name":"Audit OpenAI"}`,
		writeJSON(http.StatusCreated, `{"uuid":"909b699a-8bf8-4d76-aad5-33eaa4ba1dfe","id":"aud-openai","name":"Audit OpenAI","status":"CREATED","upstream":{"main":{"auth":{"value":"sk-should-not-be-read"}}}}`))

	assert.Equal(t, "llm-provider", e.ResourceType)
	assert.Equal(t, "909b699a-8bf8-4d76-aad5-33eaa4ba1dfe", e.ResourceID)
	assert.Equal(t, "Audit OpenAI", e.ResourceName)
	assert.NotContains(t, e.Details, "pathParams", "the org is not a path parameter worth repeating")
	assert.NotContains(t, strings.Join([]string{e.ResourceID, e.ResourceName}, " "), "sk-should-not-be-read")
}

func TestEnvelopeNamesACreatedObjectKeyedByItsName(t *testing.T) {
	// A project create answers 202 with an empty uuid: its name is its key, as
	// on its update and delete routes ({projName}).
	e := serveRouted(t, "POST /orgs/{orgName}/projects", rbac.ProjectCreate, http.MethodPost,
		"/orgs/acme/projects", `{"name":"aud-ops"}`,
		writeJSON(http.StatusAccepted, `{"name":"aud-ops","displayName":"Audit ops","uuid":""}`))

	assert.Equal(t, "project", e.ResourceType)
	assert.Equal(t, "aud-ops", e.ResourceID)
	assert.Empty(t, e.ResourceName, "the name is already the id")
}

func TestEnvelopeNamesACreatedObjectByItsNameOrHandle(t *testing.T) {
	e := serveRouted(t, "POST /orgs/{orgName}/deployment-pipelines", rbac.DeploymentPipelineCreate, http.MethodPost,
		"/orgs/acme/deployment-pipelines", `{"name":"release"}`,
		writeJSON(http.StatusCreated, `{"name":"release","displayName":"Release"}`))
	assert.Equal(t, "deployment-pipeline", e.ResourceType)
	assert.Equal(t, "release", e.ResourceID)

	e = serveRouted(t, "POST /orgs/{orgName}/deployment-pipelines", rbac.DeploymentPipelineCreate, http.MethodPost,
		"/orgs/acme/deployment-pipelines", `{}`, writeJSON(http.StatusCreated, `{"handle":"release-h"}`))
	assert.Equal(t, "release-h", e.ResourceID, "a handle stands in for a missing name")
}

func TestEnvelopeKeepsThePathParameterOverTheResponseName(t *testing.T) {
	// The agent is named by its path parameter; the created config's name in
	// the response is not the agent's.
	e := serveRouted(t, "POST /orgs/{orgName}/projects/{projName}/agents/{agentName}/model-configs", rbac.AgentUpdate, http.MethodPost,
		"/orgs/acme/projects/shop/agents/bot/model-configs", `{}`,
		writeJSON(http.StatusCreated, `{"name":"bot-llm"}`))
	assert.Equal(t, "agent", e.ResourceType)
	assert.Equal(t, "bot", e.ResourceID)
	assert.Empty(t, e.ResourceName)
}

func TestEnvelopeMasksAResponseIDAsItMasksAPathID(t *testing.T) {
	long := "production-release-pipeline-for-the-payments-team"
	created := serveRouted(t, "POST /orgs/{orgName}/deployment-pipelines", rbac.DeploymentPipelineCreate, http.MethodPost,
		"/orgs/acme/deployment-pipelines", `{}`, writeJSON(http.StatusCreated, `{"name":"`+long+`"}`))
	deleted := serveRouted(t, "DELETE /orgs/{orgName}/deployment-pipelines/{pipelineName}", rbac.DeploymentPipelineDelete, http.MethodDelete,
		"/orgs/acme/deployment-pipelines/"+long, "", writeJSON(http.StatusNoContent, ""))
	assert.Equal(t, deleted.ResourceID, created.ResourceID, "the create and the delete of one object name it alike")
}

func TestEnvelopeNamesTheTargetFromTheLastPathParameter(t *testing.T) {
	pattern := "PUT /orgs/{orgName}/projects/{projName}/agents/{agentName}"
	e := serveRouted(t, pattern, rbac.AgentUpdate, http.MethodPut,
		"/orgs/acme/projects/payments/agents/refund-agent", `{}`,
		writeJSON(http.StatusOK, `{"name":"refund-agent","uuid":"5e0b6c1a-0000-4000-8000-000000000001"}`))

	assert.Equal(t, "agent", e.ResourceType)
	assert.Equal(t, "refund-agent", e.ResourceID, "the path names the target")
	assert.Empty(t, e.ResourceName, "a name equal to the id is not repeated")
	assert.Equal(t, []string{"projName=payments", "agentName=refund-agent"}, e.Details["pathParams"])
}

func TestEnvelopeOfAFailedUpdateStillNamesItsTarget(t *testing.T) {
	pattern := "DELETE /orgs/{orgName}/events/destinations/{destinationId}"
	e := serveRouted(t, pattern, rbac.EventsManage, http.MethodDelete,
		"/orgs/acme/events/destinations/d871635b-2041-45fd-a8ef-e00fc6ddbfbd", "",
		writeJSON(http.StatusConflict, `{"code":"CONFLICT","message":"in use"}`))

	assert.Equal(t, audit.OutcomeFailure, e.Outcome)
	assert.Equal(t, "event-destination", e.ResourceType)
	assert.Equal(t, "d871635b-2041-45fd-a8ef-e00fc6ddbfbd", e.ResourceID)
	assert.Equal(t, []string{"destinationId=d871635b-2041-45fd-a8ef-e00fc6ddbfbd"}, e.Details["pathParams"])
}

func TestEnvelopeOfAFailedCreateNamesNoResourceButKeepsTheParent(t *testing.T) {
	pattern := "POST /orgs/{orgName}/projects/{projName}/agents"
	e := serveRouted(t, pattern, rbac.AgentCreate, http.MethodPost,
		"/orgs/acme/projects/payments/agents", `{"name":"x"}`,
		writeJSON(http.StatusConflict, `{"code":"AGENT_ALREADY_EXISTS","name":"not-the-target"}`))

	assert.Empty(t, e.ResourceType, "the project in the path is the parent, not what was acted on")
	assert.Empty(t, e.ResourceID)
	assert.Empty(t, e.ResourceName, "an error body is never read for a name")
	assert.Equal(t, []string{"projName=payments"}, e.Details["pathParams"])
}

func TestEnvelopeKeepsTheHandlerAnnotation(t *testing.T) {
	e := serveRouted(t, "POST /orgs/{orgName}/projects", rbac.ProjectCreate, http.MethodPost,
		"/orgs/acme/projects", `{}`,
		func(w http.ResponseWriter, r *http.Request) {
			audit.Annotate(r.Context(), "project", "proj-42", "annotated")
			writeJSON(http.StatusCreated, `{"uuid":"other","name":"other"}`)(w, r)
		})

	assert.Equal(t, "proj-42", e.ResourceID)
	assert.Equal(t, "annotated", e.ResourceName)
}

func TestEnvelopeDoesNotParseAnOversizedOrNonObjectBody(t *testing.T) {
	big := `{"uuid":"u1","name":"n1","pad":"` + strings.Repeat("a", envelopeCaptureLimit) + `"}`
	e := serveRouted(t, "POST /orgs/{orgName}/projects", rbac.ProjectCreate, http.MethodPost,
		"/orgs/acme/projects", `{}`, writeJSON(http.StatusCreated, big))
	assert.Empty(t, e.ResourceID, "a body larger than the capture is not half-parsed")

	e = serveRouted(t, "POST /orgs/{orgName}/projects", rbac.ProjectCreate, http.MethodPost,
		"/orgs/acme/projects", `{}`, writeJSON(http.StatusCreated, `[{"uuid":"u1"}]`))
	assert.Empty(t, e.ResourceID)
}

func TestEnvelopeCapturesOnlyANonCredentialCreate(t *testing.T) {
	meta := func(pattern string, perm rbac.Permission) audit.RouteMeta {
		return audit.NewRouteMeta(pattern, audit.ExtractPathParams(pattern), []rbac.Permission{perm})
	}
	assert.True(t, captureWriteResponse(meta("POST /orgs/{orgName}/llm-providers", rbac.LLMProviderCreate)))
	assert.False(t, captureWriteResponse(meta("PUT /orgs/{orgName}/llm-providers/{providerId}", rbac.LLMProviderUpdate)),
		"an update names its target from the path; its response is not kept")
	assert.False(t, captureWriteResponse(meta("POST /orgs/{orgName}/llm-providers/{providerId}/deployments", rbac.LLMProviderDeploy)))
}

// The reviewed mislabels: a route on a child of the action's resource, and a
// write whose response is not the action's resource, must not pair the
// action's type with another object's id.
func TestEnvelopeResourceIsAlwaysTheActionsOwnObject(t *testing.T) {
	cases := []struct {
		name, pattern, url string
		perm               rbac.Permission
		status             int
		response           string
		wantType, wantID   string
	}{
		{
			"gateway assigned to an environment names the gateway",
			"POST /orgs/{orgName}/gateways/{gatewayID}/environments/{envID}", "/orgs/acme/gateways/gw-1/environments/env-9",
			rbac.GatewayUpdate, http.StatusConflict, `{}`, "gateway", "gw-1",
		},
		{
			"a model config created on an agent names the agent, not the config",
			"POST /orgs/{orgName}/projects/{projName}/agents/{agentName}/model-configs", "/orgs/acme/projects/shop/agents/bot/model-configs",
			rbac.AgentUpdate, http.StatusCreated, `{"uuid":"cfg-uuid","name":"bot-llm"}`, "agent", "bot",
		},
		{
			"an LLM provider deployment names the provider, not the deployment",
			"POST /orgs/{orgName}/llm-providers/{providerId}/deployments", "/orgs/acme/llm-providers/prov-1/deployments",
			rbac.LLMProviderDeploy, http.StatusCreated, `{"id":"dep-7","name":"dep"}`, "llm-provider", "prov-1",
		},
		{
			"a failed model config update names the config, as its success record does",
			"PUT /orgs/{orgName}/projects/{projName}/agents/{agentName}/model-configs/{configId}", "/orgs/acme/projects/shop/agents/bot/model-configs/cfg-uuid",
			rbac.AgentUpdate, http.StatusForbidden, `{}`, "agent-config", "cfg-uuid",
		},
		{
			"a monitor's alerting names no alert: the monitor is its parent",
			"PUT /orgs/{orgName}/projects/{projName}/agents/{agentName}/monitors/{monitorName}/alerting", "/orgs/acme/projects/shop/agents/bot/monitors/mon-1/alerting",
			rbac.MonitorUpdate, http.StatusOK, `{}`, "", "",
		},
		{
			"publishing an agent as a kind names no kind",
			"POST /orgs/{orgName}/projects/{projName}/agents/{agentName}/publish-kind", "/orgs/acme/projects/shop/agents/bot/publish-kind",
			rbac.AgentKindCreate, http.StatusCreated, `{"name":"bot-kind"}`, "", "",
		},
		{
			"rotating a gateway's token names no token",
			"POST /orgs/{orgName}/gateways/{gatewayID}/tokens", "/orgs/acme/gateways/gw-1/tokens",
			rbac.GatewayTokenManage, http.StatusInternalServerError, `{}`, "", "",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			method, _, _ := strings.Cut(c.pattern, " ")
			e := serveRouted(t, c.pattern, c.perm, method, c.url, `{}`, writeJSON(c.status, c.response))
			assert.Equal(t, c.wantType, e.ResourceType)
			assert.Equal(t, c.wantID, e.ResourceID)
			assert.Empty(t, e.ResourceName, "no other object's name is borrowed")
		})
	}
}

func TestEnvelopeResourceNamesNothingWhenNoParameterIsTheResource(t *testing.T) {
	e := serveRouted(t, "POST /orgs/{orgName}/environments/{envName}/agent-identities/roles/{roleID}/assignments/add",
		rbac.AgentIdentityUpdate, http.MethodPost, "/orgs/acme/environments/default/agent-identities/roles/r-1/assignments/add", `{}`,
		writeJSON(http.StatusOK, `{}`))
	assert.Empty(t, e.ResourceID, "neither the environment nor the role is an agent identity")
	assert.Equal(t, []string{"envName=default", "roleID=r-1"}, e.Details["pathParams"], "the context is still recorded")
}

func TestEnvelopeMasksASecretPastedIntoThePath(t *testing.T) {
	token := "eyJhbGciOiJSUzI1NiJ9.eyJzdWIiOiJ4In0.c2lnbmF0dXJlLXZhbHVl"
	e := serveRouted(t, "DELETE /orgs/{orgName}/git-secrets/{secretName}", rbac.GitSecretDelete, http.MethodDelete,
		"/orgs/acme/git-secrets/"+token, "", writeJSON(http.StatusNotFound, `{}`))
	assert.NotContains(t, e.ResourceID, token)
	assert.Contains(t, e.ResourceID, "[REDACTED:jwt]")
}

func TestPathParamNamesResource(t *testing.T) {
	for _, c := range []struct {
		param, kind string
		want        bool
	}{
		{"agentName", "agent", true},
		{"projName", "project", true},
		{"envName", "environment", true},
		{"providerId", "llm-provider", true},
		{"proxyId", "mcp-server", true},
		{"proxyId", "llm-proxy", true},
		{"destinationId", "event-destination", true},
		{"tokenID", "gateway-token", true},
		{"configId", "agent-config", true},
		{"monitorName", "monitor-alert", false},
		{"agentName", "agent-kind", false},
		{"agentName", "agent-token", false},
		{"gatewayID", "gateway-token", false},
		{"monitorId", "monitor-score", false},
		{"envID", "gateway", false},
		{"configId", "agent", false},
		{"name", "gateway", false},
		{"roleID", "agent-identity", false},
		{"deploymentId", "llm-provider", false},
	} {
		assert.Equal(t, c.want, pathParamNamesResource(c.param, c.kind), "%s for %s", c.param, c.kind)
	}
}

func TestResponseIdentityPrefersUUIDAndFallsBackToHandle(t *testing.T) {
	id, name := responseIdentity([]byte(`{"id":"aud-mcp-key","handle":"h"}`))
	assert.Equal(t, "aud-mcp-key", id)
	assert.Equal(t, "h", name)

	id, name = responseIdentity([]byte(`{"uuid":"u-1","id":"aud-openai"}`))
	assert.Equal(t, "u-1", id)
	assert.Equal(t, "aud-openai", name, "with both, the id is the handle people know")

	id, name = responseIdentity([]byte(`not json`))
	assert.Empty(t, id)
	assert.Empty(t, name)
}

func TestEnvelopeNamesTheObjectOfABareIDByItsCollection(t *testing.T) {
	// {id} carries no noun of its own; the collection before it (llm-proxies)
	// says it is the proxy the deployment action is on, not the deployment.
	e := serveRouted(t, "DELETE /orgs/{orgName}/projects/{projName}/llm-proxies/{id}/deployments/{deploymentId}",
		rbac.LLMProxyUpdate, http.MethodDelete, "/orgs/acme/projects/p1/llm-proxies/px-1/deployments/dep-9", "",
		writeJSON(http.StatusNoContent, ""))

	assert.Equal(t, audit.Action("llm-proxy:delete-deployment"), e.Action)
	assert.Equal(t, "llm-proxy", e.ResourceType)
	assert.Equal(t, "px-1", e.ResourceID)
	assert.Contains(t, e.Details["pathParams"], "deploymentId=dep-9")
}

func TestEnvelopeDoesNotNameTheParentOfABareIDAsTheObject(t *testing.T) {
	// The {id} is the provider; the action is on one of its keys, which the
	// route does not name, so no resource is named rather than the wrong one.
	e := serveRouted(t, "POST /orgs/{orgName}/llm-providers/{id}/api-keys", rbac.LLMProviderUpdate,
		http.MethodPost, "/orgs/acme/llm-providers/aud-openai/api-keys", `{"name":"k1"}`,
		writeJSON(http.StatusCreated, `{"name":"k1","apiKey":"secret-value"}`))

	assert.Equal(t, audit.Action("api-key:create"), e.Action)
	assert.Empty(t, e.ResourceID)
	assert.Contains(t, e.Details["pathParams"], "id=aud-openai")
}

func TestBareIDNoun(t *testing.T) {
	for _, tc := range []struct{ path, param, want string }{
		{"/orgs/{orgName}/projects/{projName}/llm-proxies/{id}/deployments", "id", "proxy"},
		{"/orgs/{orgName}/llm-providers/{id}/api-keys", "id", "provider"},
		{"/orgs/{orgName}/agents/{id}", "id", "agent"},
		{"/{id}", "id", "id"},
		{"/orgs/{orgName}/agents/{agentName}", "agentName", "agentName"},
	} {
		assert.Equal(t, tc.want, bareIDNoun(tc.path, tc.param), tc.path)
	}
}

func TestEnvelopeNamesAnAgentIdentityRoleItCreated(t *testing.T) {
	// A role under agent identities is not an agent identity credential: its
	// create is recorded as agent-identity-role:create and names the role.
	e := serveRouted(t, "POST /orgs/{orgName}/environments/{envName}/agent-identities/roles", rbac.AgentIdentityCreate,
		http.MethodPost, "/orgs/acme/environments/dev/agent-identities/roles", `{"name":"readers"}`,
		writeJSON(http.StatusCreated, `{"id":"8a1c3e52-1f0d-4a8e-9a39-0d2b6f1c7e11","name":"readers"}`))

	assert.Equal(t, audit.Action("agent-identity-role:create"), e.Action)
	assert.Equal(t, audit.ClassIdentity, e.ActionClass)
	assert.Equal(t, "agent-identity-role", e.ResourceType)
	assert.Equal(t, "8a1c3e52-1f0d-4a8e-9a39-0d2b6f1c7e11", e.ResourceID)
	assert.Equal(t, "readers", e.ResourceName)
}

func TestEnvelopeNamesAnAgentIdentityGroupOnItsRoute(t *testing.T) {
	e := serveRouted(t, "DELETE /orgs/{orgName}/environments/{envName}/agent-identities/groups/{groupID}",
		rbac.AgentIdentityDelete, http.MethodDelete, "/orgs/acme/environments/dev/agent-identities/groups/g-7", "",
		writeJSON(http.StatusNoContent, ""))

	assert.Equal(t, audit.Action("agent-identity-group:delete"), e.Action)
	assert.Equal(t, "agent-identity-group", e.ResourceType)
	assert.Equal(t, "g-7", e.ResourceID)
}
