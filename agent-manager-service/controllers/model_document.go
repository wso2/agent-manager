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
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
)

const (
	kindModel         = "Model"
	kindModelEndpoint = "ModelEndpoint"
)

// modelDocument renders a Model as a document.
func modelDocument(m *models.ModelResponse, managed map[string]*models.ManagedStatus) apiv1.ModelDocument {
	targets := make([]apiv1.ModelTarget, 0, len(m.Targets))
	for _, t := range m.Targets {
		targets = append(targets, apiv1.ModelTarget{Provider: t.Provider, Name: t.Name, Alias: optionalString(t.Alias)})
	}
	doc := apiv1.ModelDocument{
		ApiVersion: documentGroupVersion,
		Kind:       kindModel,
		Metadata:   apiv1.DocumentMetadata{Name: m.Handle, Uid: optionalString(m.UUID)},
		Spec: apiv1.ModelSpec{
			DisplayName: m.DisplayName, Description: optionalString(m.Description), Version: m.Version,
			ModelName: m.ModelName, Endpoints: m.Endpoints, Targets: targets,
		},
		Status: &apiv1.ModelStatus{CreatedBy: optionalString(m.CreatedBy), Managed: managedDocument(managed[m.UUID])},
	}
	if m.Routing != nil {
		doc.Spec.Routing = &apiv1.ModelRouting{
			Policy: apiv1.ModelRoutingPolicy{Name: m.Routing.Policy.Name, Version: m.Routing.Policy.Version},
			Params: m.Routing.Params,
		}
	}
	if !m.CreatedAt.IsZero() {
		created := m.CreatedAt
		doc.Metadata.CreationTimestamp = &created
	}
	if !m.UpdatedAt.IsZero() {
		updated := m.UpdatedAt
		doc.Status.UpdateTimestamp = &updated
	}
	return doc
}

// modelList renders one page of Models in the list envelope.
func modelList(all []*models.ModelResponse, managed map[string]*models.ManagedStatus, limit, offset, total int32) apiv1.ModelListResponse {
	list := make([]apiv1.ModelDocument, 0, len(all))
	for _, m := range all {
		list = append(list, modelDocument(m, managed))
	}
	return apiv1.ModelListResponse{
		Count: int32(len(list)), List: list,
		Pagination: apiv1.Pagination{Limit: &limit, Offset: &offset, Total: &total},
	}
}

// modelInput is what the service stores of a posted or put document. A PUT replaces the spec.
func modelInput(doc *apiv1.ModelDocument) repositories.ModelInput {
	in := repositories.ModelInput{
		Handle: doc.Metadata.Name, DisplayName: doc.Spec.DisplayName, Description: doc.Spec.GetDescription(),
		Version: doc.Spec.Version, ModelName: doc.Spec.ModelName, Endpoints: doc.Spec.Endpoints,
	}
	for _, t := range doc.Spec.Targets {
		in.Targets = append(in.Targets, repositories.ModelTargetInput{Provider: t.Provider, Name: t.Name, Alias: t.GetAlias()})
	}
	if r := doc.Spec.Routing; r != nil {
		in.Routing = &models.ModelRouting{
			Policy: models.ModelRoutingPolicy{Name: r.Policy.Name, Version: r.Policy.Version}, Params: r.Params,
		}
	}
	return in
}

// modelEndpointDocument renders a model endpoint as a document.
func modelEndpointDocument(e *models.ModelEndpointResponse, managed map[string]*models.ManagedStatus) apiv1.ModelEndpointDocument {
	format := e.InboundFormat
	count := int32(e.ModelCount)
	doc := apiv1.ModelEndpointDocument{
		ApiVersion: documentGroupVersion,
		Kind:       kindModelEndpoint,
		Metadata:   apiv1.DocumentMetadata{Name: e.Handle, Uid: optionalString(e.UUID)},
		Spec: apiv1.ModelEndpointSpec{
			DisplayName: e.DisplayName, Description: optionalString(e.Description), Version: e.Version,
			Context: e.Context, InboundFormat: &format,
		},
		Status: &apiv1.ModelEndpointStatus{
			CreatedBy: optionalString(e.CreatedBy), ModelCount: &count, Managed: managedDocument(managed[e.UUID]),
		},
	}
	if e.BuiltIn {
		builtIn := true
		doc.Status.BuiltIn = &builtIn
	}
	if !e.CreatedAt.IsZero() {
		created := e.CreatedAt
		doc.Metadata.CreationTimestamp = &created
	}
	if !e.UpdatedAt.IsZero() {
		updated := e.UpdatedAt
		doc.Status.UpdateTimestamp = &updated
	}
	return doc
}

// modelEndpointInput is what the service stores of a posted or put document.
func modelEndpointInput(doc *apiv1.ModelEndpointDocument) repositories.ModelEndpointInput {
	return repositories.ModelEndpointInput{
		Handle: doc.Metadata.Name, DisplayName: doc.Spec.DisplayName, Description: doc.Spec.GetDescription(),
		Version: doc.Spec.Version, Context: doc.Spec.Context, InboundFormat: doc.Spec.GetInboundFormat(),
	}
}
