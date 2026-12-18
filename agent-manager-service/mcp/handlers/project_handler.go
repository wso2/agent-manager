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

package handlers

import (
	"context"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv2"
	"github.com/wso2/agent-manager/agent-manager-service/services"
)

// ProjectHandler bridges MCP project tools to the infra resource manager service.
type ProjectHandler struct {
	infraSvc services.InfraResourceManager
	// events, when set, drops a deleted project's event subscriptions, as the REST route does.
	events services.EventsCleaner
}

// NewProjectHandler returns the project handler; events may be nil.
func NewProjectHandler(infraSvc services.InfraResourceManager, events services.EventsCleaner) *ProjectHandler {
	return &ProjectHandler{infraSvc: infraSvc, events: events}
}

func (h *ProjectHandler) ListProjects(ctx context.Context, ouID string, limit int, offset int) ([]*models.ProjectResponse, int32, error) {
	return h.infraSvc.ListProjects(ctx, ouID, limit, offset)
}

func (h *ProjectHandler) CreateProject(ctx context.Context, ouID string, payload apiv2.CreateProjectRequest) (*models.ProjectResponse, error) {
	return h.infraSvc.CreateProject(ctx, ouID, payload)
}

func (h *ProjectHandler) GetProject(ctx context.Context, ouID string, projectName string) (*models.ProjectResponse, error) {
	return h.infraSvc.GetProject(ctx, ouID, projectName)
}

func (h *ProjectHandler) UpdateProject(ctx context.Context, ouID string, projectName string, payload apiv2.UpdateProjectRequest) (*models.ProjectResponse, error) {
	return h.infraSvc.UpdateProject(ctx, ouID, projectName, payload)
}

func (h *ProjectHandler) DeleteProject(ctx context.Context, ouID string, projectName string) error {
	if err := h.infraSvc.DeleteProject(ctx, ouID, projectName); err != nil {
		return err
	}
	if h.events != nil {
		h.events.RemoveForProject(ctx, ouID, projectName)
	}
	return nil
}
