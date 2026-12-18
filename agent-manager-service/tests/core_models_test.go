//go:build integration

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

package tests

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func modelsPath(suffix string) string    { return "/api/v1/models" + suffix }
func endpointsPath(suffix string) string { return "/api/v1/model-endpoints" + suffix }

// modelDocument is a Model document whose targets are provider:name pairs.
func modelDocument(handle, modelName string, targets [][2]string, extra map[string]any) map[string]any {
	ts := make([]any, 0, len(targets))
	for _, t := range targets {
		ts = append(ts, map[string]any{"provider": t[0], "name": t[1]})
	}
	spec := map[string]any{"displayName": "Model " + handle, "version": "v1.0", "modelName": modelName, "targets": ts}
	for k, v := range extra {
		spec[k] = v
	}
	return map[string]any{
		"apiVersion": "ai-control-plane.choreolabs.com/v1", "kind": "Model",
		"metadata": map[string]any{"name": handle}, "spec": spec,
	}
}

// endpointDocument is a ModelEndpoint document at context.
func endpointDocument(handle, context string, extra map[string]any) map[string]any {
	spec := map[string]any{"displayName": "Endpoint " + handle, "version": "v1.0", "context": context}
	for k, v := range extra {
		spec[k] = v
	}
	return map[string]any{
		"apiVersion": "ai-control-plane.choreolabs.com/v1", "kind": "ModelEndpoint",
		"metadata": map[string]any{"name": handle}, "spec": spec,
	}
}

// modelDoc is the parts of a Model document the tests read.
type modelDoc struct {
	Metadata struct {
		Name string `json:"name"`
		UID  string `json:"uid"`
	} `json:"metadata"`
	Spec struct {
		DisplayName string   `json:"displayName"`
		ModelName   string   `json:"modelName"`
		Version     string   `json:"version"`
		Endpoints   []string `json:"endpoints"`
		Targets     []struct {
			Provider string `json:"provider"`
			Name     string `json:"name"`
		} `json:"targets"`
		Routing *struct {
			Policy struct {
				Name string `json:"name"`
			} `json:"policy"`
		} `json:"routing"`
	} `json:"spec"`
}

type endpointDoc struct {
	Metadata struct {
		Name string `json:"name"`
	} `json:"metadata"`
	Spec struct {
		Context       string `json:"context"`
		Version       string `json:"version"`
		InboundFormat string `json:"inboundFormat"`
	} `json:"spec"`
}

type listOf[T any] struct {
	Count      int `json:"count"`
	List       []T `json:"list"`
	Pagination struct {
		Total int `json:"total"`
	} `json:"pagination"`
}

// errorCode is the code of an error body.
func errorCode(t *testing.T, body []byte) string {
	t.Helper()
	var e struct {
		Code string `json:"code"`
	}
	require.NoError(t, json.Unmarshal(body, &e), string(body))
	return e.Code
}

// The core serves Models and model endpoints with the gateway off: they are
// created, read, listed with filters and paging, changed and deleted, and what
// the core refuses is answered with its code.
func TestCoreModelsAndEndpoints(t *testing.T) {
	app, _ := providersApp(t)
	for _, p := range []string{"openai-main", "openai-backup"} {
		mustCall(t, app, http.StatusCreated, http.MethodPost, providersPath(""),
			providerDocument(p, p, "openai", apiKeyEndpoint("https://api.openai.com/v1", "Bearer sk-"+p), nil))
	}

	// Endpoints: the built-in openai is listed first, and a stored one beside it.
	ep := decodeAs[endpointDoc](t, mustCall(t, app, http.StatusCreated, http.MethodPost, endpointsPath(""),
		endpointDocument("partners", "/partners/v1", map[string]any{"inboundFormat": "openai"})))
	assert.Equal(t, "/partners/v1", ep.Spec.Context)
	eps := decodeAs[listOf[endpointDoc]](t, mustCall(t, app, http.StatusOK, http.MethodGet, endpointsPath(""), nil))
	require.Len(t, eps.List, 2)
	assert.Equal(t, "openai", eps.List[0].Metadata.Name)
	assert.Equal(t, "openai", decodeAs[endpointDoc](t, mustCall(t, app, http.StatusOK, http.MethodGet, endpointsPath("/openai"), nil)).Metadata.Name)
	got := decodeAs[endpointDoc](t, mustCall(t, app, http.StatusOK, http.MethodGet, endpointsPath("/partners"), nil))
	assert.Equal(t, "v1.0", got.Spec.Version)
	upd := decodeAs[endpointDoc](t, mustCall(t, app, http.StatusOK, http.MethodPut, endpointsPath("/partners"),
		endpointDocument("partners", "/partners/v2", map[string]any{"version": "v2.0"})))
	assert.Equal(t, "/partners/v2", upd.Spec.Context)
	assert.Equal(t, "v2.0", upd.Spec.Version)

	// Models.
	created := decodeAs[modelDoc](t, mustCall(t, app, http.StatusCreated, http.MethodPost, modelsPath(""),
		modelDocument("chat", "chat-standard", [][2]string{{"openai-main", "gpt-4o"}}, map[string]any{"endpoints": []any{"partners"}})))
	assert.Equal(t, "chat-standard", created.Spec.ModelName)
	assert.NotEmpty(t, created.Metadata.UID)
	mustCall(t, app, http.StatusCreated, http.MethodPost, modelsPath(""),
		modelDocument("summarize", "summarize", [][2]string{{"openai-backup", "gpt-4o-mini"}}, nil))

	all := decodeAs[listOf[modelDoc]](t, mustCall(t, app, http.StatusOK, http.MethodGet, modelsPath(""), nil))
	assert.Equal(t, 2, all.Pagination.Total)
	byProvider := decodeAs[listOf[modelDoc]](t, mustCall(t, app, http.StatusOK, http.MethodGet, modelsPath("?provider=openai-main"), nil))
	require.Len(t, byProvider.List, 1)
	assert.Equal(t, "chat", byProvider.List[0].Metadata.Name)
	byEndpoint := decodeAs[listOf[modelDoc]](t, mustCall(t, app, http.StatusOK, http.MethodGet, modelsPath("?endpoint=partners"), nil))
	require.Len(t, byEndpoint.List, 1)
	paged := decodeAs[listOf[modelDoc]](t, mustCall(t, app, http.StatusOK, http.MethodGet, modelsPath("?limit=1&offset=1"), nil))
	assert.Len(t, paged.List, 1)
	assert.Equal(t, 2, paged.Pagination.Total)

	read := decodeAs[modelDoc](t, mustCall(t, app, http.StatusOK, http.MethodGet, modelsPath("/chat"), nil))
	assert.Equal(t, []string{"partners"}, read.Spec.Endpoints)

	// Two targets need routing; with it, the update is kept.
	status, body := call(t, app, http.MethodPut, modelsPath("/chat"),
		modelDocument("chat", "chat-standard", [][2]string{{"openai-main", "gpt-4o"}, {"openai-backup", "gpt-4o-mini"}}, nil))
	assert.Equal(t, http.StatusBadRequest, status, string(body))
	routed := decodeAs[modelDoc](t, mustCall(t, app, http.StatusOK, http.MethodPut, modelsPath("/chat"),
		modelDocument("chat", "chat-standard", [][2]string{{"openai-main", "gpt-4o"}, {"openai-backup", "gpt-4o-mini"}},
			map[string]any{
				"endpoints": []any{"partners"},
				"routing":   map[string]any{"policy": map[string]any{"name": "model-round-robin", "version": "v1"}},
			})))
	require.NotNil(t, routed.Spec.Routing)
	assert.Equal(t, "model-round-robin", routed.Spec.Routing.Policy.Name)
	assert.Len(t, routed.Spec.Targets, 2)

	// Refusals.
	for _, tc := range []struct {
		name         string
		method, path string
		body         any
		status       int
		code         string
	}{
		{
			"a Model handle taken", http.MethodPost, modelsPath(""),
			modelDocument("chat", "other-name", [][2]string{{"openai-main", "gpt-4o"}}, nil), http.StatusConflict, "MODEL_EXISTS",
		},
		{
			"a modelName taken", http.MethodPost, modelsPath(""),
			modelDocument("chat-2", "chat-standard", [][2]string{{"openai-main", "gpt-4o"}}, nil), http.StatusConflict, "",
		},
		{"an unknown Model", http.MethodGet, modelsPath("/ghost"), nil, http.StatusNotFound, "MODEL_NOT_FOUND"},
		{
			"an unknown Model on update", http.MethodPut, modelsPath("/ghost"),
			modelDocument("ghost", "ghost", [][2]string{{"openai-main", "gpt-4o"}}, nil), http.StatusNotFound, "MODEL_NOT_FOUND",
		},
		{"an unknown Model on delete", http.MethodDelete, modelsPath("/ghost"), nil, http.StatusNotFound, "MODEL_NOT_FOUND"},
		{
			"a Model without targets", http.MethodPost, modelsPath(""),
			modelDocument("empty", "empty", nil, nil), http.StatusBadRequest, "",
		},
		{
			"a bad Model version", http.MethodPost, modelsPath(""),
			modelDocument("badv", "badv", [][2]string{{"openai-main", "gpt-4o"}}, map[string]any{"version": "1"}), http.StatusBadRequest, "",
		},
		{
			"a router name that is not a policy name", http.MethodPost, modelsPath(""),
			modelDocument("rr", "rr", [][2]string{{"openai-main", "a"}, {"openai-backup", "b"}},
				map[string]any{"routing": map[string]any{"policy": map[string]any{"name": "Random", "version": "v1"}}}), http.StatusBadRequest, "",
		},
		{
			"a known router at another version", http.MethodPost, modelsPath(""),
			modelDocument("rr", "rr", [][2]string{{"openai-main", "a"}, {"openai-backup", "b"}},
				map[string]any{"routing": map[string]any{"policy": map[string]any{"name": "model-round-robin", "version": "v0"}}}), http.StatusBadRequest, "",
		},
		{
			"an endpoint handle taken", http.MethodPost, endpointsPath(""),
			endpointDocument("partners", "/elsewhere/v1", nil), http.StatusConflict, "MODEL_ENDPOINT_EXISTS",
		},
		{
			"an endpoint context taken", http.MethodPost, endpointsPath(""),
			endpointDocument("partners-2", "/partners/v2", nil), http.StatusConflict, "MODEL_ENDPOINT_CONTEXT_TAKEN",
		},
		{
			"the built-in endpoint's name", http.MethodPost, endpointsPath(""),
			endpointDocument("openai", "/mine/v1", nil), http.StatusBadRequest, "",
		},
		{
			"the built-in endpoint's context", http.MethodPost, endpointsPath(""),
			endpointDocument("mine", "/openai/v1", nil), http.StatusBadRequest, "",
		},
		{
			"an unknown inbound format", http.MethodPost, endpointsPath(""),
			endpointDocument("fmt", "/fmt/v1", map[string]any{"inboundFormat": "soap"}), http.StatusBadRequest, "",
		},
		{
			"a change to the built-in endpoint", http.MethodPut, endpointsPath("/openai"),
			endpointDocument("openai", "/openai/v1", nil), http.StatusBadRequest, "MODEL_ENDPOINT_BUILT_IN",
		},
		{"a delete of the built-in endpoint", http.MethodDelete, endpointsPath("/openai"), nil, http.StatusBadRequest, "MODEL_ENDPOINT_BUILT_IN"},
		{"an unknown endpoint", http.MethodGet, endpointsPath("/ghost"), nil, http.StatusNotFound, "MODEL_ENDPOINT_NOT_FOUND"},
		{
			"an unknown endpoint on update", http.MethodPut, endpointsPath("/ghost"),
			endpointDocument("ghost", "/ghost/v1", nil), http.StatusNotFound, "MODEL_ENDPOINT_NOT_FOUND",
		},
		{"a delete of an endpoint a Model names", http.MethodDelete, endpointsPath("/partners"), nil, http.StatusConflict, "MODEL_ENDPOINT_IN_USE"},
		{"a detach of a Model no module manages", http.MethodPost, modelsPath("/chat/detach"), nil, http.StatusNotFound, ""},
		{"a detach of an endpoint no module manages", http.MethodPost, endpointsPath("/partners/detach"), nil, http.StatusNotFound, ""},
		{"a detach of an unknown Model", http.MethodPost, modelsPath("/ghost/detach"), nil, http.StatusNotFound, "MODEL_NOT_FOUND"},
		{"a detach of an unknown endpoint", http.MethodPost, endpointsPath("/ghost/detach"), nil, http.StatusNotFound, "MODEL_ENDPOINT_NOT_FOUND"},
		{"a bad page", http.MethodGet, modelsPath("?limit=0"), nil, http.StatusBadRequest, ""},
		{"a bad endpoint page", http.MethodGet, endpointsPath("?offset=-1"), nil, http.StatusBadRequest, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, body := call(t, app, tc.method, tc.path, tc.body)
			require.Equal(t, tc.status, status, string(body))
			if tc.code != "" {
				assert.Equal(t, tc.code, errorCode(t, body))
			}
		})
	}

	// Deleting the Models frees the endpoint, which then deletes.
	mustCall(t, app, http.StatusNoContent, http.MethodDelete, modelsPath("/chat"), nil)
	mustCall(t, app, http.StatusNoContent, http.MethodDelete, modelsPath("/summarize"), nil)
	mustCall(t, app, http.StatusNoContent, http.MethodDelete, endpointsPath("/partners"), nil)
	left := decodeAs[listOf[modelDoc]](t, mustCall(t, app, http.StatusOK, http.MethodGet, modelsPath(""), nil))
	assert.Empty(t, left.List)
}
