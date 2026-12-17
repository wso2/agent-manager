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

package services

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/clients/clientmocks"
	"github.com/wso2/agent-manager/agent-manager-service/clients/openchoreosvc/client"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// An A2A build's endpoint basePath is "/" whatever its base path; the agent gets the base path the build recorded.
func TestKindAgentInputInterfaceTakesTheBuildsA2ABasePath(t *testing.T) {
	build := &models.BuildDetailsResponse{
		BuildResponse:  models.BuildResponse{A2ABasePath: "/v1"},
		InputInterface: &models.InputInterface{Type: "HTTP", Port: 9099, BasePath: "/"},
	}

	iface := kindAgentInputInterface("a2a-agent", build, nil)

	require.NotNil(t, iface)
	assert.Equal(t, "/v1", *iface.BasePath)
	assert.Equal(t, int32(9099), *iface.Port)
}

// A build from before the base path existed recorded none: the agent keeps /rpc and /rest, not the root.
func TestKindAgentInputInterfaceIgnoresALegacyA2AEndpoint(t *testing.T) {
	build := &models.BuildDetailsResponse{InputInterface: &models.InputInterface{Type: "HTTP", Port: 9099, BasePath: "/"}}

	iface := kindAgentInputInterface("a2a-agent", build, nil)

	require.NotNil(t, iface)
	assert.Equal(t, "", *iface.BasePath)
}

func TestKindAgentInputInterfaceKeepsACustomAPIsBasePath(t *testing.T) {
	build := &models.BuildDetailsResponse{
		InputInterface: &models.InputInterface{
			Type: "HTTP", Port: 8080, BasePath: "/api",
			Schema: &models.InputInterfaceSchema{Path: "/openapi.yaml"},
		},
	}

	iface := kindAgentInputInterface("custom-api", build, nil)

	require.NotNil(t, iface)
	assert.Equal(t, "/api", *iface.BasePath)
	assert.Equal(t, "/openapi.yaml", *iface.Schema.Path)
}

// Without a readable build the source agent's interface stands in; its read-back already carries the A2A base path.
func TestKindAgentInputInterfaceFallsBackToTheSourceAgent(t *testing.T) {
	source := &models.AgentResponse{
		InputInterface: &models.InputInterface{Type: "HTTP", Port: 9099, BasePath: "/v2"},
		A2ABasePath:    "/v2",
	}

	iface := kindAgentInputInterface("a2a-agent", nil, source)

	require.NotNil(t, iface)
	assert.Equal(t, "/v2", *iface.BasePath)
	assert.Nil(t, kindAgentInputInterface("a2a-agent", nil, &models.AgentResponse{}))
}

// A build from before the base path existed served at its endpoint's path, so the agent keeps that path on its own
// endpoint and records no base path; any newer build keeps "/" on the endpoint and its base path in the annotation.
func TestKindAgentKeepsALegacyBuildsEndpointPath(t *testing.T) {
	legacy := &models.BuildDetailsResponse{InputInterface: &models.InputInterface{Type: "HTTP", Port: 9099, BasePath: "/v1"}}
	current := &models.BuildDetailsResponse{
		BuildResponse:  models.BuildResponse{A2ABasePath: "/v1"},
		InputInterface: &models.InputInterface{Type: "HTTP", Port: 9099, BasePath: "/"},
	}
	root := &models.BuildDetailsResponse{InputInterface: &models.InputInterface{Type: "HTTP", Port: 9099, BasePath: "/"}}

	assert.Equal(t, "/v1", kindAgentLegacyA2AEndpointPath("a2a-agent", legacy, nil))
	assert.Equal(t, "", kindAgentLegacyA2AEndpointPath("a2a-agent", current, nil))
	assert.Equal(t, "", kindAgentLegacyA2AEndpointPath("a2a-agent", root, nil))
	assert.Equal(t, "", kindAgentLegacyA2AEndpointPath("custom-api", legacy, nil))
	assert.Equal(t, "", kindAgentLegacyA2AEndpointPath("a2a-agent", nil, nil))
}

func TestKindWorkloadEndpointsKeepTheA2AEndpointAtTheRoot(t *testing.T) {
	req := client.CreateComponentRequest{
		Name:           "trip",
		AgentType:      client.AgentTypeConfig{Type: "agent-api", SubType: "a2a-agent"},
		InputInterface: &client.InputInterfaceConfig{Type: "HTTP", Port: 9099, BasePath: "/v1"},
	}
	assert.Equal(t, "/", kindWorkloadEndpoints(req)[0].BasePath)

	req.InputInterface.BasePath = ""
	req.LegacyA2AEndpointPath = "/v1"
	assert.Equal(t, "/v1", kindWorkloadEndpoints(req)[0].BasePath)

	req.AgentType.SubType = "custom-api"
	req.InputInterface.BasePath = "/api"
	req.LegacyA2AEndpointPath = ""
	assert.Equal(t, "/api", kindWorkloadEndpoints(req)[0].BasePath)
}

// A version's build can be gone while the source agent lives (it was published from another agent's build, later
// deleted): the source agent's own endpoint then tells whether it predates the base path.
func TestKindAgentKeepsALegacySourceAgentsEndpointPath(t *testing.T) {
	legacy := &models.AgentResponse{
		InputInterface: &models.InputInterface{Type: "HTTP", Port: 9099}, A2ALegacyEndpointPath: "/foo",
	}
	current := &models.AgentResponse{
		InputInterface: &models.InputInterface{Type: "HTTP", Port: 9099, BasePath: "/v1"}, A2ABasePath: "/v1",
	}
	build := &models.BuildDetailsResponse{InputInterface: &models.InputInterface{Type: "HTTP", Port: 9099, BasePath: "/"}}

	assert.Equal(t, "/foo", kindAgentLegacyA2AEndpointPath("a2a-agent", nil, legacy))
	assert.Equal(t, "", kindAgentLegacyA2AEndpointPath("a2a-agent", nil, current))
	assert.Equal(t, "", kindAgentLegacyA2AEndpointPath("a2a-agent", build, legacy), "the build, when there is one, decides")
	assert.Equal(t, "", kindAgentLegacyA2AEndpointPath("custom-api", nil, legacy))
}

func kindVersionBuildWith(err error) (*models.BuildDetailsResponse, error) {
	oc := &clientmocks.OpenChoreoClientMock{
		GetBuildByNameFunc: func(context.Context, string, string) (*models.BuildDetailsResponse, error) {
			return nil, err
		},
	}
	svc := &agentManagerService{ocClient: oc, logger: testLogger()}
	return svc.kindVersionBuild(context.Background(), "ou", &models.AgentKindVersion{
		Version: "1.0.0", BuildName: "run-1", Kind: &models.AgentKind{Name: "travel"},
	})
}

// Only a build that is gone falls back to the source agent; any other failure fails the create rather than guess.
func TestKindVersionBuildFailsOnALookupError(t *testing.T) {
	build, err := kindVersionBuildWith(fmt.Errorf("%w: workflow run", utils.ErrNotFound))
	require.NoError(t, err)
	assert.Nil(t, build)

	lookupErr := errors.New("503 service unavailable")
	_, err = kindVersionBuildWith(lookupErr)
	require.ErrorIs(t, err, lookupErr)
	assert.NotErrorIs(t, err, utils.ErrNotFound)
}
