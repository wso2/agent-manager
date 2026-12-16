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

package gwsvc

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"gopkg.in/yaml.v3"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/eventhub"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtx"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/reconcile"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

const apiVersionModel = "gateway.api-platform.wso2.com/v1"

// Gateway events for Models and model endpoints. The gateway acks them with resource types "model" and
// "modelendpoint".
const (
	eventModelDeployed           = "model.deployed"
	eventModelUndeployed         = "model.undeployed"
	eventModelDeleted            = "model.deleted"
	eventModelEndpointDeployed   = "modelendpoint.deployed"
	eventModelEndpointUndeployed = "modelendpoint.undeployed"
	eventModelEndpointDeleted    = "modelendpoint.deleted"
)

// ModelDeploymentEvent tells the gateway to fetch and deploy a Model (modelId) or endpoint (endpointId).
type ModelDeploymentEvent struct {
	ModelID        string    `json:"modelId,omitempty"`
	EndpointID     string    `json:"endpointId,omitempty"`
	DeploymentID   string    `json:"deploymentId,omitempty"`
	PerformedAt    time.Time `json:"performedAt"`
	GatewayID      string    `json:"gatewayId"`
	OrganizationID string    `json:"organizationId"`
	Status         string    `json:"status,omitempty"`
}

// ModelTargetAuth is the credential the gateway presents to a provider reached through its own route. It is
// rendered only for such targets; a secret reference is resolved when the gateway fetches the Model.
type ModelTargetAuth struct {
	Type      string `yaml:"type"`
	Header    string `yaml:"header,omitempty"`
	Value     string `yaml:"value,omitempty"`
	SecretRef string `yaml:"secretRef,omitempty"`
}

type modelYAML struct {
	APIVersion string             `yaml:"apiVersion"`
	Kind       string             `yaml:"kind"`
	Metadata   DeploymentMetadata `yaml:"metadata"`
	Spec       modelSpecYAML      `yaml:"spec"`
}

type modelSpecYAML struct {
	DisplayName   string                   `yaml:"displayName"`
	Version       string                   `yaml:"version"`
	ModelName     string                   `yaml:"modelName"`
	Endpoints     []string                 `yaml:"endpoints"`
	Targets       []modelTargetYAML        `yaml:"targets"`
	Routing       *modelRoutingYAML        `yaml:"routing,omitempty"`
	Policies      []gwmodels.GatewayPolicy `yaml:"policies,omitempty"`
	FaultPolicies []gwmodels.GatewayPolicy `yaml:"faultPolicies,omitempty"`
}

type modelRoutingYAML struct {
	Policy struct {
		Name    string `yaml:"name"`
		Version string `yaml:"version"`
	} `yaml:"policy"`
	Params map[string]any `yaml:"params,omitempty"`
}

type modelTargetYAML struct {
	Name     string           `yaml:"name"`
	Provider string           `yaml:"provider"`
	Alias    string           `yaml:"alias,omitempty"`
	Auth     *ModelTargetAuth `yaml:"auth,omitempty"`
}

type modelEndpointYAML struct {
	APIVersion string                `yaml:"apiVersion"`
	Kind       string                `yaml:"kind"`
	Metadata   DeploymentMetadata    `yaml:"metadata"`
	Spec       modelEndpointSpecYAML `yaml:"spec"`
}

type modelEndpointSpecYAML struct {
	DisplayName     string                      `yaml:"displayName"`
	Version         string                      `yaml:"version"`
	Context         string                      `yaml:"context"`
	InboundTemplate string                      `yaml:"inboundTemplate"`
	Policies        []gwmodels.GatewayPolicy    `yaml:"policies"`
	Transformers    []modelEndpointTransformerY `yaml:"transformers,omitempty"`
}

type modelEndpointTransformerY struct {
	Provider      string                 `yaml:"provider,omitempty"`
	Template      string                 `yaml:"template,omitempty"`
	Type          string                 `yaml:"type"`
	Version       string                 `yaml:"version,omitempty"`
	Params        map[string]interface{} `yaml:"params,omitempty"`
	UpstreamPaths []string               `yaml:"upstreamPaths,omitempty"`
}

// ModelTargetCredentials returns the credential to render for each target position of a Model, or nil for none.
type ModelTargetCredentials func(ctx context.Context, m *gwmodels.Model) (map[int]*ModelTargetAuth, error)

// ModelKind deploys Models. Gateways store a Model under its UUID.
type ModelKind struct {
	db          *gorm.DB
	core        modkit.CoreAPI
	credentials ModelTargetCredentials
}

// NewModelKind reads Models from the core and their gateway configs through the request's transaction when there is
// one.
func NewModelKind(db *gorm.DB, core modkit.CoreAPI) *ModelKind { return &ModelKind{db: db, core: core} }

// SetTargetCredentials sets how routed targets get their credential.
func (k *ModelKind) SetTargetCredentials(fn ModelTargetCredentials) { k.credentials = fn }

func (k *ModelKind) Name() string        { return gwmodels.KindModel }
func (k *ModelKind) RendersInline() bool { return true }

func (k *ModelKind) GatewayArtifactID(artifact gwmodels.ArtifactRef) string {
	return artifact.ArtifactUUID.String()
}

// Render renders the gateway's Model resource.
func (k *ModelKind) Render(ctx context.Context, artifact gwmodels.ArtifactRef) (reconcile.Rendered, error) {
	repo := gwrepo.NewModelRepo(gwtx.Or(ctx, k.db), k.core)
	m, err := repo.GetModel(ctx, artifact.OUID, artifact.ArtifactUUID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return reconcile.Rendered{}, reconcile.Permanent(fmt.Errorf("model %s not found", artifact.ArtifactUUID))
	}
	if err != nil {
		return reconcile.Rendered{}, fmt.Errorf("failed to load model: %w", err)
	}
	if !m.HasGatewayConfig() {
		return reconcile.Rendered{}, reconcile.Permanent(fmt.Errorf("model %s has no gateway config", artifact.ArtifactUUID))
	}
	var creds map[int]*ModelTargetAuth
	if k.credentials != nil {
		if creds, err = k.credentials(ctx, m); err != nil {
			return reconcile.Rendered{}, err
		}
	}
	content, err := renderModel(m, creds)
	if err != nil {
		return reconcile.Rendered{}, reconcile.Permanent(fmt.Errorf("%w: invalid model configuration: %w", httpx.ErrInvalidInput, err))
	}
	return renderedDeployment(m.Handle(), content), nil
}

func (k *ModelKind) DeployEvent(ref reconcile.EventRef) eventhub.Event {
	payload := &ModelDeploymentEvent{
		ModelID: ref.ArtifactUUID.String(), DeploymentID: ref.DeploymentID, PerformedAt: ref.PerformedAt,
		GatewayID: ref.GatewayUUID.String(), OrganizationID: ref.OUID, Status: string(gwmodels.DeploymentStatusDeployed),
	}
	return eventhub.NewGatewayEvent(eventModelDeployed, "CREATE", payload.ModelID, payload)
}

func (k *ModelKind) UndeployEvent(ref reconcile.EventRef) eventhub.Event {
	payload := &ModelDeploymentEvent{
		ModelID: ref.ArtifactUUID.String(), PerformedAt: ref.PerformedAt,
		GatewayID: ref.GatewayUUID.String(), OrganizationID: ref.OUID,
	}
	return eventhub.NewGatewayEvent(eventModelUndeployed, "DELETE", payload.ModelID, payload)
}

// DeleteEvent drops the Model and its keys from the gateway.
func (k *ModelKind) DeleteEvent(artifact gwmodels.ArtifactRef) eventhub.Event {
	payload := &ModelDeploymentEvent{ModelID: artifact.ArtifactUUID.String(), OrganizationID: artifact.OUID}
	return eventhub.NewGatewayEvent(eventModelDeleted, "DELETE", payload.ModelID, payload)
}

// renderModel renders the gateway's Model resource. Targets name providers by their handle.
func renderModel(m *gwmodels.Model, creds map[int]*ModelTargetAuth) ([]byte, error) {
	if len(m.Core.Targets) == 0 {
		return nil, errors.New("a model needs at least one target")
	}
	spec := modelSpecYAML{
		DisplayName: m.Core.DisplayName, Version: m.Core.Version, ModelName: m.Core.ModelName, Endpoints: m.Endpoints(),
		Policies: m.Gateway.Policies, FaultPolicies: m.Gateway.FaultPolicies,
	}
	if r := m.Core.Routing; r != nil {
		spec.Routing = &modelRoutingYAML{Params: r.Params}
		spec.Routing.Policy.Name, spec.Routing.Policy.Version = r.Policy, r.Version
	}
	for i, t := range m.Core.Targets {
		if t.Provider == "" {
			return nil, fmt.Errorf("target %d: provider %s not found", i, t.ProviderID)
		}
		spec.Targets = append(spec.Targets, modelTargetYAML{Name: t.Name, Provider: t.Provider, Alias: t.Alias, Auth: creds[i]})
	}
	return yaml.Marshal(modelYAML{
		APIVersion: apiVersionModel, Kind: gwmodels.KindModel, Metadata: DeploymentMetadata{Name: m.Handle()}, Spec: spec,
	})
}

// ModelEndpointKind deploys model endpoints. Gateways store an endpoint under its UUID.
type ModelEndpointKind struct {
	db   *gorm.DB
	core modkit.CoreAPI
}

// NewModelEndpointKind reads endpoints through the request's transaction when there is one.
func NewModelEndpointKind(db *gorm.DB, core modkit.CoreAPI) *ModelEndpointKind {
	return &ModelEndpointKind{db: db, core: core}
}

func (k *ModelEndpointKind) Name() string        { return gwmodels.KindModelEndpoint }
func (k *ModelEndpointKind) RendersInline() bool { return true }

func (k *ModelEndpointKind) GatewayArtifactID(artifact gwmodels.ArtifactRef) string {
	return artifact.ArtifactUUID.String()
}

// Render renders the gateway's ModelEndpoint resource.
func (k *ModelEndpointKind) Render(ctx context.Context, artifact gwmodels.ArtifactRef) (reconcile.Rendered, error) {
	repo := gwrepo.NewModelRepo(gwtx.Or(ctx, k.db), k.core)
	e, err := repo.GetEndpoint(ctx, artifact.OUID, artifact.ArtifactUUID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return reconcile.Rendered{}, reconcile.Permanent(fmt.Errorf("model endpoint %s not found", artifact.ArtifactUUID))
	}
	if err != nil {
		return reconcile.Rendered{}, fmt.Errorf("failed to load model endpoint: %w", err)
	}
	if !e.HasGatewayConfig() {
		return reconcile.Rendered{}, reconcile.Permanent(fmt.Errorf("model endpoint %s has no gateway config", artifact.ArtifactUUID))
	}
	var ids []uuid.UUID
	for _, t := range e.Gateway.Transformers {
		if t.ProviderID != nil {
			if id, err := uuid.Parse(*t.ProviderID); err == nil {
				ids = append(ids, id)
			}
		}
	}
	providers, err := repo.Providers(ctx, artifact.OUID, ids)
	if err != nil {
		return reconcile.Rendered{}, err
	}
	content, err := renderModelEndpoint(e, providers)
	if err != nil {
		return reconcile.Rendered{}, reconcile.Permanent(fmt.Errorf("%w: invalid model endpoint configuration: %w", httpx.ErrInvalidInput, err))
	}
	return renderedDeployment(e.Handle(), content), nil
}

func (k *ModelEndpointKind) DeployEvent(ref reconcile.EventRef) eventhub.Event {
	payload := &ModelDeploymentEvent{
		EndpointID: ref.ArtifactUUID.String(), DeploymentID: ref.DeploymentID, PerformedAt: ref.PerformedAt,
		GatewayID: ref.GatewayUUID.String(), OrganizationID: ref.OUID, Status: string(gwmodels.DeploymentStatusDeployed),
	}
	return eventhub.NewGatewayEvent(eventModelEndpointDeployed, "CREATE", payload.EndpointID, payload)
}

func (k *ModelEndpointKind) UndeployEvent(ref reconcile.EventRef) eventhub.Event {
	payload := &ModelDeploymentEvent{
		EndpointID: ref.ArtifactUUID.String(), PerformedAt: ref.PerformedAt,
		GatewayID: ref.GatewayUUID.String(), OrganizationID: ref.OUID,
	}
	return eventhub.NewGatewayEvent(eventModelEndpointUndeployed, "DELETE", payload.EndpointID, payload)
}

func (k *ModelEndpointKind) DeleteEvent(artifact gwmodels.ArtifactRef) eventhub.Event {
	payload := &ModelDeploymentEvent{EndpointID: artifact.ArtifactUUID.String(), OrganizationID: artifact.OUID}
	return eventhub.NewGatewayEvent(eventModelEndpointDeleted, "DELETE", payload.EndpointID, payload)
}

// endpointAuthPolicy is api-key-auth on `Authorization: Bearer <key>`, what OpenAI SDKs send and what the gateway's
// built-in endpoint uses.
func endpointAuthPolicy() gwmodels.GatewayPolicy {
	return gwmodels.GatewayPolicy{
		Name: apiKeyAuthPolicyName, Version: apiKeyAuthPolicyVersion,
		Params: map[string]interface{}{"key": "Authorization", "in": "header", "valuePrefix": "Bearer"},
	}
}

// renderModelEndpoint renders the gateway's ModelEndpoint resource. The policy list is always explicit: on the
// gateway an omitted list defaults to api-key-auth but an empty one serves the endpoint open.
func renderModelEndpoint(e *gwmodels.ModelEndpoint, providers map[uuid.UUID]gwmodels.ModelProviderRef) ([]byte, error) {
	c := e.Gateway
	policies := make([]gwmodels.GatewayPolicy, 0, len(c.Policies)+1)
	if c.Security.Enabled {
		policies = append(policies, endpointAuthPolicy())
	}
	policies = append(policies, c.Policies...)
	spec := modelEndpointSpecYAML{
		DisplayName: e.Core.DisplayName, Version: e.Core.Version, Context: e.Core.Context,
		InboundTemplate: e.Core.InboundFormat, Policies: policies,
	}
	for _, t := range c.Transformers {
		entry := modelEndpointTransformerY{Type: t.Type, Params: t.Params}
		if t.Version != nil {
			entry.Version = *t.Version
		}
		switch {
		case t.ProviderID != nil:
			id, err := uuid.Parse(*t.ProviderID)
			if err != nil {
				return nil, fmt.Errorf("transformer provider %q is not a UUID", *t.ProviderID)
			}
			p, ok := providers[id]
			if !ok {
				return nil, fmt.Errorf("transformer provider %s not found", id)
			}
			entry.Provider = p.Handle
		case t.Template != nil:
			entry.Template = *t.Template
			// A 'none' entry rewrites nothing, so the request goes upstream on the endpoint's own paths; the gateway
			// refuses upstreamPaths on it.
			if t.Type != "none" {
				entry.UpstreamPaths = defaultTransformerPaths[*t.Template]
			}
		}
		spec.Transformers = append(spec.Transformers, entry)
	}
	return yaml.Marshal(modelEndpointYAML{
		APIVersion: apiVersionModel, Kind: gwmodels.KindModelEndpoint,
		Metadata: DeploymentMetadata{Name: e.Handle()}, Spec: spec,
	})
}

// defaultTransformerVersion is the major version of the openai-to-* transformers the gateway ships.
const defaultTransformerVersion = "v0"

// defaultTransformerPaths are the paths the shipped transformers write upstream, as the gateway's own seed declares
// them; the gateway checks a routed provider's access control against them.
var defaultTransformerPaths = map[string][]string{
	"azure-openai": {"/openai/deployments/{upstreamModel}/chat/completions"},
	"anthropic":    {"/v1/messages"},
	"gemini": {
		"/{apiVersion:v1beta}/models/{upstreamModel}:generateContent",
		"/{apiVersion:v1beta}/models/{upstreamModel}:streamGenerateContent",
	},
	"awsbedrock": {"/model/{upstreamModel}/converse", "/model/{upstreamModel}/converse-stream"},
	"mistralai":  {"/v1/chat/completions"},
}

// DefaultModelEndpointTransformers are the entries a new OpenAI-format endpoint starts with: the gateway's seed set.
func DefaultModelEndpointTransformers() []gwmodels.ModelEndpointTransformer {
	entry := func(template, typ string, params map[string]interface{}) gwmodels.ModelEndpointTransformer {
		v := defaultTransformerVersion
		return gwmodels.ModelEndpointTransformer{Template: &template, Type: typ, Version: &v, Params: params}
	}
	return []gwmodels.ModelEndpointTransformer{
		entry("azure-openai", "openai-to-azure-openai-transformer",
			map[string]interface{}{"apiVersion": "{apiVersion}", "pathSuffix": "/chat/completions"}),
		entry("anthropic", "openai-to-anthropic-transformer",
			map[string]interface{}{"anthropicVersion": "{apiVersion:2023-06-01}"}),
		entry("gemini", "openai-to-gemini-transformer", map[string]interface{}{"apiVersion": "{apiVersion:v1beta}"}),
		entry("awsbedrock", "openai-to-bedrock-transformer", nil),
		entry("mistralai", "openai-to-mistral-transformer", nil),
	}
}
