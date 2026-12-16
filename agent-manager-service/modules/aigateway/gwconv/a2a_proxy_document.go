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
	"fmt"
	"strings"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
)

// KindA2aProxy is the kind of an A2A proxy document.
const KindA2aProxy = "A2aProxy"

// ProtocolA2A is the only protocol an A2A proxy speaks.
const ProtocolA2A = "a2a"

// A2AProxyDocument renders a proxy of the project as its document; the upstream secret is never part of it.
func A2AProxyDocument(project string, p gwmodels.A2AProxyStatus) apiv1.A2aProxyDocument {
	protocol, displayName, state := ProtocolA2A, p.AgentDisplayName, string(p.Status)
	created, updated := p.CreatedAt, p.UpdatedAt
	spec := apiv1.A2aProxySpec{Agent: p.AgentName, Protocol: &protocol}
	if displayName != "" {
		spec.DisplayName = &displayName
	}
	if p.UpstreamAuthHeader != "" {
		spec.Upstream = &apiv1.A2aProxyUpstream{Auth: &apiv1.A2AProxyUpstreamAuth{Header: p.UpstreamAuthHeader}}
	}
	status := &apiv1.A2aProxyStatus{State: &state}
	if p.StatusReason != "" {
		reason := p.StatusReason
		status.Reason = &reason
	}
	if p.GatewayURL != "" {
		url := p.GatewayURL
		status.GatewayUrl = &url
	}
	if !updated.IsZero() {
		status.UpdateTimestamp = &updated
	}
	metadata := apiv1.GatewayDocumentMetadata{Name: p.AgentName, Annotations: modkit.ProjectAnnotations(project)}
	if !created.IsZero() {
		metadata.CreationTimestamp = &created
	}
	return apiv1.A2aProxyDocument{ApiVersion: GroupVersion, Kind: KindA2aProxy, Metadata: metadata, Spec: spec, Status: status}
}

// SavedA2AProxyDocument is a written document as it was saved, when its status cannot be read back: no status,
// and never the upstream secret.
func SavedA2AProxyDocument(project string, doc apiv1.A2aProxyDocument) apiv1.A2aProxyDocument {
	protocol := ProtocolA2A
	spec := apiv1.A2aProxySpec{Agent: doc.Spec.Agent, Protocol: &protocol}
	if doc.Spec.Upstream != nil && doc.Spec.Upstream.Auth != nil {
		spec.Upstream = &apiv1.A2aProxyUpstream{Auth: &apiv1.A2AProxyUpstreamAuth{Header: doc.Spec.Upstream.Auth.Header}}
	}
	metadata := apiv1.GatewayDocumentMetadata{Name: doc.Metadata.Name, Annotations: modkit.ProjectAnnotations(project)}
	return apiv1.A2aProxyDocument{ApiVersion: GroupVersion, Kind: KindA2aProxy, Metadata: metadata, Spec: spec}
}

// A2AProxyFromDocument decodes a posted or put document and checks what a Go type cannot. The upstream auth keeps
// its three cases apart: absent (clear the credential), a header alone (keep the stored secret), a header and value.
func A2AProxyFromDocument(body []byte) (apiv1.A2aProxyDocument, *gwmodels.A2AProxyAuthUpdate, error) {
	var doc apiv1.A2aProxyDocument
	if err := json.Unmarshal(body, &doc); err != nil {
		return doc, nil, fmt.Errorf("%w: %w", ErrDocument, err)
	}
	if doc.ApiVersion != GroupVersion {
		return doc, nil, fmt.Errorf("%w: apiVersion must be %q, got %q", ErrDocument, GroupVersion, doc.ApiVersion)
	}
	if doc.Kind != KindA2aProxy {
		return doc, nil, fmt.Errorf("%w: kind must be %q on this route, got %q", ErrDocument, KindA2aProxy, doc.Kind)
	}
	if strings.TrimSpace(doc.Metadata.Name) == "" {
		return doc, nil, fmt.Errorf("%w: metadata.name is required - it is the proxy's handle", ErrDocument)
	}
	if modkit.ProjectOf(doc.Metadata.Annotations) == "" {
		return doc, nil, fmt.Errorf("%w: metadata.annotations[%q] is required - it names the proxy's project",
			ErrDocument, modkit.AnnotationProjectID)
	}
	if err := modkit.CheckAnnotations(doc.Metadata.Annotations); err != nil {
		return doc, nil, fmt.Errorf("%w: %w", ErrDocument, err)
	}
	if strings.TrimSpace(doc.Spec.Agent) == "" {
		return doc, nil, fmt.Errorf("%w: spec.agent is required - it names the external agent the proxy fronts", ErrDocument)
	}
	if doc.Spec.Agent != doc.Metadata.Name {
		return doc, nil, fmt.Errorf("%w: metadata.name must equal spec.agent", ErrDocument)
	}
	if doc.Spec.Protocol != nil && *doc.Spec.Protocol != ProtocolA2A {
		return doc, nil, fmt.Errorf("%w: spec.protocol must be %q", ErrDocument, ProtocolA2A)
	}
	if doc.Spec.Upstream == nil || doc.Spec.Upstream.Auth == nil {
		return doc, nil, nil
	}
	auth := doc.Spec.Upstream.Auth
	return doc, &gwmodels.A2AProxyAuthUpdate{Header: auth.Header, Value: auth.Value}, nil
}
