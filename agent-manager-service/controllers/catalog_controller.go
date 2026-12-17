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

package controllers

import (
	"net/http"

	"github.com/wso2/agent-manager/agent-manager-service/middleware"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/logger"
	"github.com/wso2/agent-manager/agent-manager-service/services"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// catalogKindAgent is the kind of an agent's catalog item.
const catalogKindAgent = "agent"

// CatalogController serves the organization's catalog.
type CatalogController interface {
	ListCatalogItems(w http.ResponseWriter, r *http.Request)
	GetCatalogAgent(w http.ResponseWriter, r *http.Request)
}

type catalogController struct {
	catalogService services.CatalogService
}

// NewCatalogController returns a new CatalogController.
func NewCatalogController(catalogService services.CatalogService) CatalogController {
	return &catalogController{catalogService: catalogService}
}

func (c *catalogController) ListCatalogItems(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	log := logger.GetLogger(ctx)
	ouID := middleware.OUIDFromRequest(r)
	// Optional: without a project the catalog spans every project in the org.
	projName := r.URL.Query().Get(utils.QueryParamProject)
	limit, offset, labelFilter, ok := parseAgentListQuery(w, r, "ListCatalogItems")
	if !ok {
		return
	}

	items, total, err := c.catalogService.ListAgents(ctx, ouID, projName, labelFilter, limit, offset)
	if err != nil {
		log.Error("ListCatalogItems: failed to list catalog items", "error", err)
		HandleCommonErrors(w, err, "Failed to list catalog items")
		return
	}

	list := make([]apiv1.CatalogItem, 0, len(items))
	for _, it := range items {
		list = append(list, catalogItem(it))
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, apiv1.CatalogItemListResponse{
		Count:      int32(len(list)),
		List:       list,
		Pagination: apiv1.Pagination{Limit: &limit, Offset: &offset, Total: &total},
	})
}

func (c *catalogController) GetCatalogAgent(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	log := logger.GetLogger(ctx)
	ouID := middleware.OUIDFromRequest(r)
	projName, ok := requireProject(w, r)
	if !ok {
		return
	}
	agentName := r.PathValue(utils.PathParamAgentName)

	it, err := c.catalogService.GetAgent(ctx, ouID, projName, agentName)
	if err != nil {
		log.Error("GetCatalogAgent: failed to get catalog agent", "error", err)
		HandleCommonErrors(w, err, "Failed to get catalog agent")
		return
	}

	item := catalogItem(it)
	out := apiv1.CatalogAgent{
		Kind:        item.Kind,
		Name:        item.Name,
		DisplayName: item.DisplayName,
		Description: item.Description,
		Project:     item.Project,
		Labels:      item.Labels,
		CreatedBy:   item.CreatedBy,
		CreatedAt:   item.CreatedAt,
		UpdatedAt:   item.UpdatedAt,
	}
	if id := identityDocument(it.Agent.Identity); id != nil {
		out.Identity = *apiv1.NewNullableAgentIdentity(id)
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, out)
}

// catalogItem renders an agent as a catalog item.
func catalogItem(it *models.CatalogAgent) apiv1.CatalogItem {
	a := it.Agent
	item := apiv1.CatalogItem{
		Kind:        catalogKindAgent,
		Name:        a.Name,
		DisplayName: a.DisplayName,
		Project:     apiv1.CatalogProjectRef{Name: a.ProjectName, DisplayName: it.ProjectDisplayName},
		CreatedAt:   a.CreatedAt,
		UpdatedAt:   a.UpdatedAt,
	}
	if a.Description != "" {
		item.Description = &a.Description
	}
	if len(a.Labels) > 0 {
		labels := a.Labels
		item.Labels = &labels
	}
	if it.CreatedBy != nil {
		createdBy := apiv1.CatalogCreatedBy{Id: it.CreatedBy.ID}
		if it.CreatedBy.Display != "" {
			createdBy.DisplayName = &it.CreatedBy.Display
		}
		item.CreatedBy = &createdBy
	}
	return item
}
