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

package gwconv

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv2"
)

// KindMcpProxy is the kind of an MCP proxy document.
const KindMcpProxy = "McpProxy"

// MCPProxyDocument renders an MCP proxy as its document.
func MCPProxyDocument(dto *gwmodels.MCPProxyDTO) (apiv2.McpProxyDocument, error) {
	if dto == nil {
		return apiv2.McpProxyDocument{}, errors.New("no MCP proxy to render")
	}
	if strings.TrimSpace(dto.ID) == "" {
		return apiv2.McpProxyDocument{}, errors.New("MCP proxy has no handle: cannot name the document")
	}

	spec, err := mcpProxySpecOf(dto)
	if err != nil {
		return apiv2.McpProxyDocument{}, err
	}
	spec.DisplayName = dto.Name
	// A read never returns the upstream credential.
	if spec.Upstream != nil && spec.Upstream.Auth != nil {
		spec.Upstream.Auth.Value = nil
	}

	project := ""
	if dto.ProjectName != nil {
		project = *dto.ProjectName
	}
	meta := apiv2.GatewayDocumentMetadata{Name: dto.ID, Annotations: modkit.ProjectAnnotations(project)}
	meta.CreationTimestamp = dto.CreatedAt

	return apiv2.McpProxyDocument{
		ApiVersion: GroupVersion,
		Kind:       KindMcpProxy,
		Metadata:   meta,
		Spec:       spec,
		Status: withManaged(mcpProxyStatus(dto.CreatedBy, dto.UpdatedAt, dto.Placement), dto.Import,
			mcpImportEditable(dto.ProjectName)),
	}, nil
}

// mcpProxyStatus reports who created a proxy, when it last changed and, when placement was read, one
// entry per gateway. Nothing is reported when none of it is known.
func mcpProxyStatus(createdBy *string, updated *time.Time, placement []gwmodels.MCPGatewayPlacement) *apiv2.ResourceStatus {
	if createdBy == nil && updated == nil && placement == nil {
		return nil
	}
	var by string
	if createdBy != nil {
		by = *createdBy
	}
	var at time.Time
	if updated != nil {
		at = *updated
	}
	var summaries []gwmodels.DeploymentSummary
	if placement != nil {
		summaries = make([]gwmodels.DeploymentSummary, 0, len(placement))
		for _, p := range placement {
			summaries = append(summaries, p.DeploymentSummary)
		}
	}
	return resourceStatus(summaries, by, at)
}

// mcpProxySpecOf bridges the flat body into the document spec through JSON: both are generated
// from the same schemas, so a hand-written mapping of the nested policy and security types would be
// chances to drop a field silently. The renamed and relocated fields are set by the caller.
func mcpProxySpecOf(v any) (apiv2.McpProxySpec, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return apiv2.McpProxySpec{}, fmt.Errorf("marshal the MCP proxy: %w", err)
	}
	var spec apiv2.McpProxySpec
	if err := json.Unmarshal(raw, &spec); err != nil {
		return apiv2.McpProxySpec{}, fmt.Errorf("unmarshal the MCP proxy into its document spec: %w", err)
	}
	return spec, nil
}

// MCPProxyList renders a page of MCP proxies as the list envelope. Each row is a full document
// rather than a summary type, sparse only in the blocks the list query does not read - the gateway
// settings above all, which a list view never renders.
func MCPProxyList(resp *gwmodels.MCPProxyListResponse) (apiv2.MCPProxyListResponse, error) {
	if resp == nil {
		return apiv2.MCPProxyListResponse{}, errors.New("no MCP proxy page to render")
	}

	docs := make([]apiv2.McpProxyDocument, 0, len(resp.List))
	for i := range resp.List {
		doc, err := mcpProxyListItemDocument(resp.List[i])
		if err != nil {
			return apiv2.MCPProxyListResponse{}, err
		}
		docs = append(docs, doc)
	}

	count := int32(len(docs))
	// v1's pagination.count is the collection total; limit and offset are the page itself.
	limit, offset, total := int32(resp.Pagination.Limit), int32(resp.Pagination.Offset), int32(resp.Pagination.Count)
	return apiv2.MCPProxyListResponse{
		Count:      &count,
		List:       docs,
		Pagination: &apiv2.Pagination{Limit: &limit, Offset: &offset, Total: &total},
	}, nil
}

// mcpProxyListItemDocument renders one list row as a document.
func mcpProxyListItemDocument(item gwmodels.MCPProxyListItem) (apiv2.McpProxyDocument, error) {
	if item.ID == nil || strings.TrimSpace(*item.ID) == "" {
		return apiv2.McpProxyDocument{}, errors.New("MCP proxy has no handle: cannot name the document")
	}

	spec, err := mcpProxySpecOf(item)
	if err != nil {
		return apiv2.McpProxyDocument{}, err
	}
	if item.Name != nil {
		spec.DisplayName = *item.Name
	}

	project := ""
	if item.ProjectName != nil {
		project = *item.ProjectName
	}
	meta := apiv2.GatewayDocumentMetadata{Name: *item.ID, Annotations: modkit.ProjectAnnotations(project)}
	meta.CreationTimestamp = item.CreatedAt

	return apiv2.McpProxyDocument{
		ApiVersion: GroupVersion,
		Kind:       KindMcpProxy,
		Metadata:   meta,
		Spec:       spec,
		Status: withManaged(mcpProxyStatus(item.CreatedBy, item.UpdatedAt, item.Placement), item.Import,
			mcpImportEditable(item.ProjectName)),
	}, nil
}

// MCPProxyFromDocument turns a posted document into the body the MCP proxy service takes, so a
// document runs v1's create and update paths unchanged.
//
// It takes the raw body rather than a decoded document because the struct cannot answer whether a
// key was sent: spec.gateways is `omitempty`, so re-marshalling a decoded spec renders an explicit
// [] (undeploy) identically to an absent key (keep the placement). Decoding the raw spec straight
// into the flat body keeps the two apart.
func MCPProxyFromDocument(body []byte) (apiv2.McpProxyDocument, *gwmodels.MCPProxyDTO, error) {
	var doc apiv2.McpProxyDocument
	if err := json.Unmarshal(body, &doc); err != nil {
		return doc, nil, fmt.Errorf("%w: %w", ErrMalformedBody, err)
	}
	if err := checkMCPProxyDocument(doc); err != nil {
		return doc, nil, err
	}

	rawSpec, err := rawSpecOf(body)
	if err != nil {
		return doc, nil, err
	}
	var req gwmodels.MCPProxyDTO
	if err := json.Unmarshal(rawSpec, &req); err != nil {
		return doc, nil, fmt.Errorf("%w: %w", ErrDocument, err)
	}

	// The upstream's tools, prompts, resources and spec versions are fetched from it, never posted.
	req.McpSpecVersions, req.Tools, req.Prompts, req.Resources = nil, nil, nil, nil
	if project := modkit.ProjectOf(doc.Metadata.Annotations); project != "" {
		req.ProjectName = &project
	}

	// The §5.2 rename in reverse: handle from metadata.name, label from spec.displayName.
	req.ID = doc.Metadata.Name
	req.Name = doc.Spec.DisplayName

	return doc, &req, nil
}

// checkMCPProxyDocument verifies the parts a Go type cannot: a kind that does not match the route
// would otherwise be built out of whatever fields happened to line up.
func checkMCPProxyDocument(doc apiv2.McpProxyDocument) error {
	if doc.ApiVersion != GroupVersion {
		return fmt.Errorf("%w: apiVersion must be %q, got %q", ErrDocument, GroupVersion, doc.ApiVersion)
	}
	if doc.Kind != KindMcpProxy {
		return fmt.Errorf("%w: kind must be %q on this route, got %q", ErrDocument, KindMcpProxy, doc.Kind)
	}
	if strings.TrimSpace(doc.Metadata.Name) == "" {
		return fmt.Errorf("%w: metadata.name is required - it is the MCP proxy's handle", ErrDocument)
	}
	if strings.TrimSpace(doc.Spec.DisplayName) == "" {
		return fmt.Errorf("%w: spec.displayName is required", ErrDocument)
	}
	if err := modkit.CheckAnnotations(doc.Metadata.Annotations); err != nil {
		return fmt.Errorf("%w: %w", ErrDocument, err)
	}
	hasServer := doc.Spec.McpServer != nil && strings.TrimSpace(*doc.Spec.McpServer) != ""
	if hasServer == (doc.Spec.Upstream != nil) {
		return fmt.Errorf("%w: give exactly one of spec.mcpServer (an MCP server's handle) and spec.upstream (a URL)", ErrDocument)
	}
	if doc.Spec.Upstream != nil && strings.TrimSpace(doc.Spec.Upstream.Url) == "" {
		return fmt.Errorf("%w: spec.upstream.url is required", ErrDocument)
	}
	return nil
}

// mcpImportEditable is importEditable for an MCP proxy: none for a project's, which refuses every edit.
func mcpImportEditable(projectName *string) []string {
	if projectName != nil {
		return []string{}
	}
	return importEditable
}
