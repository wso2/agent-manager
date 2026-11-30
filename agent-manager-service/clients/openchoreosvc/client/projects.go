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
	"fmt"
	"net/http"
	"time"

	ocapi "github.com/wso2/agent-manager/agent-manager-service/clients/openchoreosvc/gen"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// projectTypeKind is the kind agent-manager references in Project.spec.type.
// Declared as a package var because the generated field is a pointer.
var projectTypeKind = ocapi.ProjectTypeRefKindProjectType

func (c *openChoreoClient) CreateProject(ctx context.Context, ouID string, req CreateProjectRequest) error {
	namespaceName := c.NamespaceFor(ouID)
	annotations := map[string]string{
		string(AnnotationKeyDisplayName): req.DisplayName,
		string(AnnotationKeyDescription): req.Description,
	}
	apiReq := ocapi.CreateProjectJSONRequestBody{
		Metadata: ocapi.ObjectMeta{
			Name:        req.Name,
			Namespace:   &namespaceName,
			Annotations: &annotations,
		},
		Spec: &ocapi.ProjectSpec{
			// Required from OpenChoreo 1.2.0, and immutable once set, so it has
			// to be correct on create. See DefaultProjectTypeName for why this
			// is the namespaced kind.
			Type: &ocapi.ProjectTypeRef{
				Kind: &projectTypeKind,
				Name: DefaultProjectTypeName,
			},
			DeploymentPipelineRef: &struct {
				Kind *ocapi.ProjectSpecDeploymentPipelineRefKind `json:"kind,omitempty"`
				Name string                                      `json:"name"`
			}{
				Name: req.DeploymentPipeline,
			},
		},
	}

	resp, err := c.ocClient.CreateProjectWithResponse(ctx, namespaceName, apiReq)
	if err != nil {
		return fmt.Errorf("failed to create project: %w", err)
	}

	if resp.StatusCode() != http.StatusCreated && resp.StatusCode() != http.StatusOK {
		return terminatingConflict(handleErrorResponse(resp.StatusCode(), ErrorResponses{
			JSON400: resp.JSON400,
			JSON401: resp.JSON401,
			JSON403: resp.JSON403,
			JSON409: resp.JSON409,
			JSON500: resp.JSON500,
		}), "project", req.Name, func() (*ocapi.ObjectMeta, error) {
			getResp, getErr := c.ocClient.GetProjectWithResponse(ctx, namespaceName, req.Name)
			if getErr != nil || getResp.JSON200 == nil {
				return nil, getErr
			}
			return &getResp.JSON200.Metadata, nil
		})
	}

	return nil
}

func (c *openChoreoClient) GetProject(ctx context.Context, ouID, projectName string) (*models.ProjectResponse, error) {
	namespaceName := c.NamespaceFor(ouID)
	resp, err := c.ocClient.GetProjectWithResponse(ctx, namespaceName, projectName)
	if err != nil {
		return nil, fmt.Errorf("failed to get project: %w", err)
	}

	if resp.StatusCode() == http.StatusNotFound {
		return nil, fmt.Errorf("project %s: %w", projectName, utils.ErrProjectNotFound)
	}

	if resp.StatusCode() != http.StatusOK {
		return nil, handleErrorResponse(resp.StatusCode(), ErrorResponses{
			JSON401: resp.JSON401,
			JSON403: resp.JSON403,
			JSON404: resp.JSON404,
			JSON500: resp.JSON500,
		})
	}

	if resp.JSON200 == nil {
		return nil, fmt.Errorf("empty response from get project")
	}

	return convertProjectToResponse(resp.JSON200), nil
}

func (c *openChoreoClient) PatchProject(ctx context.Context, ouID, projectName string, req PatchProjectRequest) error {
	namespaceName := c.NamespaceFor(ouID)
	// Get the project
	resp, err := c.ocClient.GetProjectWithResponse(ctx, namespaceName, projectName)
	if err != nil {
		return fmt.Errorf("failed to get project: %w", err)
	}
	if resp.StatusCode() != http.StatusOK {
		return handleErrorResponse(resp.StatusCode(), ErrorResponses{
			JSON401: resp.JSON401,
			JSON403: resp.JSON403,
			JSON404: resp.JSON404,
			JSON500: resp.JSON500,
		})
	}
	if resp.JSON200 == nil {
		return fmt.Errorf("invalid project response")
	}

	project := resp.JSON200

	// Update annotations
	if project.Metadata.Annotations == nil {
		annotations := make(map[string]string)
		project.Metadata.Annotations = &annotations
	}
	(*project.Metadata.Annotations)[string(AnnotationKeyDisplayName)] = req.DisplayName
	(*project.Metadata.Annotations)[string(AnnotationKeyDescription)] = req.Description

	// Update spec
	if project.Spec == nil {
		project.Spec = &ocapi.ProjectSpec{}
	}
	project.Spec.DeploymentPipelineRef = &struct {
		Kind *ocapi.ProjectSpecDeploymentPipelineRefKind `json:"kind,omitempty"`
		Name string                                      `json:"name"`
	}{
		Name: req.DeploymentPipeline,
	}

	// Update the project
	updateResp, err := c.ocClient.UpdateProjectWithResponse(ctx, namespaceName, projectName, *project)
	if err != nil {
		return fmt.Errorf("failed to update project: %w", err)
	}
	if updateResp.StatusCode() != http.StatusOK {
		return handleErrorResponse(updateResp.StatusCode(), ErrorResponses{
			JSON401: updateResp.JSON401,
			JSON403: updateResp.JSON403,
			JSON404: updateResp.JSON404,
			JSON500: updateResp.JSON500,
		})
	}

	return nil
}

func (c *openChoreoClient) DeleteProject(ctx context.Context, ouID, projectName string) error {
	namespaceName := c.NamespaceFor(ouID)
	resp, err := c.ocClient.DeleteProjectWithResponse(ctx, namespaceName, projectName)
	if err != nil {
		return fmt.Errorf("failed to delete project: %w", err)
	}

	if resp.StatusCode() != http.StatusOK && resp.StatusCode() != http.StatusNoContent {
		return handleErrorResponse(resp.StatusCode(), ErrorResponses{
			JSON401: resp.JSON401,
			JSON403: resp.JSON403,
			JSON404: resp.JSON404,
			JSON500: resp.JSON500,
		})
	}

	return nil
}

// ListProjects returns every project in the organization. OpenChoreo pages the list (20 per
// page unless asked for more), so reading only the first page would silently drop every
// project past it. Follow the cursor so callers always see the complete set, and fail rather
// than return part of it.
func (c *openChoreoClient) ListProjects(ctx context.Context, ouID string) ([]*models.ProjectResponse, error) {
	namespaceName := c.NamespaceFor(ouID)
	projects := []*models.ProjectResponse{}
	var cursor *ocapi.CursorParam
	seen := map[string]bool{}
	for page := 0; page < maxListPages; page++ {
		resp, err := c.ocClient.ListProjectsWithResponse(ctx, namespaceName, &ocapi.ListProjectsParams{
			Limit:  &defaultListLimit,
			Cursor: cursor,
		})
		if err != nil {
			return nil, fmt.Errorf("failed to list projects: %w", err)
		}

		if resp.StatusCode() != http.StatusOK {
			return nil, handleErrorResponse(resp.StatusCode(), ErrorResponses{
				JSON401: resp.JSON401,
				JSON403: resp.JSON403,
				JSON404: resp.JSON404,
				JSON500: resp.JSON500,
			})
		}

		if resp.JSON200 == nil {
			// No list body is an empty organization only on the first page; on a later one
			// the list was cut short, and returning the earlier pages would hide projects.
			if page == 0 {
				return projects, nil
			}
			return nil, fmt.Errorf("failed to list projects: page %d returned no project list", page+1)
		}

		items := resp.JSON200.Items
		for i := range items {
			if isTerminating(items[i].Metadata) {
				// Deleted, still held by its project-cleanup finalizer — see isTerminating.
				continue
			}
			projects = append(projects, convertProjectToResponse(&items[i]))
		}

		nextCursor := resp.JSON200.Pagination.NextCursor
		if nextCursor == nil || *nextCursor == "" {
			return projects, nil
		}
		// A cursor already followed would list the same projects again, round and round.
		if seen[*nextCursor] {
			return nil, fmt.Errorf("failed to list projects: pagination cursor %q repeated", *nextCursor)
		}
		seen[*nextCursor] = true
		next := ocapi.CursorParam(*nextCursor)
		cursor = &next
	}
	// Still more pages after the cap: the set is incomplete, so fail rather than return part of it.
	return nil, fmt.Errorf("failed to list projects: more than %d pages", maxListPages)
}

func convertProjectToResponse(p *ocapi.Project) *models.ProjectResponse {
	displayName := ""
	description := ""
	if p.Metadata.Annotations != nil {
		if v, ok := (*p.Metadata.Annotations)[string(AnnotationKeyDisplayName)]; ok {
			displayName = v
		}
		if v, ok := (*p.Metadata.Annotations)[string(AnnotationKeyDescription)]; ok {
			description = v
		}
	}

	deploymentPipeline := ""
	if p.Spec != nil && p.Spec.DeploymentPipelineRef != nil {
		deploymentPipeline = p.Spec.DeploymentPipelineRef.Name
	}

	var createdAt time.Time
	if p.Metadata.CreationTimestamp != nil {
		createdAt = *p.Metadata.CreationTimestamp
	}

	return &models.ProjectResponse{
		UUID:               utils.StrPointerAsStr(p.Metadata.Uid, ""),
		Name:               p.Metadata.Name,
		OrgName:            utils.StrPointerAsStr(p.Metadata.Namespace, ""),
		DisplayName:        displayName,
		Description:        description,
		DeploymentPipeline: deploymentPipeline,
		CreatedAt:          createdAt,
	}
}
