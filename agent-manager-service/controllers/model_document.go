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
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv2"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
)

const (
	kindModel         = "Model"
	kindModelEndpoint = "ModelEndpoint"
)

// modelDocument renders a Model as a document.
func modelDocument(m *models.ModelResponse, managed map[string]*models.ManagedStatus) apiv2.ModelDocument {
	targets := make([]apiv2.ModelTarget, 0, len(m.Targets))
	for _, t := range m.Targets {
		targets = append(targets, apiv2.ModelTarget{Provider: t.Provider, Name: t.Name, Alias: optionalString(t.Alias)})
	}
	doc := apiv2.ModelDocument{
		ApiVersion: documentGroupVersion,
		Kind:       kindModel,
		Metadata:   apiv2.DocumentMetadata{Name: m.Handle, Uid: optionalString(m.UUID)},
		Spec: apiv2.ModelSpec{
			DisplayName: m.DisplayName, Description: optionalString(m.Description), Version: m.Version,
			ModelName: m.ModelName, Endpoints: m.Endpoints, Targets: targets,
		},
		Status: &apiv2.ModelStatus{CreatedBy: optionalString(m.CreatedBy), Managed: managedDocument(managed[m.UUID])},
	}
	if m.Routing != nil {
		doc.Spec.Routing = &apiv2.ModelRouting{
			Policy: apiv2.ModelRoutingPolicy{Name: m.Routing.Policy.Name, Version: m.Routing.Policy.Version},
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
func modelList(all []*models.ModelResponse, managed map[string]*models.ManagedStatus, limit, offset, total int32) apiv2.ModelListResponse {
	list := make([]apiv2.ModelDocument, 0, len(all))
	for _, m := range all {
		list = append(list, modelDocument(m, managed))
	}
	return apiv2.ModelListResponse{
		Count: int32(len(list)), List: list,
		Pagination: apiv2.Pagination{Limit: &limit, Offset: &offset, Total: &total},
	}
}

// modelInput is what the service stores of a posted or put document. A PUT replaces the spec.
func modelInput(doc *apiv2.ModelDocument) repositories.ModelInput {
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
func modelEndpointDocument(e *models.ModelEndpointResponse, managed map[string]*models.ManagedStatus) apiv2.ModelEndpointDocument {
	format := e.InboundFormat
	count := int32(e.ModelCount)
	doc := apiv2.ModelEndpointDocument{
		ApiVersion: documentGroupVersion,
		Kind:       kindModelEndpoint,
		Metadata:   apiv2.DocumentMetadata{Name: e.Handle, Uid: optionalString(e.UUID)},
		Spec: apiv2.ModelEndpointSpec{
			DisplayName: e.DisplayName, Description: optionalString(e.Description), Version: e.Version,
			Context: e.Context, InboundFormat: &format,
		},
		Status: &apiv2.ModelEndpointStatus{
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
func modelEndpointInput(doc *apiv2.ModelEndpointDocument) repositories.ModelEndpointInput {
	return repositories.ModelEndpointInput{
		Handle: doc.Metadata.Name, DisplayName: doc.Spec.DisplayName, Description: doc.Spec.GetDescription(),
		Version: doc.Spec.Version, Context: doc.Spec.Context, InboundFormat: doc.Spec.GetInboundFormat(),
	}
}
