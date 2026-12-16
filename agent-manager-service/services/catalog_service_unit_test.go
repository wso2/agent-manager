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

package services

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/clients/clientmocks"
	"github.com/wso2/agent-manager/agent-manager-service/clients/thundersvc"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/repositories/repomocks"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

var catalogT0 = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

// catalogPlatform is a platform with two projects: alpha holds a1 (oldest) and
// a3 (newest), beta holds b2 between them.
func catalogPlatform() *repomocks.PlatformRepositoryMock {
	agents := map[string][]*models.AgentResponse{
		"alpha": {
			{Name: "a3", ProjectName: "alpha", CreatedAt: catalogT0.Add(3 * time.Hour), CreatorID: "u1", Labels: map[string]string{"team": "core"}},
			{Name: "a1", ProjectName: "alpha", CreatedAt: catalogT0.Add(1 * time.Hour), CreatorID: "u2"},
		},
		"beta": {
			{Name: "b2", ProjectName: "beta", CreatedAt: catalogT0.Add(2 * time.Hour), CreatorID: "u1", Labels: map[string]string{"team": "core"}},
		},
	}
	return &repomocks.PlatformRepositoryMock{
		GetOrganizationFunc: func(context.Context, string) (*models.OrganizationResponse, error) {
			return &models.OrganizationResponse{}, nil
		},
		ListProjectsFunc: func(context.Context, string) ([]*models.ProjectResponse, error) {
			return []*models.ProjectResponse{{Name: "alpha", DisplayName: "Alpha"}, {Name: "beta", DisplayName: "Beta"}}, nil
		},
		ListAgentsFunc: func(_ context.Context, _ string, project string) ([]*models.AgentResponse, error) {
			return agents[project], nil
		},
	}
}

func usersByID(names map[string]string) *clientmocks.IdentityClientMock {
	return &clientmocks.IdentityClientMock{
		GetUserFunc: func(_ context.Context, id string) (*thundersvc.ThunderUser, error) {
			name, ok := names[id]
			if !ok {
				return nil, &thundersvc.NotFoundError{Message: "no user"}
			}
			return &thundersvc.ThunderUser{ID: id, Attributes: map[string]any{"username": name}}, nil
		},
	}
}

func catalogNames(items []*models.CatalogAgent) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, it.Agent.Name)
	}
	return out
}

func TestCatalogListAgents_SpansProjectsNewestFirst(t *testing.T) {
	svc := NewCatalogService(catalogPlatform(), usersByID(map[string]string{"u1": "alice"}), discardLogger())

	items, total, err := svc.ListAgents(context.Background(), "ou-1", "", nil, 10, 0)

	require.NoError(t, err)
	assert.Equal(t, int32(3), total)
	assert.Equal(t, []string{"a3", "b2", "a1"}, catalogNames(items))
	assert.Equal(t, "Alpha", items[0].ProjectDisplayName)
	assert.Equal(t, "Beta", items[1].ProjectDisplayName)
}

func TestCatalogListAgents_ResolvesEachCreatorOnce(t *testing.T) {
	var lookups atomic.Int32
	users := usersByID(map[string]string{"u1": "alice"})
	get := users.GetUserFunc
	users.GetUserFunc = func(ctx context.Context, id string) (*thundersvc.ThunderUser, error) {
		lookups.Add(1)
		return get(ctx, id)
	}
	svc := NewCatalogService(catalogPlatform(), users, discardLogger())

	items, _, err := svc.ListAgents(context.Background(), "ou-1", "", nil, 10, 0)

	require.NoError(t, err)
	assert.Equal(t, int32(2), lookups.Load(), "u1 owns two agents but is looked up once")
	assert.Equal(t, &models.AgentCreatedBy{ID: "u1", Display: "alice"}, items[0].CreatedBy)
	// u2 is unknown to the identity provider: the subject stays, without a name.
	assert.Equal(t, &models.AgentCreatedBy{ID: "u2"}, items[2].CreatedBy)
}

func TestCatalogListAgents_CreatorLookupFailureKeepsSubject(t *testing.T) {
	users := &clientmocks.IdentityClientMock{
		GetUserFunc: func(context.Context, string) (*thundersvc.ThunderUser, error) {
			return nil, errors.New("identity provider down")
		},
	}
	svc := NewCatalogService(catalogPlatform(), users, discardLogger())

	items, _, err := svc.ListAgents(context.Background(), "ou-1", "", nil, 10, 0)

	require.NoError(t, err, "a creator lookup is best-effort")
	assert.Equal(t, &models.AgentCreatedBy{ID: "u1"}, items[0].CreatedBy)
}

func TestCatalogListAgents_NoCreatorMeansNoCreatedBy(t *testing.T) {
	platform := catalogPlatform()
	platform.ListAgentsFunc = func(_ context.Context, _ string, project string) ([]*models.AgentResponse, error) {
		if project != "alpha" {
			return []*models.AgentResponse{}, nil
		}
		return []*models.AgentResponse{{Name: "a1", ProjectName: "alpha", CreatedAt: catalogT0}}, nil
	}
	// GetUserFunc is nil: a lookup here would panic.
	svc := NewCatalogService(platform, &clientmocks.IdentityClientMock{}, discardLogger())

	items, _, err := svc.ListAgents(context.Background(), "ou-1", "", nil, 10, 0)

	require.NoError(t, err)
	require.Len(t, items, 1)
	assert.Nil(t, items[0].CreatedBy)
}

func TestCatalogListAgents_FiltersByProjectAndLabels(t *testing.T) {
	svc := NewCatalogService(catalogPlatform(), usersByID(nil), discardLogger())

	items, total, err := svc.ListAgents(context.Background(), "ou-1", "alpha", nil, 10, 0)
	require.NoError(t, err)
	assert.Equal(t, int32(2), total)
	assert.Equal(t, []string{"a3", "a1"}, catalogNames(items))

	items, total, err = svc.ListAgents(context.Background(), "ou-1", "", map[string]string{"team": "core"}, 10, 0)
	require.NoError(t, err)
	assert.Equal(t, int32(2), total)
	assert.Equal(t, []string{"a3", "b2"}, catalogNames(items))
}

func TestCatalogListAgents_Pages(t *testing.T) {
	svc := NewCatalogService(catalogPlatform(), usersByID(nil), discardLogger())

	items, total, err := svc.ListAgents(context.Background(), "ou-1", "", nil, 1, 1)

	require.NoError(t, err)
	assert.Equal(t, int32(3), total, "total counts every item, not the page")
	assert.Equal(t, []string{"b2"}, catalogNames(items))
}

func TestCatalogListAgents_UnknownProjectIsNotFound(t *testing.T) {
	platform := catalogPlatform()
	platform.ListAgentsFunc = nil // must not be reached
	svc := NewCatalogService(platform, usersByID(nil), discardLogger())

	_, _, err := svc.ListAgents(context.Background(), "ou-1", "gamma", nil, 10, 0)

	assert.ErrorIs(t, err, utils.ErrProjectNotFound)
}

func TestCatalogListAgents_RepositoryErrorIsNotNotFound(t *testing.T) {
	platform := catalogPlatform()
	platform.ListProjectsFunc = func(context.Context, string) ([]*models.ProjectResponse, error) {
		return nil, errors.New("database down")
	}
	svc := NewCatalogService(platform, usersByID(nil), discardLogger())

	_, _, err := svc.ListAgents(context.Background(), "ou-1", "", nil, 10, 0)

	require.Error(t, err)
	assert.NotErrorIs(t, err, utils.ErrProjectNotFound)
	assert.NotErrorIs(t, err, utils.ErrAgentNotFound)
}

func TestCatalogListAgents_UnknownOrganization(t *testing.T) {
	platform := catalogPlatform()
	platform.GetOrganizationFunc = func(context.Context, string) (*models.OrganizationResponse, error) {
		return nil, utils.ErrOrganizationNotFound
	}
	platform.ListProjectsFunc = nil // must not be reached
	svc := NewCatalogService(platform, usersByID(nil), discardLogger())

	_, _, err := svc.ListAgents(context.Background(), "ou-1", "", nil, 10, 0)

	assert.ErrorIs(t, err, utils.ErrOrganizationNotFound)
}

func TestCatalogGetAgent_ReturnsProjectNameAndCreator(t *testing.T) {
	platform := &repomocks.PlatformRepositoryMock{
		GetProjectFunc: func(_ context.Context, _ string, project string) (*models.ProjectResponse, error) {
			return &models.ProjectResponse{Name: project, DisplayName: "Alpha"}, nil
		},
		GetAgentFunc: func(_ context.Context, _ string, project, name string) (*models.AgentResponse, error) {
			return &models.AgentResponse{Name: name, ProjectName: project, CreatorID: "u1"}, nil
		},
	}
	svc := NewCatalogService(platform, usersByID(map[string]string{"u1": "alice"}), discardLogger())

	item, err := svc.GetAgent(context.Background(), "ou-1", "alpha", "a1")

	require.NoError(t, err)
	assert.Equal(t, "a1", item.Agent.Name)
	assert.Equal(t, "Alpha", item.ProjectDisplayName)
	assert.Equal(t, &models.AgentCreatedBy{ID: "u1", Display: "alice"}, item.CreatedBy)
}

func TestCatalogGetAgent_PassesNotFoundThrough(t *testing.T) {
	cases := map[string]struct {
		projectErr, agentErr, want error
	}{
		"project": {projectErr: utils.ErrProjectNotFound, want: utils.ErrProjectNotFound},
		"agent":   {agentErr: utils.ErrAgentNotFound, want: utils.ErrAgentNotFound},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			platform := &repomocks.PlatformRepositoryMock{
				GetProjectFunc: func(context.Context, string, string) (*models.ProjectResponse, error) {
					if tc.projectErr != nil {
						return nil, tc.projectErr
					}
					return &models.ProjectResponse{Name: "alpha"}, nil
				},
				GetAgentFunc: func(context.Context, string, string, string) (*models.AgentResponse, error) {
					return nil, tc.agentErr
				},
			}
			svc := NewCatalogService(platform, usersByID(nil), discardLogger())

			_, err := svc.GetAgent(context.Background(), "ou-1", "alpha", "a1")

			assert.ErrorIs(t, err, tc.want)
		})
	}
}
