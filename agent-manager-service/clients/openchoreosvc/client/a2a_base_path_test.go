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

package client

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/clients/openchoreosvc/gen"
)

// A hosted A2A agent created before the base path existed: its endpoint carries the "/" AMS writes for every A2A
// agent, and no a2aBasePath is saved.
const legacyA2AComponentJSON = `{
  "metadata": {"name": "trip-planner", "labels": {"openchoreo.dev/agent-sub-type": "a2a-agent"}},
  "spec": {
    "componentType": {"name": "proxy/agent-api"},
    "owner": {"projectName": "proj"},
    "parameters": {"port": 9099},
    "workflow": {"name": "amp-docker", "parameters": {
      "endpoints": [{"name": "trip-planner-endpoint", "type": "HTTP", "port": 9099, "basePath": "/"}]
    }}
  }
}`

func a2aRequest(basePath string) CreateComponentRequest {
	return CreateComponentRequest{
		Name:           "trip-planner",
		AgentType:      AgentTypeConfig{Type: "agent-api", SubType: "a2a-agent"},
		InputInterface: &InputInterfaceConfig{Type: "HTTP", Port: 9099, BasePath: basePath},
		Build:          &BuildConfig{Type: "docker", Docker: &DockerConfig{DockerfilePath: "/Dockerfile"}},
		Repository:     &RepositoryConfig{URL: "https://github.com/acme/a2a", Branch: "main", AppPath: "/"},
	}
}

// The base path is saved as its own build parameter, so a build records it and the endpoint's "/" stays meaningless.
func TestA2ABasePathIsSavedAtCreate(t *testing.T) {
	params, err := buildWorkflowParameters(a2aRequest("/v1"))
	require.NoError(t, err)
	assert.Equal(t, "/v1", params["a2aBasePath"])

	params, err = buildWorkflowParameters(a2aRequest(""))
	require.NoError(t, err)
	assert.NotContains(t, params, "a2aBasePath")

	custom := a2aRequest("/api")
	custom.AgentType.SubType = "custom-api"
	custom.InputInterface.SchemaPath = "/openapi.yaml"
	params, err = buildWorkflowParameters(custom)
	require.NoError(t, err)
	assert.NotContains(t, params, "a2aBasePath")
}

// The endpoint's path is the service URL's path, which the gateway forwards to: a new agent never gets one. The base
// path lives only in the a2aBasePath parameter.
func TestA2AEndpointIsAlwaysAtTheRoot(t *testing.T) {
	for _, basePath := range []string{"", "/", "/v1"} {
		endpoints, err := buildEndpoints(a2aRequest(basePath))
		require.NoError(t, err)
		require.Len(t, endpoints, 1)
		assert.Equal(t, "/", endpoints[0]["basePath"], basePath)
	}

	params, err := buildWorkflowParameters(a2aRequest("/v1"))
	require.NoError(t, err)
	assert.Equal(t, "/v1", params["a2aBasePath"])
}

// A kind agent from a build that predates the base path keeps the path that build served at; no user-supplied create
// can set it.
func TestA2AEndpointKeepsALegacyKindPath(t *testing.T) {
	req := a2aRequest("")
	req.LegacyA2AEndpointPath = "/v1"
	endpoints, err := buildEndpoints(req)
	require.NoError(t, err)
	assert.Equal(t, "/v1", endpoints[0]["basePath"])

	kind := a2aRequest("")
	kind.Repository = nil
	kind.AgentKind = &AgentKindRef{Name: "trip", Version: "v1"}
	body, err := buildInternalAgentFromKindComponentRequestBody("ns", "proj", kind)
	require.NoError(t, err)
	assert.NotContains(t, *body.Metadata.Annotations, "openchoreo.dev/a2a-base-path")
}

// savedA2AComponent runs UpdateComponentBuildParameters against legacyA2AComponentJSON (with extra saved workflow
// parameters merged in) and returns the workflow parameters and component parameters it writes back.
func savedA2AComponent(t *testing.T, saved map[string]any, req UpdateComponentBuildParametersRequest) (map[string]any, map[string]any) {
	t.Helper()
	var component map[string]any
	require.NoError(t, json.Unmarshal([]byte(legacyA2AComponentJSON), &component))
	workflowParams := component["spec"].(map[string]any)["workflow"].(map[string]any)["parameters"].(map[string]any)
	for k, v := range saved {
		workflowParams[k] = v
	}
	body, err := json.Marshal(component)
	require.NoError(t, err)

	var sent struct {
		Spec struct {
			Parameters map[string]any `json:"parameters"`
			Workflow   struct {
				Parameters map[string]any `json:"parameters"`
			} `json:"workflow"`
		} `json:"spec"`
	}
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			require.NoError(t, json.NewDecoder(r.Body).Decode(&sent))
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(body)
	}))
	req.AgentType = AgentTypeConfig{Type: "agent-api", SubType: "a2a-agent"}
	require.NoError(t, client.UpdateComponentBuildParameters(context.Background(), "acme", "proj", "trip-planner", req))
	require.NotNil(t, sent.Spec.Workflow.Parameters, "expected the update to PUT the component back")
	return sent.Spec.Workflow.Parameters, sent.Spec.Parameters
}

func TestA2ABasePathIsSavedOnUpdate(t *testing.T) {
	params, componentParams := savedA2AComponent(t, nil, UpdateComponentBuildParametersRequest{
		InputInterface: &InputInterfaceConfig{Type: "HTTP", Port: 9099, BasePath: "/v1"},
	})

	assert.Equal(t, "/v1", params["a2aBasePath"])
	endpoints := params["endpoints"].([]any)
	assert.Equal(t, "/", endpoints[0].(map[string]any)["basePath"], "the endpoint keeps the A2A default")
	assert.NotContains(t, componentParams, "basePath")
}

func TestA2ABasePathIsRemovedWhenCleared(t *testing.T) {
	params, _ := savedA2AComponent(t, map[string]any{"a2aBasePath": "/v1"}, UpdateComponentBuildParametersRequest{
		InputInterface: &InputInterfaceConfig{Type: "HTTP", Port: 9099},
	})
	assert.NotContains(t, params, "a2aBasePath")
}

// legacyA2AEndpointAt is the saved endpoints of an agent created through the API before the base path existed, with
// its base path on the endpoint.
func legacyA2AEndpointAt(path string) map[string]any {
	return map[string]any{"endpoints": []any{map[string]any{
		"name": "trip-planner-endpoint", "type": "HTTP", "port": 9099, "basePath": path,
	}}}
}

func savedEndpointPath(t *testing.T, params map[string]any) any {
	t.Helper()
	endpoints := params["endpoints"].([]any)
	require.Len(t, endpoints, 1)
	return endpoints[0].(map[string]any)["basePath"]
}

// A save that sets no base path keeps a legacy agent's endpoint path, which its upstream is forwarded to; only setting
// a base path moves it to the new model.
func TestA2ALegacyEndpointPathIsKeptOnUpdate(t *testing.T) {
	params, _ := savedA2AComponent(t, legacyA2AEndpointAt("/v1"), UpdateComponentBuildParametersRequest{
		InputInterface: &InputInterfaceConfig{Type: "HTTP", Port: 9099},
	})
	assert.Equal(t, "/v1", savedEndpointPath(t, params))
	assert.NotContains(t, params, "a2aBasePath")

	params, _ = savedA2AComponent(t, legacyA2AEndpointAt("/v1"), UpdateComponentBuildParametersRequest{
		InputInterface: &InputInterfaceConfig{Type: "HTTP", Port: 9099, BasePath: "/a2a"},
	})
	assert.Equal(t, "/", savedEndpointPath(t, params))
	assert.Equal(t, "/a2a", params["a2aBasePath"])

	params, _ = savedA2AComponent(t, legacyA2AEndpointAt("/"), UpdateComponentBuildParametersRequest{
		InputInterface: &InputInterfaceConfig{Type: "HTTP", Port: 9099},
	})
	assert.Equal(t, "/", savedEndpointPath(t, params))
}

// A legacy agent reads back no base path, but a client that resends the path it created the agent with (an IaC tool
// replaying its spec) means no change, not a move to the new model, which would stop matching the image it serves.
func TestA2ALegacyEndpointPathResentIsKeptOnUpdate(t *testing.T) {
	params, _ := savedA2AComponent(t, legacyA2AEndpointAt("/api"), UpdateComponentBuildParametersRequest{
		InputInterface: &InputInterfaceConfig{Type: "HTTP", Port: 9099, BasePath: "/api"},
	})
	assert.Equal(t, "/api", savedEndpointPath(t, params))
	assert.NotContains(t, params, "a2aBasePath")

	saved := legacyA2AEndpointAt("/")
	saved["a2aBasePath"] = "/api"
	params, _ = savedA2AComponent(t, saved, UpdateComponentBuildParametersRequest{
		InputInterface: &InputInterfaceConfig{Type: "HTTP", Port: 9099, BasePath: "/api"},
	})
	assert.Equal(t, "/", savedEndpointPath(t, params))
	assert.Equal(t, "/api", params["a2aBasePath"])
}

func TestA2ABasePathIsKeptWhenTheInterfaceIsNotSent(t *testing.T) {
	params, _ := savedA2AComponent(t, map[string]any{"a2aBasePath": "/v1"}, UpdateComponentBuildParametersRequest{})
	assert.Equal(t, "/v1", params["a2aBasePath"])
}

func convertA2AComponent(t *testing.T, mutate func(component map[string]any)) *gen.Component {
	t.Helper()
	var raw map[string]any
	require.NoError(t, json.Unmarshal([]byte(legacyA2AComponentJSON), &raw))
	if mutate != nil {
		mutate(raw)
	}
	body, err := json.Marshal(raw)
	require.NoError(t, err)
	var component gen.Component
	require.NoError(t, json.Unmarshal(body, &component))
	return &component
}

// The endpoint's "/" is not a base path: reading a legacy agent must not offer it back, or the next save would
// publish the agent at the root.
func TestA2ABasePathReadBackIgnoresTheEndpoint(t *testing.T) {
	agent, err := convertComponentFromTyped(convertA2AComponent(t, nil))
	require.NoError(t, err)
	require.NotNil(t, agent.InputInterface)
	assert.Equal(t, "", agent.InputInterface.BasePath)
	assert.Equal(t, "", agent.A2ABasePath)

	agent, err = convertComponentFromTyped(convertA2AComponent(t, func(c map[string]any) {
		c["spec"].(map[string]any)["workflow"].(map[string]any)["parameters"].(map[string]any)["a2aBasePath"] = "/"
	}))
	require.NoError(t, err)
	assert.Equal(t, "/", agent.InputInterface.BasePath)
	assert.Equal(t, "/", agent.A2ABasePath)
}

// A legacy agent's endpoint path is what it serves at; it is kept apart from the base path it reads back.
func TestA2ALegacyEndpointPathReadBack(t *testing.T) {
	agent, err := convertComponentFromTyped(convertA2AComponent(t, func(c map[string]any) {
		params := c["spec"].(map[string]any)["workflow"].(map[string]any)["parameters"].(map[string]any)
		params["endpoints"].([]any)[0].(map[string]any)["basePath"] = "/foo"
	}))
	require.NoError(t, err)
	assert.Equal(t, "", agent.InputInterface.BasePath)
	assert.Equal(t, "/foo", agent.A2ALegacyEndpointPath)

	agent, err = convertComponentFromTyped(convertA2AComponent(t, nil))
	require.NoError(t, err)
	assert.Equal(t, "", agent.A2ALegacyEndpointPath)
}

func TestA2ABasePathReadBackLeavesOtherAgentsAlone(t *testing.T) {
	agent, err := convertComponentFromTyped(convertA2AComponent(t, func(c map[string]any) {
		c["metadata"].(map[string]any)["labels"] = map[string]any{"openchoreo.dev/agent-sub-type": "custom-api"}
	}))
	require.NoError(t, err)
	assert.Equal(t, "/", agent.InputInterface.BasePath)
}

// A kind agent has no build parameters; its base path is the annotation written when it was created.
func TestA2ABasePathReadBackForAKindAgent(t *testing.T) {
	agent, err := convertComponentFromTyped(convertA2AComponent(t, func(c map[string]any) {
		c["metadata"].(map[string]any)["labels"] = map[string]any{
			"openchoreo.dev/agent-sub-type": "a2a-agent", "openchoreo.dev/build-source": "kind",
		}
		c["metadata"].(map[string]any)["annotations"] = map[string]any{"openchoreo.dev/a2a-base-path": "/v1"}
		delete(c["spec"].(map[string]any), "workflow")
	}))
	require.NoError(t, err)
	assert.Equal(t, "/v1", agent.A2ABasePath)
}

func TestA2ABasePathAnnotationOnAKindAgent(t *testing.T) {
	req := a2aRequest("/v1")
	req.Repository = nil
	req.AgentKind = &AgentKindRef{Name: "trip", Version: "v1"}

	body, err := buildInternalAgentFromKindComponentRequestBody("ns", "proj", req)
	require.NoError(t, err)
	require.NotNil(t, body.Metadata.Annotations)
	assert.Equal(t, "/v1", (*body.Metadata.Annotations)["openchoreo.dev/a2a-base-path"])

	req.InputInterface.BasePath = ""
	body, err = buildInternalAgentFromKindComponentRequestBody("ns", "proj", req)
	require.NoError(t, err)
	assert.NotContains(t, *body.Metadata.Annotations, "openchoreo.dev/a2a-base-path")
}

// A build records the base path it was built with, which is what a release built from it serves.
func TestA2ABasePathOfABuild(t *testing.T) {
	run := func(params string) *gen.WorkflowRun {
		var r gen.WorkflowRun
		require.NoError(t, json.Unmarshal([]byte(`{"metadata":{"name":"trip-planner-build-1"},
			"spec":{"workflow":{"name":"amp-docker","parameters":`+params+`}}}`), &r))
		return &r
	}
	endpoints := `"endpoints":[{"name":"trip-planner-endpoint","type":"HTTP","port":9099,"basePath":"/"}]`

	details, err := toBuildDetailsResponse(run(`{`+endpoints+`,"a2aBasePath":"/v1"}`), "trip-planner", "proj")
	require.NoError(t, err)
	assert.Equal(t, "/v1", details.A2ABasePath)

	details, err = toBuildDetailsResponse(run(`{`+endpoints+`}`), "trip-planner", "proj")
	require.NoError(t, err)
	assert.Equal(t, "", details.A2ABasePath)
}

// A build list entry carries the base path too, so finding a build by its image needs no second read.
func TestA2ABasePathOfABuildListEntry(t *testing.T) {
	var r gen.WorkflowRun
	require.NoError(t, json.Unmarshal([]byte(`{"metadata":{"name":"trip-planner-build-1"},
		"spec":{"workflow":{"name":"amp-docker","parameters":{"a2aBasePath":"/v1"}}}}`), &r))

	build, err := toWorkflowRunBuild(&r, "trip-planner", "proj")
	require.NoError(t, err)
	assert.Equal(t, "/v1", build.A2ABasePath)
}
