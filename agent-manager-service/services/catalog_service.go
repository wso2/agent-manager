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
	"cmp"
	"context"
	"log/slog"
	"slices"
	"sync"

	"golang.org/x/sync/errgroup"

	"github.com/wso2/agent-manager/agent-manager-service/clients/thundersvc"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// catalogCreatorLookups caps the concurrent identity-provider lookups that
// resolve the creators of one page of catalog items.
const catalogCreatorLookups = 8

// CatalogService serves the organization's catalog: its agents across every
// project, read from the core's own tables.
type CatalogService interface {
	// ListAgents lists the agents of one project, or of every project when
	// projName is empty, newest first, filtered by labels and paged.
	ListAgents(ctx context.Context, ouID, projName string, labelFilter map[string]string, limit, offset int32) ([]*models.CatalogAgent, int32, error)
	// GetAgent returns one agent's catalog entry.
	GetAgent(ctx context.Context, ouID, projName, agentName string) (*models.CatalogAgent, error)
}

type catalogService struct {
	platform       repositories.PlatformRepository
	identityClient thundersvc.IdentityClient
	logger         *slog.Logger
}

// NewCatalogService creates the catalog service.
func NewCatalogService(
	platform repositories.PlatformRepository,
	identityClient thundersvc.IdentityClient,
	logger *slog.Logger,
) CatalogService {
	return &catalogService{platform: platform, identityClient: identityClient, logger: logger}
}

func (s *catalogService) ListAgents(ctx context.Context, ouID, projName string, labelFilter map[string]string, limit, offset int32) ([]*models.CatalogAgent, int32, error) {
	if _, err := s.platform.GetOrganization(ctx, ouID); err != nil {
		return nil, 0, err
	}
	projects, err := listOrgProjects(ctx, s.platform, ouID)
	if err != nil {
		return nil, 0, err
	}
	displayNames := make(map[string]string, len(projects))
	for _, p := range projects {
		displayNames[p.Name] = p.DisplayName
	}

	if projName != "" {
		if _, ok := displayNames[projName]; !ok {
			return nil, 0, utils.ErrProjectNotFound
		}
		projects = slices.DeleteFunc(projects, func(p *models.ProjectResponse) bool { return p.Name != projName })
	}
	agents, err := fetchAcrossOrgProjects(ctx, projects, ouID, s.platform.ListAgents)
	if err != nil {
		return nil, 0, err
	}

	if len(labelFilter) > 0 {
		agents = slices.DeleteFunc(agents, func(a *models.AgentResponse) bool { return !utils.LabelsMatch(a.Labels, labelFilter) })
	}
	// Newest first across the organization; project and name break ties so a
	// page is stable between requests.
	slices.SortStableFunc(agents, func(a, b *models.AgentResponse) int {
		return cmp.Or(b.CreatedAt.Compare(a.CreatedAt), cmp.Compare(a.ProjectName, b.ProjectName), cmp.Compare(a.Name, b.Name))
	})

	total := int32(len(agents))
	page := paginateSlice(agents, offset, limit)
	out := make([]*models.CatalogAgent, 0, len(page))
	for _, a := range page {
		out = append(out, &models.CatalogAgent{Agent: a, ProjectDisplayName: displayNames[a.ProjectName]})
	}
	s.resolveCreators(ctx, out)
	return out, total, nil
}

func (s *catalogService) GetAgent(ctx context.Context, ouID, projName, agentName string) (*models.CatalogAgent, error) {
	project, err := s.platform.GetProject(ctx, ouID, projName)
	if err != nil {
		return nil, err
	}
	agent, err := s.platform.GetAgent(ctx, ouID, projName, agentName)
	if err != nil {
		return nil, err
	}
	out := &models.CatalogAgent{Agent: agent, ProjectDisplayName: project.DisplayName}
	s.resolveCreators(ctx, []*models.CatalogAgent{out})
	return out, nil
}

// resolveCreators sets CreatedBy on each item from the creator subject stored on
// the agent, looking each distinct subject up once. A failed lookup is not an
// error: the item keeps the subject without a name.
func (s *catalogService) resolveCreators(ctx context.Context, items []*models.CatalogAgent) {
	// The distinct creators, as a slice: the lookups write names while this is read.
	seen := map[string]bool{}
	var ids []string
	for _, it := range items {
		if id := it.Agent.CreatorID; id != "" && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	names := make(map[string]string, len(ids))
	if len(ids) > 0 && s.identityClient != nil {
		var mu sync.Mutex
		var g errgroup.Group
		g.SetLimit(catalogCreatorLookups)
		for _, id := range ids {
			g.Go(func() error {
				name := s.creatorName(ctx, id)
				mu.Lock()
				names[id] = name
				mu.Unlock()
				return nil
			})
		}
		_ = g.Wait() // the lookups never fail; see creatorName
	}
	for _, it := range items {
		if id := it.Agent.CreatorID; id != "" {
			it.CreatedBy = &models.AgentCreatedBy{ID: id, Display: names[id]}
		}
	}
}

// creatorName is the user's name for a creator subject, or "" when the user
// cannot be found or the lookup fails.
func (s *catalogService) creatorName(ctx context.Context, id string) string {
	user, err := s.identityClient.GetUser(ctx, id)
	if err != nil || user == nil {
		if err != nil && !thundersvc.IsNotFound(err) {
			s.logger.Warn("Failed to resolve catalog item creator", "userID", id, "error", err)
		}
		return ""
	}
	return userDisplayName(user)
}
