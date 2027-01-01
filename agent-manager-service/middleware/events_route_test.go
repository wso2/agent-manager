// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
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
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/events"
	"github.com/wso2/agent-manager/agent-manager-service/orgctx"
)

type capturePublisher struct{ got []events.Event }

func (c *capturePublisher) Publish(_ context.Context, e events.Event) error {
	c.got = append(c.got, e)
	return nil
}

func (c *capturePublisher) PublishInBackground(_ context.Context, e events.Event) {
	c.got = append(c.got, e)
}

func serveEvent(t *testing.T, pattern string, pathValues map[string]string, handler http.HandlerFunc) *capturePublisher {
	t.Helper()
	pub := &capturePublisher{}
	pattern, query, _ := strings.Cut(pattern, "?")
	method, path, _ := strings.Cut(pattern, " ")
	meta := audit.RouteMeta{Pattern: pattern, Method: method, Path: path, Params: extractPathParams(pattern)}
	h := WithEvents(pub, meta)(handler)
	target := "/x"
	if query != "" {
		target += "?" + query
	}
	req := httptest.NewRequest(meta.Method, target, nil)
	for k, v := range pathValues {
		req.SetPathValue(k, v)
	}
	req = req.WithContext(orgctx.WithResolvedOrg(req.Context(), orgctx.ResolvedOrg{OUID: "ou-1", OuHandle: "acme"}))
	h(httptest.NewRecorder(), req)
	return pub
}

func TestWithEvents_PublishesDeployWithEnvironmentFromResponse(t *testing.T) {
	pub := serveEvent(t, "POST /orgs/{orgName}/projects/{projName}/agents/{agentName}/deployments",
		map[string]string{"orgName": "acme", "projName": "p1", "agentName": "a1"},
		func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"agentName":"a1","environment":"dev","imageId":"img","apiKey":"sk-1"}`))
		})

	require.Len(t, pub.got, 1)
	e := pub.got[0]
	assert.Equal(t, "com.wso2.agentmanager.agent.deployed", e.Type)
	assert.Equal(t, "agent.deployed", e.Name())
	assert.Equal(t, "1.0", e.SpecVersion)
	assert.Equal(t, "application/json", e.DataContentType)
	assert.Equal(t, "/agent-manager/orgs/ou-1/projects/p1/agents/a1", e.Source)
	assert.Equal(t, events.ScopeAgent, e.Scope)
	assert.Equal(t, "ou-1", e.OrgID)
	assert.Equal(t, "acme", e.OrgHandle)
	assert.Equal(t, "p1", e.Project)
	assert.Equal(t, "a1", e.Agent)
	assert.Equal(t, "dev", e.Environment, "the environment is read from the response")
	data := e.Data.(map[string]any)
	assert.Equal(t, "img", data["imageId"])
	assert.NotContains(t, data, "apiKey", "credential fields are removed")
}

func TestWithEvents_SkipsFailuresAndUncataloguedRoutes(t *testing.T) {
	pub := serveEvent(t, "POST /orgs/{orgName}/projects", map[string]string{"orgName": "acme"},
		func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadRequest) })
	assert.Empty(t, pub.got, "a failed request emits nothing")

	pub = serveEvent(t, "POST /orgs/{orgName}/repositories/branches", map[string]string{"orgName": "acme"},
		func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	assert.Empty(t, pub.got, "a route outside the catalog emits nothing")
}

func TestWithEvents_OmitDataRoutesCarryNoBody(t *testing.T) {
	pub := serveEvent(t, "POST /orgs/{orgName}/projects/{projName}/agents/{agentName}/environments/{envID}/api-keys",
		map[string]string{"orgName": "acme", "projName": "p1", "agentName": "a1", "envID": "prod"},
		func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"name":"k1","value":"the-key"}`))
		})
	require.Len(t, pub.got, 1)
	assert.Nil(t, pub.got[0].Data, "a route returning a credential sends no data")
	assert.Equal(t, "prod", pub.got[0].Environment, "the environment comes from the path")
}

func TestWithEvents_APIKeyEventNamesKeyAndEnvironment(t *testing.T) {
	// The API key service resolves envID, which may be a UUID, to the
	// environment name, and adds the created key's name.
	pub := serveEvent(t, "POST /orgs/{orgName}/projects/{projName}/agents/{agentName}/environments/{envID}/api-keys",
		map[string]string{"orgName": "acme", "projName": "p1", "agentName": "a1", "envID": "6f1c0c1e-env-uuid"},
		func(w http.ResponseWriter, r *http.Request) {
			events.SetEnvironment(r.Context(), "prod")
			events.AddData(r.Context(), "name", "k1")
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"keyId":"k1","apiKey":"the-key"}`))
		})
	require.Len(t, pub.got, 1)
	e := pub.got[0]
	assert.Equal(t, "prod", e.Environment, "the resolved name wins over the path value")
	assert.Equal(t, "k1", e.Subject, "the subject is the created key")
	assert.Equal(t, map[string]any{"name": "k1"}, e.Data, "only the key name is sent, never the key")
}

func TestWithEvents_HandlerAnnotations(t *testing.T) {
	pub := serveEvent(t, "PUT /orgs/{orgName}/projects/{projName}", map[string]string{"orgName": "acme", "projName": "p1"},
		func(w http.ResponseWriter, r *http.Request) {
			events.AddData(r.Context(), "displayName", "Project one")
			events.AddData(r.Context(), "undefined", "x")
			w.WriteHeader(http.StatusNoContent)
		})
	require.Len(t, pub.got, 1)
	assert.Equal(t, events.ScopeProject, pub.got[0].Scope)
	assert.Equal(t, map[string]any{"displayName": "Project one"}, pub.got[0].Data,
		"an annotation is held to the type's fields too")
}

func TestWithEvents_AgentEventsAreEnvironmentSpecific(t *testing.T) {
	// The environment can come from the query string...
	pub := serveEvent(t, "PUT /orgs/{orgName}/projects/{projName}/agents/{agentName}/resource-configs?environment=prod",
		map[string]string{"orgName": "acme", "projName": "p1", "agentName": "a1"},
		func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	require.Len(t, pub.got, 1)
	assert.Equal(t, "prod", pub.got[0].Environment)

	// ...or from a handler annotation when it is in the request body.
	pub = serveEvent(t, "PUT /orgs/{orgName}/projects/{projName}/agents/{agentName}/configurations",
		map[string]string{"orgName": "acme", "projName": "p1", "agentName": "a1"},
		func(w http.ResponseWriter, r *http.Request) {
			events.SetEnvironment(r.Context(), "dev")
			w.WriteHeader(http.StatusNoContent)
		})
	require.Len(t, pub.got, 1)
	assert.Equal(t, "dev", pub.got[0].Environment)

	// A build is not tied to an environment: it is an agent event with none.
	pub = serveEvent(t, "POST /orgs/{orgName}/projects/{projName}/agents/{agentName}/builds",
		map[string]string{"orgName": "acme", "projName": "p1", "agentName": "a1"},
		func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusAccepted) })
	require.Len(t, pub.got, 1)
	assert.Equal(t, events.ScopeAgent, pub.got[0].Scope)
	assert.Empty(t, pub.got[0].Environment)
}

func TestWithEvents_CreateEventsNameTheCreatedResource(t *testing.T) {
	pub := serveEvent(t, "POST /orgs/{orgName}/projects/{projName}/agents",
		map[string]string{"orgName": "acme", "projName": "p1"},
		func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"name":"a1","projectName":"p1"}`))
		})
	require.Len(t, pub.got, 1)
	e := pub.got[0]
	assert.Equal(t, events.ScopeProject, e.Scope, "agent.created stays a project event")
	assert.Equal(t, "a1", e.Subject, "the subject is the created agent, not the project")
	assert.Equal(t, "p1", e.Project)
	assert.Equal(t, "a1", e.Agent)
	assert.Equal(t, "/agent-manager/orgs/ou-1/projects/p1/agents/a1", e.Source)

	pub = serveEvent(t, "POST /orgs/{orgName}/projects", map[string]string{"orgName": "acme"},
		func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"name":"p2"}`))
		})
	require.Len(t, pub.got, 1)
	e = pub.got[0]
	assert.Equal(t, "p2", e.Subject)
	assert.Equal(t, "p2", e.Project)
	assert.Empty(t, e.Agent)
	assert.Equal(t, "/agent-manager/orgs/ou-1/projects/p2", e.Source)
}

func TestWithEventsIgnoresUndeclaredEnvironmentQuery(t *testing.T) {
	for _, route := range []string{
		"PUT /orgs/{orgName}/projects/{projName}/agents/{agentName}",
		"POST /orgs/{orgName}/projects/{projName}/agents/{agentName}/builds",
		"POST /orgs/{orgName}/projects/{projName}/agents/{agentName}/deployments",
	} {
		t.Run(route, func(t *testing.T) {
			pub := serveEvent(t, route+"?environment=spoofed", map[string]string{"orgName": "acme", "projName": "p1", "agentName": "a1"}, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
			require.Len(t, pub.got, 1)
			assert.Empty(t, pub.got[0].Environment)
		})
	}
}

func TestWithEvents_DataHoldsOnlyTheTypesFields(t *testing.T) {
	pub := serveEvent(t, "PUT /orgs/{orgName}/environments/{envID}", map[string]string{"orgName": "acme", "envID": "dev"},
		func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"name":"dev","dataplaneRef":"dp","gateway":{"ingress":{}},"addedLater":"x"}`))
		})
	require.Len(t, pub.got, 1)
	assert.Equal(t, map[string]any{"name": "dev"}, pub.got[0].Data)
}

// slowOutbox holds every insert until released.
type slowOutbox struct {
	events.Outbox
	entered chan events.Event
	release chan struct{}
	saved   atomic.Int32
}

func (o *slowOutbox) Put(ctx context.Context, e events.Event) error {
	o.entered <- e
	select {
	case <-o.release:
		o.saved.Add(1)
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// The client must get the end of the response, not just its bytes, while the
// outbox insert is still running.
func TestWithEvents_ResponseCompletesBeforeTheInsert(t *testing.T) {
	for _, proto := range []string{"HTTP/1.1", "HTTP/2.0"} {
		t.Run(proto, func(t *testing.T) {
			outbox := &slowOutbox{entered: make(chan events.Event, 1), release: make(chan struct{})}
			pub := events.NewAsyncPublisher(nil, outbox, slog.New(slog.DiscardHandler))
			meta := audit.RouteMeta{
				Pattern: "POST /orgs/{orgName}/projects", Method: http.MethodPost,
				Path: "/orgs/{orgName}/projects", Params: []string{"orgName"},
			}
			h := WithEvents(pub, meta)(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusAccepted)
				_, _ = w.Write([]byte(`{"name":"p1"}`))
			})
			srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				h(w, r.WithContext(orgctx.WithResolvedOrg(r.Context(), orgctx.ResolvedOrg{OUID: "ou-1", OuHandle: "acme"})))
			}))
			srv.EnableHTTP2 = proto == "HTTP/2.0"
			srv.StartTLS()
			t.Cleanup(srv.Close)

			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL, nil)
			require.NoError(t, err)
			resp, err := srv.Client().Do(req)
			require.NoError(t, err)
			assert.Equal(t, proto, resp.Proto)
			body, err := io.ReadAll(resp.Body)
			require.NoError(t, err, "the response must end while the insert is held")
			require.NoError(t, resp.Body.Close())
			assert.JSONEq(t, `{"name":"p1"}`, string(body))
			assert.Zero(t, outbox.saved.Load(), "the insert is still running")

			select {
			case e := <-outbox.entered:
				assert.Equal(t, "p1", e.Project)
			case <-ctx.Done():
				t.Fatal("the event was never inserted")
			}
			close(outbox.release)
			pub.Stop()
			assert.EqualValues(t, 1, outbox.saved.Load(), "the insert outlives its request")
		})
	}
}
