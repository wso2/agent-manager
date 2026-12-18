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
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv2"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
)

const kindLLMProviderTemplate = "LlmProviderTemplate"

// llmProviderTemplateDocument renders a template as a document.
func llmProviderTemplateDocument(t *models.LLMProviderTemplateResponse, managed map[string]*models.ManagedStatus) apiv2.LlmProviderTemplateDocument {
	doc := apiv2.LlmProviderTemplateDocument{
		ApiVersion: documentGroupVersion,
		Kind:       kindLLMProviderTemplate,
		Metadata:   apiv2.DocumentMetadata{Name: t.Handle},
		Spec:       apiv2.LlmProviderTemplateSpec{DisplayName: t.DisplayName},
	}
	if t.UUID != "" {
		doc.Metadata.Uid = &t.UUID
	}
	if !t.CreatedAt.IsZero() {
		created := t.CreatedAt
		doc.Metadata.CreationTimestamp = &created
	}
	if t.Description != "" {
		doc.Spec.Description = &t.Description
	}
	if m := t.Metadata; m != nil {
		meta := &apiv2.LLMProviderTemplateMetadata{}
		meta.EndpointUrl = optionalString(m.EndpointURL)
		meta.LogoUrl = optionalString(m.LogoURL)
		meta.OpenapiSpecUrl = optionalString(m.OpenapiSpecURL)
		meta.Openapi = optionalString(m.OpenAPISpec)
		if a := m.Auth; a != nil {
			meta.Auth = &apiv2.LLMProviderTemplateAuth{
				Type: optionalString(a.Type), Header: optionalString(a.Header), ValuePrefix: optionalString(a.ValuePrefix),
			}
		}
		doc.Spec.Metadata = meta
	}
	if !t.BuiltIn {
		status := &apiv2.ManagedDocumentStatus{CreatedBy: optionalString(t.CreatedBy), Managed: managedDocument(managed[t.UUID])}
		if !t.UpdatedAt.IsZero() {
			updated := t.UpdatedAt
			status.UpdateTimestamp = &updated
		}
		doc.Status = status
	}
	return doc
}

// llmProviderTemplateList renders one page of templates in the list envelope.
func llmProviderTemplateList(templates []*models.LLMProviderTemplateResponse, managed map[string]*models.ManagedStatus, limit, offset, total int32) apiv2.LLMProviderTemplateListResponse {
	list := make([]apiv2.LlmProviderTemplateDocument, 0, len(templates))
	for _, t := range templates {
		doc := llmProviderTemplateDocument(t, managed)
		// A specification can be megabytes; a list leaves it out, and reading the one template returns it.
		if m := doc.Spec.Metadata; m != nil {
			m.Openapi = nil
		}
		list = append(list, doc)
	}
	count := int32(len(list))
	return apiv2.LLMProviderTemplateListResponse{
		Count:      &count,
		List:       list,
		Pagination: &apiv2.Pagination{Limit: &limit, Offset: &offset, Total: &total},
	}
}

// llmProviderTemplateFromDocument turns a posted or put document into what the service stores. A PUT replaces
// the spec: what it leaves out is cleared.
func llmProviderTemplateFromDocument(body []byte) (repositories.LLMProviderTemplateInput, error) {
	var doc apiv2.LlmProviderTemplateDocument
	if err := json.Unmarshal(body, &doc); err != nil {
		var syntax *json.SyntaxError
		if errors.As(err, &syntax) || !json.Valid(body) {
			return repositories.LLMProviderTemplateInput{}, fmt.Errorf("%w: %w", errMalformedBody, err)
		}
		return repositories.LLMProviderTemplateInput{}, fmt.Errorf("%w: %w", errDocument, err)
	}
	switch {
	case doc.ApiVersion != documentGroupVersion:
		return repositories.LLMProviderTemplateInput{}, fmt.Errorf("%w: apiVersion must be %q, got %q", errDocument, documentGroupVersion, doc.ApiVersion)
	case doc.Kind != kindLLMProviderTemplate:
		return repositories.LLMProviderTemplateInput{}, fmt.Errorf("%w: kind must be %q on this route, got %q", errDocument, kindLLMProviderTemplate, doc.Kind)
	case strings.TrimSpace(doc.Metadata.Name) == "":
		return repositories.LLMProviderTemplateInput{}, fmt.Errorf("%w: metadata.name is required - it is the template's handle", errDocument)
	case strings.TrimSpace(doc.Spec.DisplayName) == "":
		return repositories.LLMProviderTemplateInput{}, fmt.Errorf("%w: spec.displayName is required", errDocument)
	}
	in := repositories.LLMProviderTemplateInput{
		Handle:      doc.Metadata.Name,
		DisplayName: doc.Spec.DisplayName,
		Description: doc.Spec.GetDescription(),
	}
	if m := doc.Spec.Metadata; m != nil {
		in.Metadata = &models.LLMProviderTemplateMetadata{
			EndpointURL: m.GetEndpointUrl(), LogoURL: m.GetLogoUrl(), OpenapiSpecURL: m.GetOpenapiSpecUrl(),
			OpenAPISpec: m.GetOpenapi(),
		}
		if a := m.Auth; a != nil {
			in.Metadata.Auth = &models.LLMProviderTemplateAuth{Type: a.GetType(), Header: a.GetHeader(), ValuePrefix: a.GetValuePrefix()}
		}
	}
	return in, nil
}
