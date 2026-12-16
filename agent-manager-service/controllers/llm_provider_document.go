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
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
)

const (
	kindLLMProvider = "LlmProvider"
	// redactedCredential stands in for a stored credential on read. Sent back on a write it keeps the credential.
	redactedCredential = "***REDACTED***"
	// maxProviderDocumentBytes caps a posted provider document; generous because spec.openapi can be a whole spec.
	maxProviderDocumentBytes = 8 << 20
)

// llmProviderEndpointDocument renders an endpoint with its credential redacted.
func llmProviderEndpointDocument(e *models.LLMProviderEndpoint) *apiv1.UpstreamEndpoint {
	if e == nil {
		return nil
	}
	out := &apiv1.UpstreamEndpoint{Url: optionalString(e.URL), Ref: optionalString(e.Ref), ApiVersion: optionalString(e.APIVersion)}
	if a := e.Auth; a != nil {
		out.Auth = &apiv1.UpstreamAuth{Type: a.Type, Header: optionalString(a.Header)}
		if a.SecretID != nil {
			redacted := redactedCredential
			out.Auth.Value = &redacted
		}
	}
	return out
}

// llmProviderDocument renders a provider as a document; list rows leave the OpenAPI document out.
func llmProviderDocument(p *models.LLMProviderResponse, withOpenAPI bool, managed map[string]*models.ManagedStatus) apiv1.LlmProviderDocument {
	doc := apiv1.LlmProviderDocument{
		ApiVersion: documentGroupVersion,
		Kind:       kindLLMProvider,
		Metadata:   apiv1.DocumentMetadata{Name: p.Handle, Uid: optionalString(p.UUID)},
		Spec: apiv1.LlmProviderSpec{
			DisplayName: p.DisplayName,
			Description: optionalString(p.Description),
			Template:    p.Template,
			Upstream: apiv1.UpstreamConfig{
				Main: llmProviderEndpointDocument(p.Upstream.Main), Sandbox: llmProviderEndpointDocument(p.Upstream.Sandbox),
			},
		},
		Status: &apiv1.ManagedDocumentStatus{CreatedBy: optionalString(p.CreatedBy), Managed: managedDocument(managed[p.UUID])},
	}
	if !p.CreatedAt.IsZero() {
		created := p.CreatedAt
		doc.Metadata.CreationTimestamp = &created
	}
	if !p.UpdatedAt.IsZero() {
		updated := p.UpdatedAt
		doc.Status.UpdateTimestamp = &updated
	}
	if len(p.ModelProviders) > 0 {
		// Stored as the API wrote it, so it reads back unchanged.
		_ = json.Unmarshal(p.ModelProviders, &doc.Spec.ModelProviders)
	}
	if withOpenAPI {
		doc.Spec.Openapi = optionalString(p.OpenAPI)
	}
	return doc
}

// llmProviderList renders one page of providers in the list envelope.
func llmProviderList(providers []*models.LLMProviderResponse, managed map[string]*models.ManagedStatus, limit, offset, total int32) apiv1.LLMProviderListResponse {
	list := make([]apiv1.LlmProviderDocument, 0, len(providers))
	for _, p := range providers {
		list = append(list, llmProviderDocument(p, false, managed))
	}
	count := int32(len(list))
	return apiv1.LLMProviderListResponse{
		Count:      &count,
		List:       list,
		Pagination: &apiv1.Pagination{Limit: &limit, Offset: &offset, Total: &total},
	}
}

// llmProviderEndpointFromDocument is what a write stores of an endpoint. A credential left out or sent back
// redacted is nil: the stored one is kept.
func llmProviderEndpointFromDocument(e *apiv1.UpstreamEndpoint) *models.LLMProviderEndpoint {
	if e == nil {
		return nil
	}
	out := &models.LLMProviderEndpoint{URL: e.GetUrl(), Ref: e.GetRef(), APIVersion: e.GetApiVersion()}
	if a := e.Auth; a != nil {
		out.Auth = &models.LLMProviderEndpointAuth{Type: a.Type, Header: a.GetHeader()}
		if a.Value != nil && *a.Value != redactedCredential {
			value := *a.Value
			out.Auth.Value = &value
		}
	}
	return out
}

// llmProviderFromDocument turns a posted or put document into what the service stores. A PUT replaces the spec.
func llmProviderFromDocument(body []byte) (repositories.LLMProviderInput, error) {
	var doc apiv1.LlmProviderDocument
	if err := json.Unmarshal(body, &doc); err != nil {
		var syntax *json.SyntaxError
		if errors.As(err, &syntax) || !json.Valid(body) {
			return repositories.LLMProviderInput{}, fmt.Errorf("%w: %w", errMalformedBody, err)
		}
		return repositories.LLMProviderInput{}, fmt.Errorf("%w: %w", errDocument, err)
	}
	switch {
	case doc.ApiVersion != documentGroupVersion:
		return repositories.LLMProviderInput{}, fmt.Errorf("%w: apiVersion must be %q, got %q", errDocument, documentGroupVersion, doc.ApiVersion)
	case doc.Kind != kindLLMProvider:
		return repositories.LLMProviderInput{}, fmt.Errorf("%w: kind must be %q on this route, got %q", errDocument, kindLLMProvider, doc.Kind)
	case strings.TrimSpace(doc.Metadata.Name) == "":
		return repositories.LLMProviderInput{}, fmt.Errorf("%w: metadata.name is required - it is the provider's handle", errDocument)
	case strings.TrimSpace(doc.Spec.DisplayName) == "":
		return repositories.LLMProviderInput{}, fmt.Errorf("%w: spec.displayName is required", errDocument)
	}
	in := repositories.LLMProviderInput{
		Handle:      doc.Metadata.Name,
		DisplayName: doc.Spec.DisplayName,
		Description: doc.Spec.GetDescription(),
		Template:    doc.Spec.Template,
		Upstream: models.LLMProviderUpstream{
			Main:    llmProviderEndpointFromDocument(doc.Spec.Upstream.Main),
			Sandbox: llmProviderEndpointFromDocument(doc.Spec.Upstream.Sandbox),
		},
		OpenAPI: doc.Spec.GetOpenapi(),
	}
	if len(doc.Spec.ModelProviders) > 0 {
		raw, err := json.Marshal(doc.Spec.ModelProviders)
		if err != nil {
			return repositories.LLMProviderInput{}, fmt.Errorf("%w: spec.modelProviders: %w", errDocument, err)
		}
		in.ModelProviders = raw
	}
	return in, nil
}
