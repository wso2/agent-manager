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
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
)

// KindMcpProxyIssuer is the kind of an MCP proxy issuer document.
const KindMcpProxyIssuer = "MCPProxyIssuer"

// MCPProxyIssuerDocument renders an issuer as its document: metadata.name is the issuer id.
func MCPProxyIssuerDocument(v gwmodels.MCPProxyIssuerView) apiv1.McpProxyIssuerDocument {
	meta := apiv1.GatewayDocumentMetadata{Name: v.Issuer.UUID.String()}
	if v.Issuer.UUID != uuid.Nil {
		uid := v.Issuer.UUID.String()
		meta.Uid = &uid
	}
	if !v.Issuer.CreatedAt.IsZero() {
		created := v.Issuer.CreatedAt
		meta.CreationTimestamp = &created
	}

	issuer := v.Issuer.Issuer
	spec := apiv1.McpProxyIssuerSpec{Issuer: &issuer, Tools: make([]apiv1.McpProxyIssuerTool, 0, len(v.Rules))}
	spec.Audience.Set(v.Issuer.Audience)
	for _, rule := range v.Rules {
		tool := apiv1.McpProxyIssuerTool{Name: rule.ToolName, Claims: make([]apiv1.McpProxyIssuerClaim, 0, len(rule.Claims))}
		for _, c := range rule.Claims {
			tool.Claims = append(tool.Claims, apiv1.McpProxyIssuerClaim{Claim: c.Claim, Values: c.Values})
		}
		spec.Tools = append(spec.Tools, tool)
	}

	status := &apiv1.McpProxyIssuerStatus{
		Trusted:            &v.Trusted,
		ConnectedAgents:    make([]apiv1.McpProxyIssuerAgent, 0, len(v.ConnectedAgents)),
		EffectiveAudiences: make([]apiv1.McpProxyIssuerAudience, 0, len(v.EffectiveAudiences)),
		Tools:              make([]apiv1.McpProxyIssuerToolAccess, 0, len(v.Tools)),
	}
	if !v.Issuer.UpdatedAt.IsZero() {
		revision := v.Issuer.UpdatedAt.UTC().Format(time.RFC3339Nano)
		status.Revision = &revision
	}
	for _, a := range v.ConnectedAgents {
		project := a.Project
		status.ConnectedAgents = append(status.ConnectedAgents, apiv1.McpProxyIssuerAgent{Name: a.Name, Project: &project})
	}
	for _, a := range v.EffectiveAudiences {
		status.EffectiveAudiences = append(status.EffectiveAudiences, apiv1.McpProxyIssuerAudience{Environment: a.Environment, Audience: a.Audience})
	}
	for _, t := range v.Tools {
		access := "open"
		if t.Restricted {
			access = "restricted"
		}
		status.Tools = append(status.Tools, apiv1.McpProxyIssuerToolAccess{Name: t.Name, Access: access})
	}

	return apiv1.McpProxyIssuerDocument{ApiVersion: GroupVersion, Kind: KindMcpProxyIssuer, Metadata: meta, Spec: spec, Status: status}
}

// MCPProxyIssuerList renders a proxy's issuers as the list envelope (not paginated, as for scopes).
func MCPProxyIssuerList(views []gwmodels.MCPProxyIssuerView) apiv1.MCPProxyIssuerListResponse {
	docs := make([]apiv1.McpProxyIssuerDocument, 0, len(views))
	for _, v := range views {
		docs = append(docs, MCPProxyIssuerDocument(v))
	}
	count := int32(len(docs))
	return apiv1.MCPProxyIssuerListResponse{Count: &count, List: docs}
}

// MCPProxyIssuerFromDocument turns a posted or put document into the service input.
func MCPProxyIssuerFromDocument(doc apiv1.McpProxyIssuerDocument) (gwmodels.MCPProxyIssuerInput, error) {
	if doc.ApiVersion != GroupVersion {
		return gwmodels.MCPProxyIssuerInput{}, fmt.Errorf("%w: apiVersion must be %q, got %q", ErrDocument, GroupVersion, doc.ApiVersion)
	}
	if doc.Kind != KindMcpProxyIssuer {
		return gwmodels.MCPProxyIssuerInput{}, fmt.Errorf("%w: kind must be %q on this route, got %q", ErrDocument, KindMcpProxyIssuer, doc.Kind)
	}
	in := gwmodels.MCPProxyIssuerInput{Audience: doc.Spec.Audience.Get()}
	if doc.Spec.Issuer != nil {
		in.Issuer = strings.TrimSpace(*doc.Spec.Issuer)
	}
	for _, t := range doc.Spec.Tools {
		tool := gwmodels.MCPToolRuleInput{Name: t.Name, Claims: make([]gwmodels.MCPToolClaim, 0, len(t.Claims))}
		for _, c := range t.Claims {
			tool.Claims = append(tool.Claims, gwmodels.MCPToolClaim{Claim: c.Claim, Values: c.Values})
		}
		in.Tools = append(in.Tools, tool)
	}
	return in, nil
}

// MCPProxyIssuerCreateFromDocument turns a posted create document into the service input.
func MCPProxyIssuerCreateFromDocument(doc apiv1.McpProxyIssuerCreateDocument) (gwmodels.MCPProxyIssuerInput, error) {
	issuer := doc.Spec.Issuer
	return MCPProxyIssuerFromDocument(apiv1.McpProxyIssuerDocument{
		ApiVersion: doc.ApiVersion, Kind: doc.Kind, Metadata: doc.Metadata,
		Spec: apiv1.McpProxyIssuerSpec{Issuer: &issuer, Audience: doc.Spec.Audience, Tools: doc.Spec.Tools},
	})
}
