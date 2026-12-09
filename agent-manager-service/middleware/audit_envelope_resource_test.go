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

func TestEnvelopeNeverCapturesAReadBody(t *testing.T) {
	assert.False(t, captureWriteResponse(http.MethodGet), "audited reads return credentials; their body is never kept")
	assert.True(t, captureWriteResponse(http.MethodPost))
	assert.True(t, captureWriteResponse(http.MethodDelete))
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
