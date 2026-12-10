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

package gwsvc

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtx"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/reconcile"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dberr"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// Model routers the gateway build ships at v1, by the version a Model must name. llm-header-router and
// typesafe-jev-model-routing ship only at v0 (gateway build.yaml), so they are left out until they reach v1.
var modelRouters = map[string]string{
	"model-round-robin":          "v1",
	"model-weighted-round-robin": "v1",
}

// defaultEndpointTemplates are the provider templates the gateway-provisioned `openai` endpoint can serve: its own
// format, and the templates its seed transformers cover.
var defaultEndpointTemplates = map[string]bool{
	"openai": true, "azure-openai": true, "anthropic": true, "gemini": true, "awsbedrock": true, "mistralai": true,
}

var (
	handlePattern  = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	versionPattern = regexp.MustCompile(`^v\d+\.\d+$`)
	namePattern    = regexp.MustCompile(`^[a-zA-Z0-9\-_\. ]{1,100}$`)
	aliasPattern   = regexp.MustCompile(`^[a-zA-Z0-9\-_]{1,100}$`)
	majorPattern   = regexp.MustCompile(`^v\d+$`)
	contextPattern = regexp.MustCompile(`^\/([a-zA-Z0-9_\-\/]*[^\/])?$`)
)

// ModelInput is a Model as a create or update asks for it.
type ModelInput struct {
	Handle        string
	Name          string
	Description   string
	Version       string
	ModelName     string
	Endpoints     []string
	Targets       []ModelTargetInput
	Routing       *gwmodels.ModelRouting
	Policies      []gwmodels.GatewayPolicy
	FaultPolicies []gwmodels.GatewayPolicy
	// Force applies an update that would break agents bound to the Model (a changed modelName, or a dropped
	// endpoint they call); without it such an update is refused.
	Force bool
}

// ModelTargetInput is one target as a request names it.
type ModelTargetInput struct {
	ProviderID string
	Name       string
	Alias      string
}

// ModelEndpointInput is a model endpoint as a create or update asks for it.
type ModelEndpointInput struct {
	Handle          string
	Name            string
	Description     string
	Version         string
	Context         string
	InboundFormat   string
	SecurityEnabled *bool
	Transformers    []gwmodels.ModelEndpointTransformer
	TransformersSet bool
	Policies        []gwmodels.GatewayPolicy
	// Force applies an update that would break agents bound through the endpoint (a changed context, inbound
	// format or API key setting); without it such an update is refused.
	Force bool
}

// ModelView is a Model with what a response shows next to it.
type ModelView struct {
	Model     *gwmodels.Model
	Providers map[uuid.UUID]gwmodels.ModelProviderRef
	Status    string
	Gateways  []string
	// Placement is each gateway the Model is placed on, with its status there.
	Placement []gwmodels.DeploymentSummary
	// Affected lists the agent bindings a forced update broke; empty otherwise.
	Affected []gwerr.BoundAgentUse
}

// ModelEndpointView is a model endpoint, or the reserved one (Endpoint nil), with where clients reach it.
type ModelEndpointView struct {
	Endpoint  *gwmodels.ModelEndpoint
	Providers map[uuid.UUID]gwmodels.ModelProviderRef
	Status    string
	BaseURLs  []ModelEndpointBaseURL
	// Placement is each gateway a stored endpoint is placed on, with its status there; nil for the reserved one.
	Placement []gwmodels.DeploymentSummary
	// Affected lists the agent bindings a forced update broke; empty otherwise.
	Affected []gwerr.BoundAgentUse
	// ModelCount is how many of the organization's Models name the endpoint.
	ModelCount int
}

// ModelEndpointBaseURL is where clients call an endpoint on one gateway.
type ModelEndpointBaseURL struct {
	GatewayID      string
	GatewayName    string
	EnvironmentIDs []string
	URL            string
}

// ModelService manages Models and model endpoints.
type ModelService struct {
	repo           gwrepo.ModelRepository
	deploymentRepo gwrepo.DeploymentRepository
	gatewayRepo    gwrepo.GatewayRepository
	tx             TxRunner
	core           *reconcile.Core
	// inUse reports the agent model configurations that use a Model; nil when there are none to check.
	inUse func(ctx context.Context, ouID string, modelID uuid.UUID) ([]string, error)
	// bindings lists an organization's agent model bindings; nil when there are none to check.
	bindings func(ctx context.Context, ouID string) ([]ModelBindingUse, error)
	// targetKeys, when set, revokes the provider keys a Model no longer needs.
	targetKeys *ModelTargetKeys
}

// SetTargetKeys sets the keeper of the Models' provider credentials.
func (s *ModelService) SetTargetKeys(k *ModelTargetKeys) { s.targetKeys = k }

// NewModelService creates the Model service.
func NewModelService(
	repo gwrepo.ModelRepository,
	deploymentRepo gwrepo.DeploymentRepository,
	gatewayRepo gwrepo.GatewayRepository,
	tx TxRunner,
	core *reconcile.Core,
) *ModelService {
	return &ModelService{repo: repo, deploymentRepo: deploymentRepo, gatewayRepo: gatewayRepo, tx: tx, core: core}
}

// SetBindingLookup sets how Model and endpoint updates find the agent bindings a change would break.
func (s *ModelService) SetBindingLookup(fn func(ctx context.Context, ouID string) ([]ModelBindingUse, error)) {
	s.bindings = fn
}

// boundUses returns the agent bindings that match, as refusals list them.
func (s *ModelService) boundUses(ctx context.Context, ouID string, match func(ModelBindingUse) bool) ([]gwerr.BoundAgentUse, error) {
	if s.bindings == nil {
		return nil, nil
	}
	all, err := s.bindings(ctx, ouID)
	if err != nil {
		return nil, err
	}
	var out []gwerr.BoundAgentUse
	for _, b := range all {
		if match(b) {
			out = append(out, b.boundAgentUse())
		}
	}
	return out, nil
}

// ModelConsumer is an agent model configuration that binds a Model: who calls it, through which endpoint, with
// which key.
type ModelConsumer struct {
	AgentName         string
	ProjectName       string
	ConfigurationName string
	Endpoint          string
	APIKeyName        string
}

// ListModelConsumers lists the agent model configurations bound to a Model, one per configuration, for impact
// checks before a change and the "used by" views; the counterpart of an LLM provider's consumers.
func (s *ModelService) ListModelConsumers(ctx context.Context, ouID string, modelID uuid.UUID) ([]ModelConsumer, error) {
	if _, err := s.repo.GetModel(ctx, ouID, modelID); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, gwerr.ErrModelNotFound
		}
		return nil, fmt.Errorf("failed to get model: %w", err)
	}
	out := []ModelConsumer{}
	if s.bindings == nil {
		return out, nil
	}
	all, err := s.bindings(ctx, ouID)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, b := range all {
		key := b.Project + "/" + b.AgentID + "/" + b.Config
		if b.ModelID != modelID || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, ModelConsumer{AgentName: b.AgentID, ProjectName: b.Project, ConfigurationName: b.Config, Endpoint: b.Endpoint, APIKeyName: b.KeyName})
	}
	return out, nil
}

// SetInUseCheck sets how a Model delete finds the agent model configurations still using it.
func (s *ModelService) SetInUseCheck(fn func(ctx context.Context, ouID string, modelID uuid.UUID) ([]string, error)) {
	s.inUse = fn
}

func invalid(format string, args ...interface{}) error {
	return fmt.Errorf("%w: %s", httpx.ErrInvalidInput, fmt.Sprintf(format, args...))
}

func normalizeModelContext(c string) string {
	c = strings.TrimRight(strings.TrimSpace(c), "/")
	if c == "" {
		return "/"
	}
	return c
}

// IsReservedModelContext reports whether context is the default endpoint's, which no artifact may use.
func IsReservedModelContext(context string) bool {
	return normalizeModelContext(context) == gwmodels.DefaultModelEndpointContext
}

// --- Models ------------------------------------------------------------------------------------------------------

// validateModel checks a Model's own fields, resolves its targets against the org's providers, and checks each
// endpoint can serve every target's provider. It returns the targets and the providers they name.
func (s *ModelService) validateModel(
	ctx context.Context, ouID string, in *ModelInput, self uuid.UUID,
) ([]gwmodels.ModelTarget, map[uuid.UUID]gwmodels.ModelProviderRef, error) {
	if !handlePattern.MatchString(in.Handle) {
		return nil, nil, invalid("id must be lowercase letters, digits and hyphens, at most 63 characters")
	}
	if !namePattern.MatchString(in.Name) {
		return nil, nil, invalid("name must be 1-100 letters, digits, spaces, hyphens, underscores or dots")
	}
	if !versionPattern.MatchString(in.Version) {
		return nil, nil, invalid("version must look like v1.0")
	}
	if in.ModelName == "" || len(in.ModelName) > 256 {
		return nil, nil, invalid("modelName must be 1-256 characters")
	}
	if len(in.Endpoints) == 0 {
		in.Endpoints = []string{gwmodels.DefaultModelEndpointHandle}
	}
	if len(in.Endpoints) > 64 {
		return nil, nil, invalid("a model can name at most 64 endpoints")
	}
	if len(in.Targets) == 0 {
		return nil, nil, invalid("a model needs at least one target")
	}
	taken, err := s.repo.ModelNameTaken(ctx, ouID, in.ModelName, self)
	if err != nil {
		return nil, nil, err
	}
	if taken {
		return nil, nil, gwerr.ErrModelNameInUse
	}

	ids := make([]uuid.UUID, 0, len(in.Targets))
	for i, t := range in.Targets {
		id, err := s.providerRef(ctx, ouID, t.ProviderID)
		if err != nil {
			return nil, nil, invalid("targets[%d].provider: %s", i, err.Error())
		}
		ids = append(ids, id)
	}
	providers, err := s.repo.Providers(ctx, ouID, ids)
	if err != nil {
		return nil, nil, err
	}

	targets := make([]gwmodels.ModelTarget, 0, len(in.Targets))
	pairs := map[string]bool{}
	names := map[string]bool{}
	for i, t := range in.Targets {
		if _, ok := providers[ids[i]]; !ok {
			return nil, nil, invalid("targets[%d]: provider %s not found", i, t.ProviderID)
		}
		if t.Name == "" || len(t.Name) > 256 {
			return nil, nil, invalid("targets[%d].name must be 1-256 characters", i)
		}
		pair := ids[i].String() + "/" + t.Name
		if pairs[pair] {
			return nil, nil, invalid("targets[%d]: the provider and name pair is already a target", i)
		}
		pairs[pair] = true
		target := gwmodels.ModelTarget{ProviderID: ids[i], UpstreamName: t.Name}
		if t.Alias != "" {
			if !aliasPattern.MatchString(t.Alias) {
				return nil, nil, invalid("targets[%d].alias must be letters, digits, hyphens or underscores", i)
			}
			alias := t.Alias
			target.Alias = &alias
		}
		if names[target.RoutingName()] {
			return nil, nil, invalid("targets[%d]: %q already names a target; give one of them an alias", i, target.RoutingName())
		}
		names[target.RoutingName()] = true
		targets = append(targets, target)
	}

	if len(targets) > 1 && in.Routing == nil {
		return nil, nil, invalid("routing is required when a model has more than one target")
	}
	if in.Routing != nil {
		version, ok := modelRouters[in.Routing.Policy.Name]
		if !ok {
			return nil, nil, invalid("routing.policy.name %q is not a supported model router; use model-round-robin or model-weighted-round-robin", in.Routing.Policy.Name)
		}
		if in.Routing.Policy.Version != version {
			return nil, nil, invalid("routing.policy.version must be %s for %s", version, in.Routing.Policy.Name)
		}
		if err := checkRoutingNames(in.Routing.Params, names); err != nil {
			return nil, nil, err
		}
	}
	for i, p := range append(append([]gwmodels.GatewayPolicy{}, in.Policies...), in.FaultPolicies...) {
		if p.Name == "" || !majorPattern.MatchString(p.Version) {
			return nil, nil, invalid("policy %d needs a name and a major version such as v1", i)
		}
	}

	seen := map[string]bool{}
	for _, handle := range in.Endpoints {
		if seen[handle] {
			return nil, nil, invalid("endpoint %q is named twice", handle)
		}
		seen[handle] = true
		if err := s.checkEndpointServes(ctx, ouID, handle, targets, providers); err != nil {
			return nil, nil, err
		}
	}
	return targets, providers, nil
}

// checkRoutingNames refuses routing params whose model fields name no target: the gateway would silently send
// those requests to the first target.
func checkRoutingNames(params map[string]interface{}, names map[string]bool) error {
	var walk func(v interface{}) error
	walk = func(v interface{}) error {
		switch x := v.(type) {
		case map[string]interface{}:
			for k, val := range x {
				if k == "model" || k == "defaultModel" || k == "modelName" {
					if name, ok := val.(string); ok && !names[name] {
						return invalid("routing params name %q, which is not a target's alias or name", name)
					}
				}
				if err := walk(val); err != nil {
					return err
				}
			}
		case []interface{}:
			for _, item := range x {
				if err := walk(item); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return walk(map[string]interface{}(params))
}

// checkEndpointServes refuses an endpoint that does not exist, or that has no transformer for a target's provider
// whose format differs from the endpoint's.
func (s *ModelService) checkEndpointServes(
	ctx context.Context, ouID, handle string, targets []gwmodels.ModelTarget, providers map[uuid.UUID]gwmodels.ModelProviderRef,
) error {
	if handle == gwmodels.DefaultModelEndpointHandle {
		for _, t := range targets {
			if p := providers[t.ProviderID]; !defaultEndpointTemplates[p.Template] {
				return invalid("endpoint openai has no transformer for provider %s (template %s)", p.Handle, p.Template)
			}
		}
		return nil
	}
	e, err := s.repo.GetEndpointByHandle(ctx, ouID, handle)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return invalid("endpoint %q not found", handle)
	}
	if err != nil {
		return err
	}
	return endpointServes(e.Configuration, targets, providers)
}

// endpointServes checks the endpoint has a transformer for each target's provider whose format differs from it.
func endpointServes(c gwmodels.ModelEndpointConfig, targets []gwmodels.ModelTarget, providers map[uuid.UUID]gwmodels.ModelProviderRef) error {
	for _, t := range targets {
		p := providers[t.ProviderID]
		if p.Template == c.InboundFormat {
			continue
		}
		covered := false
		for _, tr := range c.Transformers {
			if (tr.ProviderID != nil && *tr.ProviderID == p.UUID.String()) || (tr.Template != nil && *tr.Template == p.Template) {
				covered = true
				break
			}
		}
		if !covered {
			return invalid("endpoint %s has no transformer for provider %s (template %s)", c.Handle, p.Handle, p.Template)
		}
	}
	return nil
}

func modelFromInput(in *ModelInput, targets []gwmodels.ModelTarget) *gwmodels.Model {
	return &gwmodels.Model{
		Description: in.Description,
		ModelName:   in.ModelName,
		Configuration: gwmodels.ModelConfig{
			Name: in.Name, Handle: in.Handle, Version: in.Version, Endpoints: in.Endpoints,
			Routing: in.Routing, Policies: in.Policies, FaultPolicies: in.FaultPolicies,
		},
		Targets: targets,
	}
}

// CreateModel validates and stores a Model. It is deployed separately.
func (s *ModelService) CreateModel(ctx context.Context, ouID, createdBy string, in *ModelInput) (*ModelView, error) {
	targets, providers, err := s.validateModel(ctx, ouID, in, uuid.Nil)
	if err != nil {
		return nil, err
	}
	m := modelFromInput(in, targets)
	m.OrgID = ouID
	m.CreatedBy = createdBy
	if err := s.repo.CreateModel(ctx, m); err != nil {
		if dberr.IsDuplicateKey(err) {
			return nil, gwerr.ErrModelExists
		}
		return nil, fmt.Errorf("failed to create model: %w", err)
	}
	stored, err := s.repo.GetModel(ctx, ouID, m.UUID)
	if err != nil {
		return nil, fmt.Errorf("failed to read back model: %w", err)
	}
	return &ModelView{Model: stored, Providers: providers, Status: gwmodels.ModelStatusPending}, nil
}

// UpdateModel replaces a Model's configuration and redeploys it where it is deployed.
func (s *ModelService) UpdateModel(ctx context.Context, ouID string, modelID uuid.UUID, in *ModelInput) (*ModelView, error) {
	existing, err := s.repo.GetModel(ctx, ouID, modelID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, gwerr.ErrModelNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get model: %w", err)
	}
	if existing.Imported() {
		// The gateway owns everything but the description, so nothing else is checked, written or redeployed.
		existing.Description = in.Description
		if err := s.repo.UpdateModel(ctx, existing); err != nil {
			return nil, fmt.Errorf("failed to update model: %w", err)
		}
		return s.GetModel(ctx, ouID, modelID)
	}
	in.Handle = existing.Configuration.Handle
	targets, _, err := s.validateModel(ctx, ouID, in, modelID)
	if err != nil {
		return nil, err
	}
	affected, err := s.modelChangeBreaks(ctx, ouID, existing, in)
	if err != nil {
		return nil, err
	}
	m := modelFromInput(in, targets)
	m.UUID, m.OrgID = modelID, ouID
	gateways, err := s.deploymentRepo.PlacedGateways(ctx, ouID, modelID)
	if err != nil {
		return nil, fmt.Errorf("failed to list the model's gateways: %w", err)
	}
	if err := s.repo.UpdateModel(ctx, m); err != nil {
		if dberr.IsDuplicateKey(err) {
			return nil, gwerr.ErrModelExists
		}
		return nil, fmt.Errorf("failed to update model: %w", err)
	}
	if s.targetKeys != nil {
		keep := map[uuid.UUID]bool{}
		for _, t := range targets {
			keep[t.ProviderID] = true
		}
		s.targetKeys.Revoke(ctx, ouID, existing, keep)
	}
	if err := s.markStale(ctx, gwmodels.KindModel, ouID, modelID, gateways, "model updated"); err != nil {
		return nil, err
	}
	v, err := s.GetModel(ctx, ouID, modelID)
	if err != nil {
		return nil, err
	}
	v.Affected = affected
	return v, nil
}

// modelChangeBreaks finds the agents an update would break: every agent bound to the Model when its modelName
// changes (they send the old name), and those bound through an endpoint the update drops. Without in.Force a
// non-empty result refuses the update; with it, the bindings are returned for the response and the audit record.
func (s *ModelService) modelChangeBreaks(ctx context.Context, ouID string, existing *gwmodels.Model, in *ModelInput) ([]gwerr.BoundAgentUse, error) {
	served := map[string]bool{}
	for _, e := range in.Endpoints {
		served[e] = true
	}
	renamed := existing.ModelName != in.ModelName
	uses, err := s.boundUses(ctx, ouID, func(b ModelBindingUse) bool {
		return b.ModelID == existing.UUID && (renamed || !served[b.Endpoint])
	})
	if err != nil || len(uses) == 0 {
		return nil, err
	}
	if in.Force {
		return uses, nil
	}
	change := "dropping an endpoint they call"
	if renamed {
		change = fmt.Sprintf("changing modelName from %s to %s", existing.ModelName, in.ModelName)
	}
	return nil, &gwerr.BoundAgentsError{Err: gwerr.ErrModelInUse, Change: change, Uses: uses}
}

func (s *ModelService) markStale(ctx context.Context, kind, ouID string, id uuid.UUID, gateways []string, reason string) error {
	if len(gateways) == 0 || s.core == nil {
		return nil
	}
	ids := make([]uuid.UUID, 0, len(gateways))
	for _, g := range gateways {
		if gid, err := uuid.Parse(g); err == nil {
			ids = append(ids, gid)
		}
	}
	if err := s.core.MarkStale(ctx, kind, ouID, id, ids, reason); err != nil {
		return fmt.Errorf("failed to redeploy: %w", err)
	}
	return nil
}

// statusOf summarises an artifact's deployment rows: failed when any failed, deployed when any is deployed,
// otherwise pending. It also returns the gateways it is placed on.
func (s *ModelService) statusOf(ctx context.Context, ouID string, id uuid.UUID) (string, []string, error) {
	rows, err := s.deploymentRepo.StatusRecords(ctx, ouID, id)
	if err != nil {
		return "", nil, fmt.Errorf("failed to read deployment status: %w", err)
	}
	status := gwmodels.ModelStatusPending
	var gateways []string
	for _, r := range rows {
		if r.StatusDesired != gwmodels.DeploymentStatusDeployed {
			continue
		}
		gateways = append(gateways, r.GatewayUUID.String())
		switch r.Status {
		case gwmodels.DeploymentStatusFailed:
			status = gwmodels.ModelStatusFailed
		case gwmodels.DeploymentStatusDeployed:
			if status != gwmodels.ModelStatusFailed {
				status = gwmodels.ModelStatusDeployed
			}
		}
	}
	sort.Strings(gateways)
	return status, gateways, nil
}

// GetModel returns a Model with its providers and deployment status.
func (s *ModelService) GetModel(ctx context.Context, ouID string, modelID uuid.UUID) (*ModelView, error) {
	m, err := s.repo.GetModel(ctx, ouID, modelID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, gwerr.ErrModelNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get model: %w", err)
	}
	return s.view(ctx, ouID, m)
}

func (s *ModelService) view(ctx context.Context, ouID string, m *gwmodels.Model) (*ModelView, error) {
	providers, err := s.repo.Providers(ctx, ouID, modelProviderIDs(m))
	if err != nil {
		return nil, err
	}
	status, gateways, err := s.statusOf(ctx, ouID, m.UUID)
	if err != nil {
		return nil, err
	}
	placement, err := artifactPlacement(ctx, s.gatewayRepo, s.deploymentRepo, ouID, []uuid.UUID{m.UUID})
	if err != nil {
		return nil, err
	}
	return &ModelView{Model: m, Providers: providers, Status: status, Gateways: gateways, Placement: placement[m.UUID]}, nil
}

// ProviderID resolves an LLM provider of the org from its name or UUID.
func (s *ModelService) ProviderID(ctx context.Context, ouID, ref string) (uuid.UUID, error) {
	id, err := s.providerRef(ctx, ouID, ref)
	if err != nil {
		return uuid.Nil, fmt.Errorf("%w: provider: %w", httpx.ErrInvalidInput, err)
	}
	return id, nil
}

// providerRef resolves an LLM provider of the org from its name or UUID.
func (s *ModelService) providerRef(ctx context.Context, ouID, ref string) (uuid.UUID, error) {
	if ref == "" {
		return uuid.Nil, errors.New("required")
	}
	id, err := s.repo.ArtifactID(ctx, ouID, gwmodels.KindLLMProvider, ref)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return uuid.Nil, fmt.Errorf("LLM provider %s not found", ref)
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("failed to resolve LLM provider %s: %w", ref, err)
	}
	return id, nil
}

// ResolveModel resolves a Model of the org from its name or UUID.
func (s *ModelService) ResolveModel(ctx context.Context, ouID, ref string) (uuid.UUID, error) {
	id, err := s.repo.ArtifactID(ctx, ouID, gwmodels.KindModel, ref)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return uuid.Nil, gwerr.ErrModelNotFound
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("failed to resolve model: %w", err)
	}
	return id, nil
}

// ListModels returns a page of the org's Models. gatewayID keeps the Models placed on that gateway.
func (s *ModelService) ListModels(
	ctx context.Context, ouID string, filter gwmodels.ModelListFilter, gatewayID *string, limit, offset int,
) ([]*ModelView, int64, error) {
	if gatewayID != nil {
		ids, err := s.modelsOnGateway(ctx, ouID, *gatewayID)
		if err != nil {
			return nil, 0, err
		}
		filter.ModelIDs = ids
	}
	models, total, err := s.repo.ListModels(ctx, ouID, filter, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	out := make([]*ModelView, 0, len(models))
	for _, m := range models {
		v, err := s.view(ctx, ouID, m)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, v)
	}
	return out, total, nil
}

// modelsOnGateway is the org's Models placed on the gateway.
func (s *ModelService) modelsOnGateway(ctx context.Context, ouID, gatewayID string) ([]uuid.UUID, error) {
	all, _, err := s.repo.ListModels(ctx, ouID, gwmodels.ModelListFilter{}, 10000, 0)
	if err != nil {
		return nil, err
	}
	ids := []uuid.UUID{}
	for _, m := range all {
		gateways, err := s.deploymentRepo.PlacedGateways(ctx, ouID, m.UUID)
		if err != nil {
			return nil, fmt.Errorf("failed to list the model's gateways: %w", err)
		}
		for _, g := range gateways {
			if g == gatewayID {
				ids = append(ids, m.UUID)
				break
			}
		}
	}
	return ids, nil
}

// DeleteModel undeploys the Model from every gateway and deletes it. The delete event drops its keys too.
func (s *ModelService) DeleteModel(ctx context.Context, ouID string, modelID uuid.UUID) error {
	m, err := s.repo.GetModel(ctx, ouID, modelID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return gwerr.ErrModelNotFound
	}
	if err != nil {
		return fmt.Errorf("failed to get model: %w", err)
	}
	// A gateway still running an import would keep serving it: refused until the gateway removes it.
	if m.Imported() {
		if err := requireImportUndeployed(ctx, s.deploymentRepo, ouID, m.UUID); err != nil {
			return err
		}
	}
	// Deleting it would cut off the agents bound to it: refused, listing them, until they are deleted or switched.
	if s.bindings != nil {
		uses, err := s.boundUses(ctx, ouID, func(b ModelBindingUse) bool { return b.ModelID == modelID })
		if err != nil {
			return err
		}
		if len(uses) > 0 {
			return &gwerr.BoundAgentsError{Err: gwerr.ErrModelInUse, Change: "deleting it", Uses: uses, NoForce: true}
		}
	} else if s.inUse != nil {
		users, err := s.inUse(ctx, ouID, modelID)
		if err != nil {
			return err
		}
		if len(users) > 0 {
			return fmt.Errorf("%w: %s", gwerr.ErrModelInUse, strings.Join(users, ", "))
		}
	}
	ref := modelPlacement(m, ouID, uuid.Nil).ArtifactRef
	if err := s.deleteArtifact(ctx, ref, func(ctx context.Context) error { return s.repo.DeleteModel(ctx, ouID, modelID) }); err != nil {
		return err
	}
	if s.targetKeys != nil {
		s.targetKeys.Revoke(ctx, ouID, m, nil)
	}
	return nil
}

// deleteArtifact undeploys an artifact from every gateway it is placed on, then deletes it with its delete events.
func (s *ModelService) deleteArtifact(ctx context.Context, ref gwmodels.ArtifactRef, del func(ctx context.Context) error) error {
	gateways, err := s.deploymentRepo.PlacedGateways(ctx, ref.OUID, ref.ArtifactUUID)
	if err != nil {
		return fmt.Errorf("failed to list gateways: %w", err)
	}
	return s.tx(ctx, func(tx *gorm.DB) error {
		for _, g := range gateways {
			gid, err := uuid.Parse(g)
			if err != nil {
				continue
			}
			if err := s.core.Undeploy(ctx, tx, gwmodels.Placement{ArtifactRef: ref, GatewayUUID: gid}); err != nil &&
				!errors.Is(err, gwerr.ErrDeploymentNotActive) {
				return fmt.Errorf("failed to undeploy from gateway %s: %w", g, err)
			}
		}
		events, err := s.core.PrepareDelete(ctx, tx, ref)
		if err != nil {
			return err
		}
		if err := del(gwtx.With(ctx, tx)); err != nil {
			return err
		}
		return events.Publish(ctx, tx)
	})
}

// ProviderModels is the handles of the Models that use a provider.
func (s *ModelService) ProviderModels(ctx context.Context, ouID string, providerID uuid.UUID) ([]string, error) {
	return s.repo.ModelsUsingProvider(ctx, ouID, providerID)
}

// ProviderModelCounts counts the Models using each provider.
func (s *ModelService) ProviderModelCounts(ctx context.Context, ouID string, providerIDs []uuid.UUID) (map[uuid.UUID]int, error) {
	return s.repo.ModelCountsByProvider(ctx, ouID, providerIDs)
}

// --- Model endpoints ---------------------------------------------------------------------------------------------

// maxEndpointContext is the longest model endpoint context the gateway accepts.
const maxEndpointContext = 200

var inboundFormats = map[string]bool{
	gwmodels.ModelInboundOpenAI: true, gwmodels.ModelInboundAnthropic: true, gwmodels.ModelInboundGemini: true,
}

func (s *ModelService) validateEndpoint(ctx context.Context, ouID string, in *ModelEndpointInput) error {
	if !handlePattern.MatchString(in.Handle) {
		return invalid("id must be lowercase letters, digits and hyphens, at most 63 characters")
	}
	if in.Handle == gwmodels.DefaultModelEndpointHandle {
		return gwerr.ErrModelEndpointReserved
	}
	if !namePattern.MatchString(in.Name) {
		return invalid("name must be 1-100 letters, digits, spaces, hyphens, underscores or dots")
	}
	if !versionPattern.MatchString(in.Version) {
		return invalid("version must look like v1.0")
	}
	if !contextPattern.MatchString(in.Context) || in.Context == "/" {
		return invalid("context must start with / and have no trailing slash")
	}
	// The gateway refuses a longer context, which would turn a 201 here into a failed deploy.
	if len(in.Context) > maxEndpointContext {
		return invalid("context must be at most %d characters", maxEndpointContext)
	}
	if IsReservedModelContext(in.Context) {
		return gwerr.ErrModelEndpointReserved
	}
	if in.InboundFormat == "" {
		in.InboundFormat = gwmodels.ModelInboundOpenAI
	}
	if !inboundFormats[in.InboundFormat] {
		return invalid("inboundFormat must be openai, anthropic or gemini")
	}
	for i, t := range in.Transformers {
		if (t.ProviderID == nil) == (t.Template == nil) {
			return invalid("transformers[%d] must set exactly one of provider or template", i)
		}
		if t.Type == "" {
			return invalid("transformers[%d].type is required", i)
		}
		if t.Type != "none" && (t.Version == nil || !majorPattern.MatchString(*t.Version)) {
			return invalid("transformers[%d].version must be a major version such as v0", i)
		}
		if t.ProviderID != nil {
			id, err := s.providerRef(ctx, ouID, *t.ProviderID)
			if err != nil {
				return invalid("transformers[%d].provider: %s", i, err.Error())
			}
			resolved := id.String()
			in.Transformers[i].ProviderID = &resolved
		}
	}
	for i, p := range in.Policies {
		if p.Name == "" || !majorPattern.MatchString(p.Version) {
			return invalid("policies[%d] needs a name and a major version such as v1", i)
		}
	}
	return nil
}

// endpointConfig is the endpoint configuration a create or update stores. An update replaces the whole configuration,
// as a create does (RFC 9110 PUT): an omitted security means API keys on, and omitted transformers mean the defaults
// for an OpenAI-format endpoint and none for another format.
func endpointConfig(in *ModelEndpointInput) gwmodels.ModelEndpointConfig {
	c := gwmodels.ModelEndpointConfig{
		Name: in.Name, Handle: in.Handle, Version: in.Version, Context: normalizeModelContext(in.Context),
		InboundFormat: in.InboundFormat, Policies: in.Policies,
		Security: gwmodels.ModelEndpointSecurity{Enabled: true},
	}
	if in.SecurityEnabled != nil {
		c.Security.Enabled = *in.SecurityEnabled
	}
	switch {
	case in.TransformersSet:
		c.Transformers = in.Transformers
	case c.InboundFormat == gwmodels.ModelInboundOpenAI:
		c.Transformers = DefaultModelEndpointTransformers()
	}
	return c
}

// CreateModelEndpoint validates and stores an endpoint. It is deployed separately.
func (s *ModelService) CreateModelEndpoint(ctx context.Context, ouID, createdBy string, in *ModelEndpointInput) (*ModelEndpointView, error) {
	if err := s.validateEndpoint(ctx, ouID, in); err != nil {
		return nil, err
	}
	e := &gwmodels.ModelEndpoint{
		OrgID: ouID, Description: in.Description, CreatedBy: createdBy, Configuration: endpointConfig(in),
	}
	if err := s.repo.CreateEndpoint(ctx, e); err != nil {
		if dberr.IsDuplicateKey(err) {
			return nil, gwerr.ErrModelEndpointExists
		}
		return nil, fmt.Errorf("failed to create model endpoint: %w", err)
	}
	return s.GetModelEndpoint(ctx, ouID, e.UUID.String())
}

// UpdateModelEndpoint replaces an endpoint's configuration, refusing a change that would stop it serving a Model
// that names it, and redeploys it where it is deployed.
func (s *ModelService) UpdateModelEndpoint(ctx context.Context, ouID, endpointID string, in *ModelEndpointInput) (*ModelEndpointView, error) {
	if endpointID == gwmodels.DefaultModelEndpointHandle {
		return nil, gwerr.ErrModelEndpointReserved
	}
	existing, err := s.getStoredEndpoint(ctx, ouID, endpointID)
	if err != nil {
		return nil, err
	}
	if existing.Reserved() {
		return nil, gwerr.ErrModelEndpointReserved
	}
	if existing.Imported() {
		// The gateway owns everything but the description, so nothing else is checked, written or redeployed.
		existing.Description = in.Description
		if err := s.repo.UpdateEndpoint(ctx, existing); err != nil {
			return nil, fmt.Errorf("failed to update model endpoint: %w", err)
		}
		return s.GetModelEndpoint(ctx, ouID, existing.UUID.String())
	}
	in.Handle = existing.Configuration.Handle
	if err := s.validateEndpoint(ctx, ouID, in); err != nil {
		return nil, err
	}
	next := endpointConfig(in)
	if err := s.checkEndpointStillServes(ctx, ouID, next); err != nil {
		return nil, err
	}
	affected, err := s.endpointChangeBreaks(ctx, ouID, existing.Configuration, next, in.Force)
	if err != nil {
		return nil, err
	}
	gateways, err := s.deploymentRepo.PlacedGateways(ctx, ouID, existing.UUID)
	if err != nil {
		return nil, fmt.Errorf("failed to list the endpoint's gateways: %w", err)
	}
	existing.Configuration = next
	existing.Description = in.Description
	if err := s.repo.UpdateEndpoint(ctx, existing); err != nil {
		if dberr.IsDuplicateKey(err) {
			return nil, gwerr.ErrModelEndpointExists
		}
		return nil, fmt.Errorf("failed to update model endpoint: %w", err)
	}
	if err := s.markStale(ctx, gwmodels.KindModelEndpoint, ouID, existing.UUID, gateways, "model endpoint updated"); err != nil {
		return nil, err
	}
	v, err := s.GetModelEndpoint(ctx, ouID, existing.UUID.String())
	if err != nil {
		return nil, err
	}
	v.Affected = affected
	return v, nil
}

// endpointChangeBreaks finds the agents bound through the endpoint when an update changes what they were given or
// how they call it: the context (their URL), the inbound format (their requests), or whether API keys are checked.
// Without force a non-empty result refuses the update.
func (s *ModelService) endpointChangeBreaks(ctx context.Context, ouID string, prev, next gwmodels.ModelEndpointConfig, force bool) ([]gwerr.BoundAgentUse, error) {
	var changes []string
	if normalizeModelContext(prev.Context) != next.Context {
		changes = append(changes, fmt.Sprintf("changing the context from %s to %s", prev.Context, next.Context))
	}
	if prev.InboundFormat != next.InboundFormat {
		changes = append(changes, fmt.Sprintf("changing the inbound format from %s to %s", prev.InboundFormat, next.InboundFormat))
	}
	if prev.Security.Enabled != next.Security.Enabled {
		changes = append(changes, "changing whether API keys are checked")
	}
	if len(changes) == 0 {
		return nil, nil
	}
	uses, err := s.boundUses(ctx, ouID, func(b ModelBindingUse) bool { return b.Endpoint == prev.Handle })
	if err != nil || len(uses) == 0 {
		return nil, err
	}
	if force {
		return uses, nil
	}
	return nil, &gwerr.BoundAgentsError{Err: gwerr.ErrModelEndpointInUse, Change: strings.Join(changes, " and "), Uses: uses}
}

// checkEndpointStillServes re-checks every Model that names the endpoint against its next configuration.
func (s *ModelService) checkEndpointStillServes(ctx context.Context, ouID string, next gwmodels.ModelEndpointConfig) error {
	models, _, err := s.repo.ListModels(ctx, ouID, gwmodels.ModelListFilter{Endpoint: next.Handle}, 10000, 0)
	if err != nil {
		return err
	}
	var broken []gwerr.EndpointModel
	for _, m := range models {
		providers, err := s.repo.Providers(ctx, ouID, modelProviderIDs(m))
		if err != nil {
			return err
		}
		if err := endpointServes(next, m.Targets, providers); err != nil {
			broken = append(broken, gwerr.EndpointModel{Model: m.Configuration.Handle, Reason: endpointServeReason(err)})
		}
	}
	if len(broken) > 0 {
		return &gwerr.EndpointModelsError{Err: gwerr.ErrModelEndpointUnservable, Detail: "the change would stop it serving", Models: broken}
	}
	return nil
}

func (s *ModelService) getStoredEndpoint(ctx context.Context, ouID, endpointID string) (*gwmodels.ModelEndpoint, error) {
	var (
		e   *gwmodels.ModelEndpoint
		err error
	)
	if id, parseErr := uuid.Parse(endpointID); parseErr == nil {
		e, err = s.repo.GetEndpoint(ctx, ouID, id)
	} else {
		e, err = s.repo.GetEndpointByHandle(ctx, ouID, endpointID)
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, gwerr.ErrModelEndpointNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get model endpoint: %w", err)
	}
	return e, nil
}

// GetModelEndpoint returns an endpoint by UUID or handle; `openai` is the reserved, gateway-provisioned one.
func (s *ModelService) GetModelEndpoint(ctx context.Context, ouID, endpointID string) (*ModelEndpointView, error) {
	var v *ModelEndpointView
	var err error
	if endpointID == gwmodels.DefaultModelEndpointHandle {
		v, err = s.defaultEndpoint(ctx, ouID, nil)
	} else {
		var e *gwmodels.ModelEndpoint
		if e, err = s.getStoredEndpoint(ctx, ouID, endpointID); err != nil {
			return nil, err
		}
		v, err = s.endpointView(ctx, ouID, e, nil)
	}
	if err != nil {
		return nil, err
	}
	if err := s.countModels(ctx, ouID, []*ModelEndpointView{v}); err != nil {
		return nil, err
	}
	return v, nil
}

// countModels sets each endpoint's ModelCount: the Models of the organization that name it.
func (s *ModelService) countModels(ctx context.Context, ouID string, views []*ModelEndpointView) error {
	models, _, err := s.repo.ListModels(ctx, ouID, gwmodels.ModelListFilter{}, 10000, 0)
	if err != nil {
		return err
	}
	counts := map[string]int{}
	for _, m := range models {
		for _, e := range m.Configuration.Endpoints {
			counts[e]++
		}
	}
	for _, v := range views {
		handle := gwmodels.DefaultModelEndpointHandle
		if v.Endpoint != nil {
			handle = v.Endpoint.Configuration.Handle
		}
		v.ModelCount = counts[handle]
	}
	return nil
}

func (s *ModelService) endpointView(ctx context.Context, ouID string, e *gwmodels.ModelEndpoint, env *uuid.UUID) (*ModelEndpointView, error) {
	var ids []uuid.UUID
	for _, t := range e.Configuration.Transformers {
		if t.ProviderID != nil {
			if id, err := uuid.Parse(*t.ProviderID); err == nil {
				ids = append(ids, id)
			}
		}
	}
	providers, err := s.repo.Providers(ctx, ouID, ids)
	if err != nil {
		return nil, err
	}
	status, placed, err := s.statusOf(ctx, ouID, e.UUID)
	if err != nil {
		return nil, err
	}
	gateways, err := s.egressGateways(ctx, ouID, env)
	if err != nil {
		return nil, err
	}
	onGateway := map[string]bool{}
	for _, g := range placed {
		onGateway[g] = true
	}
	var urls []ModelEndpointBaseURL
	for _, g := range gateways {
		if onGateway[g.GatewayID] {
			g.URL += e.Configuration.Context
			urls = append(urls, g)
		}
	}
	placement, err := artifactPlacement(ctx, s.gatewayRepo, s.deploymentRepo, ouID, []uuid.UUID{e.UUID})
	if err != nil {
		return nil, err
	}
	return &ModelEndpointView{Endpoint: e, Providers: providers, Status: status, BaseURLs: urls, Placement: placement[e.UUID]}, nil
}

// defaultEndpoint is the reserved `openai` endpoint each gateway provisions and pushes to AMP. Once a gateway has
// pushed it, it is the stored import, deployed where gateways report it; until then it is placed nowhere, and so in
// effect nowhere.
func (s *ModelService) defaultEndpoint(ctx context.Context, ouID string, env *uuid.UUID) (*ModelEndpointView, error) {
	e, err := s.repo.GetEndpointByHandle(ctx, ouID, gwmodels.DefaultModelEndpointHandle)
	if err == nil {
		return s.endpointView(ctx, ouID, e, env)
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, fmt.Errorf("failed to get the default model endpoint: %w", err)
	}
	return &ModelEndpointView{Status: gwmodels.ModelStatusPending, Placement: []gwmodels.DeploymentSummary{}}, nil
}

// egressGateways is each of the org's egress-capable gateways (of env, when set) with the base its routes are
// served on.
func (s *ModelService) egressGateways(ctx context.Context, ouID string, env *uuid.UUID) ([]ModelEndpointBaseURL, error) {
	gateways, err := s.gatewayRepo.GetByOrganizationID(ctx, ouID)
	if err != nil {
		return nil, fmt.Errorf("failed to list gateways: %w", err)
	}
	ids := make([]string, 0, len(gateways))
	for _, g := range gateways {
		ids = append(ids, g.UUID.String())
	}
	mappings, err := s.gatewayRepo.GetEnvironmentMappingsByGatewayIDs(ids)
	if err != nil {
		return nil, fmt.Errorf("failed to read gateway environments: %w", err)
	}
	var out []ModelEndpointBaseURL
	for _, g := range gateways {
		if !g.IsEgressCapable() {
			continue
		}
		var envs []string
		inEnv := env == nil
		for _, m := range mappings[g.UUID.String()] {
			envs = append(envs, m.EnvironmentUUID.String())
			if env != nil && m.EnvironmentUUID == *env {
				inEnv = true
			}
		}
		if !inEnv {
			continue
		}
		// The gateway's handle (metadata.name), as status.gateways names it.
		out = append(out, ModelEndpointBaseURL{
			GatewayID: g.UUID.String(), GatewayName: g.Name, EnvironmentIDs: envs, URL: mcpProxyServingBase(g, nil),
		})
	}
	return out, nil
}

// ListModelEndpoints returns the reserved endpoint first, then a page of the org's stored endpoints.
func (s *ModelService) ListModelEndpoints(ctx context.Context, ouID string, env *uuid.UUID, limit, offset int) ([]*ModelEndpointView, int64, error) {
	stored, total, err := s.repo.ListEndpoints(ctx, ouID, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	// The stored default endpoint is listed first, as the reserved one, and not again in its page.
	page := stored[:0]
	for _, e := range stored {
		if e.Reserved() {
			total--
			continue
		}
		page = append(page, e)
	}
	stored = page
	out := make([]*ModelEndpointView, 0, len(stored)+1)
	if offset == 0 {
		def, err := s.defaultEndpoint(ctx, ouID, env)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, def)
	}
	for _, e := range stored {
		v, err := s.endpointView(ctx, ouID, e, env)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, v)
	}
	if err := s.countModels(ctx, ouID, out); err != nil {
		return nil, 0, err
	}
	return out, total + 1, nil
}

// DeleteModelEndpoint undeploys and deletes an endpoint no Model names.
func (s *ModelService) DeleteModelEndpoint(ctx context.Context, ouID, endpointID string) error {
	if endpointID == gwmodels.DefaultModelEndpointHandle {
		return gwerr.ErrModelEndpointReserved
	}
	e, err := s.getStoredEndpoint(ctx, ouID, endpointID)
	if err != nil {
		return err
	}
	if e.Reserved() {
		return gwerr.ErrModelEndpointReserved
	}
	if e.Imported() {
		if err := requireImportUndeployed(ctx, s.deploymentRepo, ouID, e.UUID); err != nil {
			return err
		}
	}
	users, err := s.repo.ModelsUsingEndpoint(ctx, ouID, e.Configuration.Handle)
	if err != nil {
		return err
	}
	if len(users) > 0 {
		models := make([]gwerr.EndpointModel, 0, len(users))
		for _, u := range users {
			models = append(models, gwerr.EndpointModel{Model: u})
		}
		return &gwerr.EndpointModelsError{Err: gwerr.ErrModelEndpointInUse, Detail: "remove it from these Models' endpoints first:", Models: models}
	}
	ref := endpointPlacement(e, ouID, uuid.Nil).ArtifactRef
	return s.deleteArtifact(ctx, ref, func(ctx context.Context) error { return s.repo.DeleteEndpoint(ctx, ouID, e.UUID) })
}

func modelPlacement(m *gwmodels.Model, ouID string, gateway uuid.UUID) gwmodels.Placement {
	return gwmodels.Placement{
		ArtifactRef: gwmodels.ArtifactRef{OUID: ouID, ArtifactUUID: m.UUID, Kind: gwmodels.KindModel, Handle: m.Configuration.Handle},
		GatewayUUID: gateway,
	}
}

func endpointPlacement(e *gwmodels.ModelEndpoint, ouID string, gateway uuid.UUID) gwmodels.Placement {
	return gwmodels.Placement{
		ArtifactRef: gwmodels.ArtifactRef{
			OUID: ouID, ArtifactUUID: e.UUID, Kind: gwmodels.KindModelEndpoint, Handle: e.Configuration.Handle,
		},
		GatewayUUID: gateway,
	}
}

// endpointServeReason is endpointServes' refusal without its invalid-input prefix, for a refusal's Model list.
func endpointServeReason(err error) string {
	return strings.TrimPrefix(err.Error(), httpx.ErrInvalidInput.Error()+": ")
}
