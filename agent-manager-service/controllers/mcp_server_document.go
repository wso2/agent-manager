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
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
)

const (
	kindMCPServer = "McpServer"
	// maxMCPServerDocumentBytes caps a posted MCP server document; generous because the tool lists can be long.
	maxMCPServerDocumentBytes = 8 << 20
)

// mcpServerList decodes a stored list (tools, prompts or resources) for a document.
func mcpServerList(raw json.RawMessage) []map[string]any {
	if len(raw) == 0 {
		return nil
	}
	var out []map[string]any
	// Stored as the API wrote it, so it reads back unchanged.
	_ = json.Unmarshal(raw, &out)
	return out
}

// mcpServerDocument renders an MCP server as a document, with its credential redacted.
func mcpServerDocument(s *models.MCPServerResponse, managed map[string]*models.ManagedStatus) apiv1.McpServerDocument {
	doc := apiv1.McpServerDocument{
		ApiVersion: documentGroupVersion,
		Kind:       kindMCPServer,
		Metadata: apiv1.DocumentMetadata{
			Name: s.Handle, Uid: optionalString(s.UUID), Annotations: modkit.ProjectAnnotations(s.ProjectName),
		},
		Spec: apiv1.McpServerSpec{
			DisplayName:     s.DisplayName,
			Description:     optionalString(s.Description),
			Upstream:        apiv1.McpServerUpstream{Url: s.Upstream.URL},
			McpSpecVersions: s.SpecVersions,
			Tools:           mcpServerList(s.Tools),
			Prompts:         mcpServerList(s.Prompts),
			Resources:       mcpServerList(s.Resources),
		},
		Status: &apiv1.ManagedDocumentStatus{CreatedBy: optionalString(s.CreatedBy), Managed: managedDocument(managed[s.UUID])},
	}
	if a := s.Upstream.Auth; a != nil {
		doc.Spec.Upstream.Auth = &apiv1.UpstreamAuth{Type: a.Type, Header: optionalString(a.Header)}
		if a.SecretID != nil {
			redacted := redactedCredential
			doc.Spec.Upstream.Auth.Value = &redacted
		}
	}
	if len(s.ServerInfo) > 0 {
		_ = json.Unmarshal(s.ServerInfo, &doc.Spec.ServerInfo)
	}
	if !s.CreatedAt.IsZero() {
		created := s.CreatedAt
		doc.Metadata.CreationTimestamp = &created
	}
	if !s.UpdatedAt.IsZero() {
		updated := s.UpdatedAt
		doc.Status.UpdateTimestamp = &updated
	}
	return doc
}

// mcpServerListDocument renders one page of MCP servers in the list envelope.
func mcpServerListDocument(servers []*models.MCPServerResponse, managed map[string]*models.ManagedStatus, limit, offset, total int32) apiv1.MCPServerListResponse {
	list := make([]apiv1.McpServerDocument, 0, len(servers))
	for _, s := range servers {
		list = append(list, mcpServerDocument(s, managed))
	}
	count := int32(len(list))
	return apiv1.MCPServerListResponse{
		Count:      &count,
		List:       list,
		Pagination: &apiv1.Pagination{Limit: &limit, Offset: &offset, Total: &total},
	}
}

// mcpServerAuthFromDocument is what a write stores of the auth block. A credential left out or sent back redacted
// is nil: the stored one is kept.
func mcpServerAuthFromDocument(a *apiv1.UpstreamAuth) *models.MCPServerAuth {
	if a == nil {
		return nil
	}
	out := &models.MCPServerAuth{Type: a.Type, Header: a.GetHeader()}
	if a.Value != nil && *a.Value != redactedCredential {
		value := *a.Value
		out.Value = &value
	}
	return out
}

// rawList keeps a list of the document as JSON, or nil when it has none.
func rawList[T any](field string, v []T) (json.RawMessage, error) {
	if len(v) == 0 {
		return nil, nil
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("%w: spec.%s: %w", errDocument, field, err)
	}
	return raw, nil
}

// mcpServerFromDocument turns a posted or put document into what the service stores. A PUT replaces the spec.
func mcpServerFromDocument(body []byte) (repositories.MCPServerInput, error) {
	var doc apiv1.McpServerDocument
	if err := json.Unmarshal(body, &doc); err != nil {
		var syntax *json.SyntaxError
		if errors.As(err, &syntax) || !json.Valid(body) {
			return repositories.MCPServerInput{}, fmt.Errorf("%w: %w", errMalformedBody, err)
		}
		return repositories.MCPServerInput{}, fmt.Errorf("%w: %w", errDocument, err)
	}
	switch {
	case doc.ApiVersion != documentGroupVersion:
		return repositories.MCPServerInput{}, fmt.Errorf("%w: apiVersion must be %q, got %q", errDocument, documentGroupVersion, doc.ApiVersion)
	case doc.Kind != kindMCPServer:
		return repositories.MCPServerInput{}, fmt.Errorf("%w: kind must be %q on this route, got %q", errDocument, kindMCPServer, doc.Kind)
	case strings.TrimSpace(doc.Metadata.Name) == "":
		return repositories.MCPServerInput{}, fmt.Errorf("%w: metadata.name is required - it is the MCP server's handle", errDocument)
	case strings.TrimSpace(doc.Spec.DisplayName) == "":
		return repositories.MCPServerInput{}, fmt.Errorf("%w: spec.displayName is required", errDocument)
	}
	if err := modkit.CheckAnnotations(doc.Metadata.Annotations); err != nil {
		return repositories.MCPServerInput{}, fmt.Errorf("%w: %w", errDocument, err)
	}
	in := repositories.MCPServerInput{
		Handle:       doc.Metadata.Name,
		Project:      modkit.ProjectOf(doc.Metadata.Annotations),
		DisplayName:  doc.Spec.DisplayName,
		Description:  doc.Spec.GetDescription(),
		Upstream:     models.MCPServerUpstream{URL: doc.Spec.Upstream.Url, Auth: mcpServerAuthFromDocument(doc.Spec.Upstream.Auth)},
		SpecVersions: doc.Spec.McpSpecVersions,
	}
	var err error
	if in.Tools, err = rawList("tools", doc.Spec.Tools); err != nil {
		return repositories.MCPServerInput{}, err
	}
	if in.Prompts, err = rawList("prompts", doc.Spec.Prompts); err != nil {
		return repositories.MCPServerInput{}, err
	}
	if in.Resources, err = rawList("resources", doc.Spec.Resources); err != nil {
		return repositories.MCPServerInput{}, err
	}
	if len(doc.Spec.ServerInfo) > 0 {
		if in.ServerInfo, err = json.Marshal(doc.Spec.ServerInfo); err != nil {
			return repositories.MCPServerInput{}, fmt.Errorf("%w: spec.serverInfo: %w", errDocument, err)
		}
	}
	return in, nil
}

// mcpServerInfoDocument renders what an MCP server reported it offers.
func mcpServerInfoDocument(info *models.MCPServerInfo) apiv1.MCPServerInfoFetchResponse {
	return apiv1.MCPServerInfoFetchResponse{
		Tools: info.Tools, Prompts: info.Prompts, Resources: info.Resources, ServerInfo: info.ServerInfo,
		SupportedVersions: info.SupportedVersions,
	}
}
