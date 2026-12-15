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
package services

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/clients/clientmocks"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

func TestRegistryRequestCount_LimitsTheOrganization(t *testing.T) {
	var c registryRequestCount
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	for i := 0; i < registryRequestsPerOrg; i++ {
		require.NoError(t, c.take("acme", now))
	}
	require.ErrorIs(t, c.take("acme", now), utils.ErrAgentRegistryRequestLimit)
	require.NoError(t, c.take("another-org", now), "another organization has its own count")
}

func TestRegistryRequestCount_StartsAgainAfterAMinute(t *testing.T) {
	var c registryRequestCount
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	for i := 0; i < registryRequestsPerOrg; i++ {
		require.NoError(t, c.take("acme", now))
	}
	require.ErrorIs(t, c.take("acme", now.Add(59*time.Second)), utils.ErrAgentRegistryRequestLimit)
	require.NoError(t, c.take("acme", now.Add(time.Minute)))
}

func TestRegistryRequestCount_RefusedCountsNothing(t *testing.T) {
	var c registryRequestCount
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	for i := 0; i < registryRequestsPerOrg; i++ {
		require.NoError(t, c.take("acme", now))
	}
	for i := 0; i < 5; i++ {
		require.ErrorIs(t, c.take("acme", now), utils.ErrAgentRegistryRequestLimit)
	}
	assert.Equal(t, registryRequestsPerOrg, c.counts["org:acme"])
}

// registryLimitOCClient answers the registry list with no agents, the registry
// agent as not found (it lives in another project) and the plain agent as not
// found.
func registryLimitOCClient() *clientmocks.OpenChoreoClientMock {
	return &clientmocks.OpenChoreoClientMock{
		GetOrganizationFunc: func(context.Context, string) (*models.OrganizationResponse, error) {
			return &models.OrganizationResponse{}, nil
		},
		ListProjectsFunc: func(context.Context, string) ([]*models.ProjectResponse, error) {
			return []*models.ProjectResponse{}, nil
		},
		ListEnvironmentsFunc: func(context.Context, string) ([]*models.EnvironmentResponse, error) {
			return []*models.EnvironmentResponse{}, nil
		},
		ListDeploymentPipelinesFunc: func(context.Context, string) ([]*models.DeploymentPipelineResponse, error) {
			return []*models.DeploymentPipelineResponse{}, nil
		},
		ListAgentDeploymentStatesFunc: func(context.Context, string, []string) ([]models.AgentDeploymentState, error) {
			return []models.AgentDeploymentState{}, nil
		},
		GetProjectFunc: func(context.Context, string, string) (*models.ProjectResponse, error) {
			return &models.ProjectResponse{Name: "proj1"}, nil
		},
		GetComponentFunc: func(_ context.Context, _, _, name string) (*models.AgentResponse, error) {
			if name == "missing" {
				return nil, utils.ErrNotFound
			}
			return &models.AgentResponse{Name: name, ProjectName: "another-project"}, nil
		},
		GetDeploymentsFunc: func(context.Context, string, string, string, string) ([]*models.DeploymentResponse, error) {
			return []*models.DeploymentResponse{}, nil
		},
	}
}

// The registry list and agent share one count per organization; the plain list
// and agent are not counted; past the limit the Platform API is not called.
func TestAgentRegistryViewsShareOneLimit(t *testing.T) {
	oc := registryLimitOCClient()
	s := &agentManagerService{ocClient: oc, logger: discardLogger()}
	ctx := context.Background()

	for i := 0; i < registryRequestsPerOrg+10; i++ {
		_, err := s.ListOrgAgents(ctx, "acme")
		require.NoError(t, err)
		_, err = s.GetAgent(ctx, "acme", "proj1", "missing")
		require.ErrorIs(t, err, utils.ErrAgentNotFound)
	}
	for i := 0; i < registryRequestsPerOrg/2; i++ {
		_, err := s.ListOrgAgentRegistry(ctx, "acme")
		require.NoError(t, err)
		_, err = s.GetAgentWithRegistry(ctx, "acme", "proj1", "notes")
		require.ErrorIs(t, err, utils.ErrAgentNotFound)
	}

	orgReads := len(oc.GetOrganizationCalls())
	_, err := s.ListOrgAgentRegistry(ctx, "acme")
	require.ErrorIs(t, err, utils.ErrAgentRegistryRequestLimit)
	_, err = s.GetAgentWithRegistry(ctx, "acme", "proj1", "notes")
	require.ErrorIs(t, err, utils.ErrAgentRegistryRequestLimit)
	assert.Equal(t, orgReads, len(oc.GetOrganizationCalls()), "a refused request reads nothing")

	_, err = s.ListOrgAgentRegistry(ctx, "another-org")
	require.NoError(t, err, "another organization has its own count")
}
