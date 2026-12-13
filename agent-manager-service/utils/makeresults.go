// Copyright (c) 2025, Choreo Labs LLC. (https://choreolabs.com).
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

package utils

import (
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
)

func ConvertToAgentResponse(component *models.AgentResponse) apiv1.AgentResponse {
	if component == nil {
		return apiv1.AgentResponse{}
	}

	return convertToExternalAgentResponse(component)
}

// convertToCreatedBy maps the best-effort agent-creator info resolved in
// AgentManagerService.GetAgent onto the wire type. Nil when unresolved.
func convertToCreatedBy(createdBy *models.AgentCreatedBy) *apiv1.AgentCreatedBy {
	if createdBy == nil {
		return nil
	}
	result := &apiv1.AgentCreatedBy{Id: createdBy.ID}
	if createdBy.Display != "" {
		result.Display = &createdBy.Display
	}
	return result
}

func convertToExternalAgentResponse(component *models.AgentResponse) apiv1.AgentResponse {
	response := apiv1.AgentResponse{
		Uuid:        component.UUID,
		Name:        component.Name,
		DisplayName: component.DisplayName,
		Description: component.Description,
		ProjectName: component.ProjectName,
		CreatedAt:   component.CreatedAt,
		Status:      &component.Status,
		Provisioning: apiv1.Provisioning{
			Type: component.Provisioning.Type,
		},
		AgentType: apiv1.AgentType{
			Type: component.Type.Type,
		},
		CreatedBy: convertToCreatedBy(component.CreatedBy),
	}
	if len(component.Labels) > 0 {
		response.SetLabels(component.Labels)
	}
	return response
}

func ConvertToEnvironmentListResponse(environments []*models.EnvironmentResponse) []apiv1.Environment {
	if len(environments) == 0 {
		return []apiv1.Environment{}
	}

	responses := make([]apiv1.Environment, len(environments))
	for i, env := range environments {
		responses[i] = ConvertToEnvironmentResponse(env)
	}

	return responses
}

func ConvertToEnvironmentResponse(env *models.EnvironmentResponse) apiv1.Environment {
	if env == nil {
		return apiv1.Environment{}
	}

	return apiv1.Environment{
		Uuid:         env.UUID,
		Name:         env.Name,
		DataplaneRef: env.DataplaneRef,
		IsProduction: env.IsProduction,
		CreatedAt:    env.CreatedAt,
		DisplayName:  &env.DisplayName,
		DnsPrefix:    &env.DNSPrefix,
	}
}

func ConvertToOrganizationResponse(org *models.OrganizationResponse) apiv1.OrganizationResponse {
	if org == nil {
		return apiv1.OrganizationResponse{}
	}

	return apiv1.OrganizationResponse{
		Name:        org.Name,
		DisplayName: org.DisplayName,
		Description: org.Description,
		Handle:      stringToPtr(org.Handle),
	}
}

func ConvertToOrganizationListItems(org *models.OrganizationResponse) apiv1.OrganizationListItem {
	if org == nil {
		return apiv1.OrganizationListItem{}
	}

	return apiv1.OrganizationListItem{
		Name:        org.Name,
		DisplayName: org.DisplayName,
		Handle:      stringToPtr(org.Handle),
	}
}

func ConvertToOrganizationListResponse(orgs []*models.OrganizationResponse) []apiv1.OrganizationListItem {
	if len(orgs) == 0 {
		return []apiv1.OrganizationListItem{}
	}

	responses := make([]apiv1.OrganizationListItem, len(orgs))
	for i, org := range orgs {
		responses[i] = ConvertToOrganizationListItems(org)
	}

	return responses
}

func stringToPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
