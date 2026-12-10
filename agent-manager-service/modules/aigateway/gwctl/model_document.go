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

package gwctl

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwconv"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwspec"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsvc"
)

// Kinds of the Model documents.
const (
	kindModel         = "Model"
	kindModelEndpoint = "ModelEndpoint"
)

// decodedDocument is a posted document's envelope plus whether its spec declared `gateways`. The generated spec
// types drop an empty list (omitempty), so only the raw spec tells an absent key (keep the placement) from [] (undeploy).
type decodedDocument struct {
	gatewaysDeclared bool
}

// decodeDocument decodes a posted document of a kind and checks what a Go type cannot: apiVersion, kind and
// metadata.name.
func decodeDocument[T any](body []byte, kind string, into *T, apiVersion, gotKind, name func(*T) string) (decodedDocument, error) {
	var out decodedDocument
	if err := json.Unmarshal(body, into); err != nil {
		return out, fmt.Errorf("%w: %w", gwconv.ErrDocument, err)
	}
	if v := apiVersion(into); v != gwconv.GroupVersion {
		return out, fmt.Errorf("%w: apiVersion must be %q, got %q", gwconv.ErrDocument, gwconv.GroupVersion, v)
	}
	if k := gotKind(into); k != kind {
		return out, fmt.Errorf("%w: kind must be %q on this route, got %q", gwconv.ErrDocument, kind, k)
	}
	if strings.TrimSpace(name(into)) == "" {
		return out, fmt.Errorf("%w: metadata.name is required", gwconv.ErrDocument)
	}
	var envelope struct {
		Spec map[string]json.RawMessage `json:"spec"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return out, fmt.Errorf("%w: %w", gwconv.ErrDocument, err)
	}
	if envelope.Spec == nil {
		return out, fmt.Errorf("%w: spec is required", gwconv.ErrDocument)
	}
	_, out.gatewaysDeclared = envelope.Spec["gateways"]
	return out, nil
}

func decodeModelDocument(body []byte) (gwspec.ModelDocument, decodedDocument, error) {
	var doc gwspec.ModelDocument
	d, err := decodeDocument(body, kindModel, &doc,
		func(d *gwspec.ModelDocument) string { return d.ApiVersion },
		func(d *gwspec.ModelDocument) string { return d.Kind },
		func(d *gwspec.ModelDocument) string { return d.Metadata.Name })
	return doc, d, err
}

func decodeModelEndpointDocument(body []byte) (gwspec.ModelEndpointDocument, decodedDocument, error) {
	var doc gwspec.ModelEndpointDocument
	d, err := decodeDocument(body, kindModelEndpoint, &doc,
		func(d *gwspec.ModelEndpointDocument) string { return d.ApiVersion },
		func(d *gwspec.ModelEndpointDocument) string { return d.Kind },
		func(d *gwspec.ModelEndpointDocument) string { return d.Metadata.Name })
	return doc, d, err
}

// modelInputFromDocument is the service input a Model document asks for.
func modelInputFromDocument(doc gwspec.ModelDocument) *gwsvc.ModelInput {
	sp := doc.Spec
	in := &gwsvc.ModelInput{
		Handle: doc.Metadata.Name, Name: sp.DisplayName, Description: deref(sp.Description), Version: sp.Version,
		ModelName: sp.ModelName, Endpoints: sp.Endpoints, Routing: routingFromSpec(sp.Routing),
		Policies: policiesFromSpec(sp.Policies), FaultPolicies: policiesFromSpec(sp.FaultPolicies),
	}
	for _, t := range sp.Targets {
		in.Targets = append(in.Targets, gwsvc.ModelTargetInput{ProviderID: t.Provider, Name: t.Name, Alias: deref(t.Alias)})
	}
	return in
}

// endpointInputFromDocument is the service input a model endpoint document asks for.
func endpointInputFromDocument(doc gwspec.ModelEndpointDocument) *gwsvc.ModelEndpointInput {
	sp := doc.Spec
	in := &gwsvc.ModelEndpointInput{
		Handle: doc.Metadata.Name, Name: sp.DisplayName, Description: deref(sp.Description), Version: sp.Version,
		Context: sp.Context, InboundFormat: deref(sp.InboundFormat),
		Policies: policiesFromSpec(sp.Policies), TransformersSet: sp.Transformers != nil,
	}
	if sp.Security != nil {
		in.SecurityEnabled = sp.Security.Enabled
	}
	for _, t := range sp.Transformers {
		in.Transformers = append(in.Transformers, gwmodels.ModelEndpointTransformer{
			ProviderID: t.Provider, Template: t.Template, Type: t.Type, Version: t.Version, Params: t.Params,
		})
	}
	return in
}

// placedGateways is the declared placement read back: the handles of the gateways the artifact is placed on, the
// form a document writes, so a GET, edit and PUT is stable.
func placedGateways(placement []gwmodels.DeploymentSummary) []string {
	out := make([]string, 0, len(placement))
	for _, p := range placement {
		out = append(out, p.GatewayName)
	}
	sort.Strings(out)
	return out
}

// documentMetadata is a document's name, UUID and creation time. Who created it and when it last changed
// are server-written facts, so they go in status (gwconv.ResourceStatus).
func documentMetadata(handle string, id uuid.UUID, a *gwmodels.Artifact) gwspec.DocumentMetadata {
	meta := gwspec.DocumentMetadata{Name: handle}
	if id != uuid.Nil {
		uid := id.String()
		meta.Uid = &uid
	}
	if a != nil && !a.CreatedAt.IsZero() {
		created := a.CreatedAt
		meta.CreationTimestamp = &created
	}
	return meta
}

// artifactOrigin is where the artifact was created; empty without an artifact row.
func artifactOrigin(a *gwmodels.Artifact) string {
	if a == nil {
		return ""
	}
	return a.Origin
}

// artifactUpdated is when the artifact last changed; zero when there is none.
func artifactUpdated(a *gwmodels.Artifact) time.Time {
	if a == nil {
		return time.Time{}
	}
	return a.UpdatedAt
}

// modelDocument renders a Model as its document. Targets name their provider by its name.
func modelDocument(v *gwsvc.ModelView) gwspec.ModelDocument {
	m := v.Model
	spec := gwspec.ModelSpec{
		DisplayName: m.Configuration.Name, Description: strPtr(m.Description), Version: m.Configuration.Version,
		ModelName: m.ModelName, Endpoints: m.Configuration.Endpoints, Targets: []gwspec.ModelTarget{},
		Policies: policiesToSpec(m.Configuration.Policies), FaultPolicies: policiesToSpec(m.Configuration.FaultPolicies),
		Gateways: placedGateways(v.Placement),
	}
	if r := m.Configuration.Routing; r != nil {
		spec.Routing = &gwspec.ModelRouting{Policy: gwspec.ModelRoutingPolicy{Name: r.Policy.Name, Version: r.Policy.Version}, Params: r.Params}
	}
	for _, t := range m.Targets {
		provider := t.ProviderID.String()
		if p, ok := v.Providers[t.ProviderID]; ok && p.Handle != "" {
			provider = p.Handle
		}
		spec.Targets = append(spec.Targets, gwspec.ModelTarget{Provider: provider, Name: t.UpstreamName, Alias: t.Alias})
	}
	placement := v.Placement
	if placement == nil {
		placement = []gwmodels.DeploymentSummary{}
	}
	return gwspec.ModelDocument{
		ApiVersion: gwconv.GroupVersion, Kind: kindModel,
		Metadata: documentMetadata(m.Configuration.Handle, m.UUID, m.Artifact),
		Spec:     spec,
		Status:   gwconv.ResourceStatus(placement, m.CreatedBy, artifactUpdated(m.Artifact), artifactOrigin(m.Artifact)),
	}
}

// modelEndpointDocument renders an endpoint, or the reserved one, as its document.
func modelEndpointDocument(v *gwsvc.ModelEndpointView) gwspec.ModelEndpointDocument {
	status := &gwspec.ModelEndpointStatus{}
	for _, b := range v.BaseURLs {
		status.BaseUrls = append(status.BaseUrls, gwspec.ModelEndpointBaseUrl{GatewayId: b.GatewayID, GatewayName: strPtr(b.GatewayName), Url: b.URL})
	}
	sort.Slice(status.BaseUrls, func(i, j int) bool { return status.BaseUrls[i].Url < status.BaseUrls[j].Url })
	count := int32(v.ModelCount)
	status.ModelCount = &count
	enabled := true
	if v.Endpoint == nil {
		// No gateway has pushed the default endpoint yet, so it is placed nowhere: reported, and empty.
		reserved, origin, readOnly := true, gwmodels.OriginGatewayAPI, true
		status.Reserved, status.Origin, status.ReadOnly = &reserved, &origin, &readOnly
		status.Gateways = []gwspec.DeploymentSummary{}
		format := gwmodels.ModelInboundOpenAI
		return gwspec.ModelEndpointDocument{
			ApiVersion: gwconv.GroupVersion, Kind: kindModelEndpoint,
			Metadata: gwspec.DocumentMetadata{Name: gwmodels.DefaultModelEndpointHandle},
			Spec: gwspec.ModelEndpointSpec{
				DisplayName: gwmodels.DefaultModelEndpointName, Version: "v1.0", Context: gwmodels.DefaultModelEndpointContext,
				InboundFormat: &format, Security: &gwspec.ModelEndpointSecurity{Enabled: &enabled},
			},
			Status: status,
		}
	}
	e := v.Endpoint
	c := e.Configuration
	enabled = c.Security.Enabled
	format := c.InboundFormat
	spec := gwspec.ModelEndpointSpec{
		DisplayName: c.Name, Description: strPtr(e.Description), Version: c.Version, Context: c.Context,
		InboundFormat: &format, Security: &gwspec.ModelEndpointSecurity{Enabled: &enabled},
		Policies: policiesToSpec(c.Policies), Gateways: placedGateways(v.Placement),
	}
	for _, t := range c.Transformers {
		provider := t.ProviderID
		if provider != nil {
			if id, err := uuid.Parse(*provider); err == nil {
				if p, ok := v.Providers[id]; ok && p.Handle != "" {
					handle := p.Handle
					provider = &handle
				}
			}
		}
		spec.Transformers = append(spec.Transformers, gwspec.ModelEndpointTransformer{
			Provider: provider, Template: t.Template, Type: t.Type, Version: t.Version, Params: t.Params,
		})
	}
	if e.Reserved() {
		reserved := true
		status.Reserved = &reserved
	}
	rs := gwconv.ResourceStatus(v.Placement, "", time.Time{}, artifactOrigin(e.Artifact))
	status.Origin, status.ReadOnly = rs.Origin, rs.ReadOnly
	status.Gateways = rs.Gateways
	if status.Gateways == nil {
		status.Gateways = []gwspec.DeploymentSummary{}
	}
	return gwspec.ModelEndpointDocument{
		ApiVersion: gwconv.GroupVersion, Kind: kindModelEndpoint,
		Metadata: documentMetadata(c.Handle, e.UUID, e.Artifact),
		Spec:     spec,
		Status:   status,
	}
}

// placementWarnings renders the gateways a placement could not reach, for status.warnings.
func placementWarnings(results []gwsvc.PlacementResult) []string {
	var out []string
	for _, r := range results {
		if r.Err == nil {
			continue
		}
		verb := "not deployed to"
		if r.Removed {
			verb = "not undeployed from"
		}
		out = append(out, fmt.Sprintf("%s gateway %s: %s", verb, r.GatewayID, r.Err.Error()))
	}
	return out
}
