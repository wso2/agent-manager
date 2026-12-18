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
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/reconcile"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// A Model and a model endpoint are the core's. The AI Gateway keeps how each is served: a Model's policies and an
// endpoint's security, transformers and policies, and on which gateways each is deployed. A core change reaches the
// gateways through the model.updated and model_endpoint.updated handlers, which redeploy where it is placed; before
// the core saves an update it asks this module (modelv1.Check) whether the gateways can serve it.

// defaultEndpointTemplates are the provider templates the built-in openai endpoint can serve: its own format, and
// the templates its seed transformers cover.
var defaultEndpointTemplates = map[string]bool{
	"openai": true, "azure-openai": true, "anthropic": true, "gemini": true, "awsbedrock": true, "mistralai": true,
}

var majorPattern = regexp.MustCompile(`^v\d+$`)

// ModelGatewayService serves the gateway configs of Models and model endpoints.
type ModelGatewayService struct {
	repo        *gwrepo.ModelRepo
	deployments *ModelDeploymentService
	gatewayRepo gwrepo.GatewayRepository
	statusRepo  gwrepo.DeploymentRepository
	core        *reconcile.Core
	tx          TxRunner
	targetKeys  *ModelTargetKeys
	// bindings lists the organization's agent model bindings; nil while agents cannot bind Models.
	bindings func(ctx context.Context, ouID string) ([]ModelBindingUse, error)
	// importGuard refuses changes to an endpoint a gateway pushed; nil allows them.
	importGuard *ImportGuard
}

// WithImportGuard makes the service refuse gateway config and placement changes to an endpoint a gateway created.
func (s *ModelGatewayService) WithImportGuard(g *ImportGuard) *ModelGatewayService {
	s.importGuard = g
	return s
}

// NewModelGatewayService creates the Model gateway config service.
func NewModelGatewayService(
	repo *gwrepo.ModelRepo, deployments *ModelDeploymentService, gatewayRepo gwrepo.GatewayRepository,
	statusRepo gwrepo.DeploymentRepository, core *reconcile.Core, tx TxRunner,
) *ModelGatewayService {
	return &ModelGatewayService{repo: repo, deployments: deployments, gatewayRepo: gatewayRepo, statusRepo: statusRepo, core: core, tx: tx}
}

// SetTargetKeys sets the keeper of the Models' provider credentials.
func (s *ModelGatewayService) SetTargetKeys(k *ModelTargetKeys) { s.targetKeys = k }

// ModelGatewayView is a Model's gateway config with where it is deployed.
type ModelGatewayView struct {
	Model       *gwmodels.Model
	Gateways    []string
	Deployments []gwmodels.DeploymentSummary
}

// ModelEndpointBaseURL is a gateway an endpoint can be served on, with the base its routes are served at.
type ModelEndpointBaseURL struct {
	GatewayID   string
	GatewayName string
	URL         string
	// Context is the context the gateway serves the endpoint at (EndpointContextOn).
	Context string
}

// ModelEndpointGatewayView is an endpoint's gateway config with where it is deployed and where it can be called.
type ModelEndpointGatewayView struct {
	Endpoint    *gwmodels.ModelEndpoint
	Gateways    []string
	Deployments []gwmodels.DeploymentSummary
	BaseURLs    []ModelEndpointBaseURL
	// ProviderHandles names the transformers' providers, by id.
	ProviderHandles map[string]string
}

// PlacementOutcome is a gateway config save: what was saved, and how each gateway's deploy or undeploy went.
type PlacementOutcome struct {
	Results []PlacementResult
}

func (s *ModelGatewayService) model(ctx context.Context, ouID, handle string) (*gwmodels.Model, error) {
	m, err := s.repo.GetModelByHandle(ctx, ouID, handle)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, gwerr.ErrModelNotFound
	}
	return m, err
}

func (s *ModelGatewayService) endpoint(ctx context.Context, ouID, handle string) (*gwmodels.ModelEndpoint, error) {
	e, err := s.repo.GetEndpointByHandle(ctx, ouID, handle)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, gwerr.ErrModelEndpointNotFound
	}
	return e, err
}

// placement is the handles of the gateways an artifact is placed on, with each one's status.
func (s *ModelGatewayService) placement(ctx context.Context, ouID string, id uuid.UUID) ([]string, []gwmodels.DeploymentSummary, error) {
	placed, err := s.statusRepo.PlacedGateways(ctx, ouID, id)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to list placed gateways: %w", err)
	}
	rows, err := s.statusRepo.StatusRecordsFor(ctx, ouID, []uuid.UUID{id})
	if err != nil {
		return nil, nil, fmt.Errorf("failed to read the placement: %w", err)
	}
	out := []gwmodels.DeploymentSummary{}
	for _, row := range rows {
		if row.StatusDesired != gwmodels.DeploymentStatusDeployed {
			continue
		}
		g, err := s.gatewayRepo.GetByUUID(row.GatewayUUID.String())
		if err != nil || g == nil {
			continue
		}
		updatedAt := row.UpdatedAt
		user := gwmodels.UserStatusOf(row)
		out = append(out, gwmodels.DeploymentSummary{
			GatewayID: row.GatewayUUID, GatewayName: g.Name, Status: user.Status,
			DeployedAt: &updatedAt, VHost: g.Vhost, Reason: user.Reason,
		})
	}
	handles := make([]string, 0, len(placed))
	for _, id := range placed {
		if g, err := s.gatewayRepo.GetByUUID(id); err == nil && g != nil {
			handles = append(handles, g.Name)
		}
	}
	return handles, out, nil
}

// GetModelGateway is the Model's gateway config and placement.
func (s *ModelGatewayService) GetModelGateway(ctx context.Context, ouID, handle string) (*ModelGatewayView, error) {
	m, err := s.model(ctx, ouID, handle)
	if err != nil {
		return nil, err
	}
	gateways, deployments, err := s.placement(ctx, ouID, m.UUID)
	if err != nil {
		return nil, err
	}
	return &ModelGatewayView{Model: m, Gateways: gateways, Deployments: deployments}, nil
}

func checkPolicies(field string, policies []gwmodels.GatewayPolicy) error {
	for i, p := range policies {
		if p.Name == "" || !majorPattern.MatchString(p.Version) {
			return invalidModel("%s[%d] needs a name and a major version such as v1", field, i)
		}
	}
	return nil
}

// SaveModelGateway saves the Model's gateway config and, when gateways is set, places it on exactly those gateways;
// otherwise it redeploys it where it is placed.
func (s *ModelGatewayService) SaveModelGateway(
	ctx context.Context, ouID, handle, createdBy string, cfg gwmodels.ModelGateway, gateways *[]string,
) (*ModelGatewayView, *PlacementOutcome, error) {
	m, err := s.model(ctx, ouID, handle)
	if err != nil {
		return nil, nil, err
	}
	if s.importGuard != nil {
		if err := s.importGuard.RequireEditable(ctx, ouID, m.UUID); err != nil {
			return nil, nil, err
		}
	}
	if err := checkPolicies("policies", cfg.Policies); err != nil {
		return nil, nil, err
	}
	if err := checkPolicies("faultPolicies", cfg.FaultPolicies); err != nil {
		return nil, nil, err
	}
	if gateways != nil {
		// A refused placement saves nothing.
		if len(*gateways) > 0 {
			if err := s.modelServedBy(ctx, ouID, m.Core); err != nil {
				return nil, nil, err
			}
		}
		current, err := s.statusRepo.PlacedGateways(ctx, ouID, m.UUID)
		if err != nil {
			return nil, nil, fmt.Errorf("failed to list placed gateways: %w", err)
		}
		chosen, err := s.deployments.checkGateways(ouID, *gateways, current)
		if err != nil {
			return nil, nil, err
		}
		if err := s.deployments.refuseBoundRemoval(ctx, ouID, m.UUID, current, chosen); err != nil {
			return nil, nil, err
		}
		// The placement fails as a whole when no chosen gateway has what the Model needs: refused here, before
		// the policies are saved. A gateway that lacks it while others have it is reported in the results.
		if err := s.deployments.prerequisitesOnAny(ctx, ouID, m.Endpoints(), m.ProviderIDs(), chosen); err != nil {
			return nil, nil, err
		}
	}
	if m.Gateway != nil {
		cfg.CreatedBy = m.Gateway.CreatedBy
	} else {
		cfg.CreatedBy = createdBy
	}
	if err := s.repo.SaveModelGateway(ctx, m, cfg); err != nil {
		return nil, nil, err
	}
	outcome := &PlacementOutcome{}
	if gateways != nil {
		if outcome.Results, err = s.deployments.PlaceModel(ctx, ouID, m.UUID, *gateways); err != nil {
			return nil, nil, err
		}
	} else if err := s.redeploy(ctx, gwmodels.KindModel, ouID, m.UUID, "the Model's gateway config changed"); err != nil {
		return nil, nil, err
	}
	view, err := s.GetModelGateway(ctx, ouID, handle)
	return view, outcome, err
}

// redeploy redeploys the artifact where it is placed. A redeploy whose render fails stays owed to the worker.
func (s *ModelGatewayService) redeploy(ctx context.Context, kind, ouID string, id uuid.UUID, reason string) error {
	err := s.core.MarkStale(ctx, kind, ouID, id, nil, reason)
	var failed *reconcile.RenderFailedError
	if errors.As(err, &failed) {
		return nil
	}
	return err
}

// GetEndpointGateway is the endpoint's gateway config, placement and base URLs. The built-in endpoint has no
// config: each gateway that serves Models provisions it.
func (s *ModelGatewayService) GetEndpointGateway(ctx context.Context, ouID, handle string) (*ModelEndpointGatewayView, error) {
	e, err := s.endpoint(ctx, ouID, handle)
	if err != nil {
		return nil, err
	}
	view := &ModelEndpointGatewayView{Endpoint: e, Gateways: []string{}, Deployments: []gwmodels.DeploymentSummary{}}
	// The built-in endpoint is placed once a gateway pushes it: on each gateway that did.
	if e.UUID != uuid.Nil {
		if view.Gateways, view.Deployments, err = s.placement(ctx, ouID, e.UUID); err != nil {
			return nil, err
		}
	}
	if view.BaseURLs, err = s.egressGateways(ctx, ouID); err != nil {
		return nil, err
	}
	for i, b := range view.BaseURLs {
		if id, err := uuid.Parse(b.GatewayID); err == nil {
			view.BaseURLs[i].Context = EndpointContextOn(ctx, s.statusRepo, e, id)
		}
	}
	view.ProviderHandles = map[string]string{}
	if e.Gateway != nil {
		var ids []uuid.UUID
		for _, t := range e.Gateway.Transformers {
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
		for id, p := range providers {
			view.ProviderHandles[id.String()] = p.Handle
		}
	}
	return view, nil
}

// egressGateways is each of the organization's egress-capable gateways with the base its routes are served at.
func (s *ModelGatewayService) egressGateways(ctx context.Context, ouID string) ([]ModelEndpointBaseURL, error) {
	gateways, err := s.gatewayRepo.GetByOrganizationID(ctx, ouID)
	if err != nil {
		return nil, fmt.Errorf("failed to list gateways: %w", err)
	}
	out := []ModelEndpointBaseURL{}
	for _, g := range gateways {
		if !g.IsEgressCapable() {
			continue
		}
		out = append(out, ModelEndpointBaseURL{GatewayID: g.UUID.String(), GatewayName: g.Name, URL: mcpProxyServingBase(g, nil)})
	}
	return out, nil
}

// EndpointGatewayInput is a PUT of an endpoint's gateway config. Transformers left unset are the seed set for an
// OpenAI-format endpoint and none for another.
type EndpointGatewayInput struct {
	SecurityEnabled *bool
	Transformers    []gwmodels.ModelEndpointTransformer
	TransformersSet bool
	Policies        []gwmodels.GatewayPolicy
}

// endpointGateway checks a PUT and returns the config it stores; transformer providers are named by id or handle and
// stored by id.
func (s *ModelGatewayService) endpointGateway(ctx context.Context, ouID string, e *gwmodels.ModelEndpoint, in EndpointGatewayInput) (gwmodels.ModelEndpointGateway, error) {
	cfg := gwmodels.ModelEndpointGateway{Security: gwmodels.ModelEndpointSecurity{Enabled: true}, Policies: in.Policies}
	if in.SecurityEnabled != nil {
		cfg.Security.Enabled = *in.SecurityEnabled
	}
	switch {
	case in.TransformersSet:
		cfg.Transformers = in.Transformers
	case e.Core.InboundFormat == gwmodels.ModelInboundOpenAI:
		cfg.Transformers = DefaultModelEndpointTransformers()
	}
	providers := gwrepo.NewLLMProviderRepo(s.repo.DB(), s.repo.Core())
	for i, t := range cfg.Transformers {
		if (t.ProviderID == nil) == (t.Template == nil) {
			return cfg, invalidModel("transformers[%d] must set exactly one of provider or template", i)
		}
		if t.Type == "" {
			return cfg, invalidModel("transformers[%d].type is required", i)
		}
		if t.Type != "none" && (t.Version == nil || !majorPattern.MatchString(*t.Version)) {
			return cfg, invalidModel("transformers[%d].version must be a major version such as v0", i)
		}
		if t.ProviderID != nil {
			p, err := lookupLLMProvider(ctx, providers, *t.ProviderID, ouID)
			if err != nil {
				return cfg, invalidModel("transformers[%d].provider: no LLM provider %q", i, *t.ProviderID)
			}
			id := p.UUID.String()
			cfg.Transformers[i].ProviderID = &id
		}
	}
	return cfg, checkPolicies("policies", cfg.Policies)
}

// SaveEndpointGateway saves the endpoint's gateway config and, when gateways is set, places it on exactly those
// gateways; otherwise it redeploys it where it is placed. A config that would stop the endpoint serving a Model that
// names it is refused.
func (s *ModelGatewayService) SaveEndpointGateway(
	ctx context.Context, ouID, handle, createdBy string, in EndpointGatewayInput, gateways *[]string,
) (*ModelEndpointGatewayView, *PlacementOutcome, error) {
	e, err := s.endpoint(ctx, ouID, handle)
	if err != nil {
		return nil, nil, err
	}
	if e.Reserved() {
		return nil, nil, gwerr.ErrModelEndpointReserved
	}
	if s.importGuard != nil {
		if err := s.importGuard.RequireEditable(ctx, ouID, e.UUID); err != nil {
			return nil, nil, err
		}
	}
	cfg, err := s.endpointGateway(ctx, ouID, e, in)
	if err != nil {
		return nil, nil, err
	}
	if e.Gateway != nil && e.Gateway.Security.Enabled && !cfg.Security.Enabled {
		// Agents bound through the endpoint call it with the key AMP issued them.
		uses, err := s.boundUses(ctx, ouID, func(b ModelBindingUse) bool { return b.Endpoint == e.Handle() })
		if err != nil {
			return nil, nil, err
		}
		if len(uses) > 0 {
			return nil, nil, &gwerr.BoundAgentsError{Err: gwerr.ErrModelEndpointInUse, Change: "turning off its API key check", Uses: uses, NoForce: true}
		}
	}
	if err := s.checkEndpointStillServes(ctx, ouID, e.Handle(), e.Core.InboundFormat, cfg.Transformers); err != nil {
		return nil, nil, err
	}
	if gateways != nil {
		current, err := s.statusRepo.PlacedGateways(ctx, ouID, e.UUID)
		if err != nil {
			return nil, nil, fmt.Errorf("failed to list placed gateways: %w", err)
		}
		chosen, err := s.deployments.checkGateways(ouID, *gateways, current)
		if err != nil {
			return nil, nil, err
		}
		// A gateway the endpoint leaves must not still run a Model served on it: refused here, before the new
		// config is saved, so a refused placement changes neither.
		if err := s.deployments.endpointFreeOnLeaving(ctx, ouID, e, current, chosen); err != nil {
			return nil, nil, err
		}
	}
	if e.Gateway != nil {
		cfg.CreatedBy = e.Gateway.CreatedBy
	} else {
		cfg.CreatedBy = createdBy
	}
	if err := s.repo.SaveEndpointGateway(ctx, e, cfg); err != nil {
		return nil, nil, err
	}
	if e, err = s.endpoint(ctx, ouID, handle); err != nil {
		return nil, nil, err
	}
	outcome := &PlacementOutcome{}
	if gateways != nil {
		if outcome.Results, err = s.deployments.PlaceModelEndpoint(ctx, ouID, e, *gateways); err != nil {
			return nil, nil, err
		}
	} else if err := s.redeploy(ctx, gwmodels.KindModelEndpoint, ouID, e.UUID, "the model endpoint's gateway config changed"); err != nil {
		return nil, nil, err
	}
	view, err := s.GetEndpointGateway(ctx, ouID, handle)
	return view, outcome, err
}

// endpointServes checks an endpoint of inbound format has a transformer for each target's provider whose format
// differs from it. The built-in endpoint serves the templates its seed transformers cover.
func endpointServes(handle, inbound string, transformers []gwmodels.ModelEndpointTransformer, targets []modkit.ModelTarget, providers map[uuid.UUID]gwmodels.ModelProviderRef) error {
	for _, t := range targets {
		id, err := uuid.Parse(t.ProviderID)
		if err != nil {
			continue
		}
		p, ok := providers[id]
		if !ok {
			continue
		}
		if handle == gwmodels.DefaultModelEndpointHandle {
			if !defaultEndpointTemplates[p.Template] {
				return invalidModel("endpoint openai has no transformer for provider %s (template %s)", p.Handle, p.Template)
			}
			continue
		}
		if p.Template == inbound {
			continue
		}
		covered := false
		for _, tr := range transformers {
			if (tr.ProviderID != nil && *tr.ProviderID == p.UUID.String()) || (tr.Template != nil && *tr.Template == p.Template) {
				covered = true
				break
			}
		}
		if !covered {
			return invalidModel("endpoint %s has no transformer for provider %s (template %s)", handle, p.Handle, p.Template)
		}
	}
	return nil
}

func endpointServeReason(err error) string {
	return strings.TrimPrefix(err.Error(), httpx.ErrInvalidInput.Error()+": ")
}

// modelServedBy checks every endpoint a Model names can serve its targets. An endpoint with no gateway config yet
// is checked when it gets one.
func (s *ModelGatewayService) modelServedBy(ctx context.Context, ouID string, m modkit.Model) error {
	ids := (&gwmodels.Model{Core: m}).ProviderIDs()
	providers, err := s.repo.Providers(ctx, ouID, ids)
	if err != nil {
		return err
	}
	endpoints := (&gwmodels.Model{Core: m}).Endpoints()
	for _, handle := range endpoints {
		e, err := s.repo.GetEndpointByHandle(ctx, ouID, handle)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		var transformers []gwmodels.ModelEndpointTransformer
		if e.Gateway != nil {
			transformers = e.Gateway.Transformers
		} else if !e.Reserved() {
			continue
		}
		if err := endpointServes(handle, e.Core.InboundFormat, transformers, m.Targets, providers); err != nil {
			return &gwerr.EndpointModelsError{
				Err: gwerr.ErrModelEndpointUnservable, Detail: "the Model's endpoints could not serve it:",
				Models: []gwerr.EndpointModel{{Model: m.Handle, Reason: endpointServeReason(err)}},
			}
		}
	}
	return nil
}

// checkEndpointStillServes re-checks every Model that names the endpoint against its next format and transformers.
func (s *ModelGatewayService) checkEndpointStillServes(ctx context.Context, ouID, handle, inbound string, transformers []gwmodels.ModelEndpointTransformer) error {
	all, err := s.repo.ListModels(ctx, ouID)
	if err != nil {
		return err
	}
	var broken []gwerr.EndpointModel
	for _, m := range all {
		if !slices.Contains(m.Endpoints(), handle) {
			continue
		}
		providers, err := s.repo.Providers(ctx, ouID, m.ProviderIDs())
		if err != nil {
			return err
		}
		if err := endpointServes(handle, inbound, transformers, m.Core.Targets, providers); err != nil {
			broken = append(broken, gwerr.EndpointModel{Model: m.Handle(), Reason: endpointServeReason(err)})
		}
	}
	if len(broken) > 0 {
		return &gwerr.EndpointModelsError{Err: gwerr.ErrModelEndpointUnservable, Detail: "the change would stop it serving", Models: broken}
	}
	return nil
}

// --- Core changes ---------------------------------------------------------------------------------------------------

// CheckModelUpdate is asked by the core before it saves a Model change: the endpoints the Model names must serve its
// targets, and every gateway it is placed on must still have what it needs.
func (s *ModelGatewayService) CheckModelUpdate(ctx context.Context, ouID string, before, after modkit.Model, force bool) error {
	if err := s.modelChangeBreaks(ctx, ouID, before, after, force); err != nil {
		return err
	}
	if err := s.modelServedBy(ctx, ouID, after); err != nil {
		return err
	}
	// A Model whose id isn't a UUID has no gateway deployments to check.
	if !isUUID(after.ID) {
		return nil
	}
	id := uuid.MustParse(after.ID)
	view := &gwmodels.Model{Core: after}
	return s.deployments.CheckModelOnGateways(ctx, ouID, id, view.Endpoints(), view.ProviderIDs())
}

// CheckModelEndpointUpdate is asked by the core before it saves an endpoint change: with its gateway config, it must
// still serve every Model that names it.
func (s *ModelGatewayService) CheckModelEndpointUpdate(ctx context.Context, ouID string, before, after modkit.ModelEndpoint, force bool) error {
	if err := s.endpointChangeBreaks(ctx, ouID, before, after, force); err != nil {
		return err
	}
	if before.InboundFormat == after.InboundFormat {
		return nil
	}
	e, err := s.endpoint(ctx, ouID, before.Handle)
	if err != nil || e.Gateway == nil {
		return err
	}
	return s.checkEndpointStillServes(ctx, ouID, after.Handle, after.InboundFormat, e.Gateway.Transformers)
}

// RedeployModel is the model.updated handler's work: it issues keys for newly routed targets and redeploys the Model
// wherever it is placed.
func (s *ModelGatewayService) RedeployModel(ctx context.Context, ouID, modelID string) error {
	id, err := uuid.Parse(modelID)
	if err != nil {
		return fmt.Errorf("invalid Model id %q: %w", modelID, err)
	}
	m, err := s.repo.GetModel(ctx, ouID, id)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if !m.HasGatewayConfig() {
		return nil
	}
	if s.targetKeys != nil {
		if err := s.targetKeys.Ensure(ctx, ouID, m); err != nil {
			return err
		}
	}
	if s.deployments == nil {
		return s.redeploy(ctx, gwmodels.KindModel, ouID, id, "the Model changed")
	}
	// A Models-only provider the Model now targets goes on its gateways before the Model is sent there; one it no
	// longer targets comes off where no other Model needs it, after.
	if err := s.deployments.SettleModelsOnlyProviders(ctx, ouID, m.ProviderIDs()); err != nil {
		return err
	}
	if err := s.redeploy(ctx, gwmodels.KindModel, ouID, id, "the Model changed"); err != nil {
		return err
	}
	return s.deployments.SettleAllModelsOnlyProviders(ctx, ouID)
}

// SettleModelsOnlyProvidersOf is the model.deleted handler's part for the deleted Model's Models-only providers:
// each comes off the gateways where no other Model needs it.
func (s *ModelGatewayService) SettleModelsOnlyProvidersOf(ctx context.Context, ouID string, m modkit.Model) error {
	if s.deployments == nil {
		return nil
	}
	ids := make([]uuid.UUID, 0, len(m.Targets))
	for _, t := range m.Targets {
		if id, err := uuid.Parse(t.ProviderID); err == nil {
			ids = append(ids, id)
		}
	}
	return s.deployments.SettleModelsOnlyProviders(ctx, ouID, ids)
}

// RedeployModelEndpoint is the model_endpoint.updated handler's work: it redeploys the endpoint wherever it is placed.
func (s *ModelGatewayService) RedeployModelEndpoint(ctx context.Context, ouID, endpointID string) error {
	id, err := uuid.Parse(endpointID)
	if err != nil {
		return fmt.Errorf("invalid model endpoint id %q: %w", endpointID, err)
	}
	return s.redeploy(ctx, gwmodels.KindModelEndpoint, ouID, id, "the model endpoint changed")
}

// RedeployModelsOf is the llm_provider.updated handler's part for Models: a provider's handle, exposure or security
// is rendered into the Models that target it, so they are redeployed where they are placed.
func (s *ModelGatewayService) RedeployModelsOf(ctx context.Context, ouID, providerID string) error {
	all, err := s.repo.ListModels(ctx, ouID)
	if err != nil {
		return err
	}
	for _, m := range all {
		if !m.HasGatewayConfig() || !slices.ContainsFunc(m.Core.Targets, func(t modkit.ModelTarget) bool { return t.ProviderID == providerID }) {
			continue
		}
		// A provider that now checks API keys needs the Model's key before the Model is sent with a reference to it.
		if s.targetKeys != nil {
			if err := s.targetKeys.Ensure(ctx, ouID, m); err != nil {
				return err
			}
		}
		if err := s.redeploy(ctx, gwmodels.KindModel, ouID, m.UUID, "an LLM provider it targets changed"); err != nil {
			return err
		}
	}
	return nil
}

// RecordModelTeardown is the Model and model endpoint finalize hook's work, in the core's delete transaction tx: it
// records the gateways to drop the artifact from and deletes its gateway config and artifact. One the gateway kept
// no config of has nothing to tear down.
func RecordModelTeardown(ctx context.Context, tx *gorm.DB, orgID, id, kind string) error {
	artifactID, err := uuid.Parse(id)
	if err != nil {
		return fmt.Errorf("invalid %s id %q: %w", kind, id, err)
	}
	db := tx.WithContext(ctx)
	var artifacts int64
	if err := db.Model(&gwmodels.Artifact{}).Where("id = ? AND org_id = ? AND kind = ?", artifactID, orgID, kind).
		Count(&artifacts).Error; err != nil {
		return fmt.Errorf("read the artifact of %s %s: %w", kind, id, err)
	}
	if artifacts == 0 {
		return nil
	}
	gateways, err := gwrepo.NewDeploymentRepo(db).DeleteEventGateways(ctx, orgID, artifactID)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	if err := db.Create(&gwmodels.ModelTeardown{
		ArtifactID: artifactID, OrgID: orgID, Kind: kind, Gateways: gateways, CreatedAt: now, UpdatedAt: now,
	}).Error; err != nil {
		return fmt.Errorf("record teardown of %s %s: %w", kind, id, err)
	}
	if err := db.Where("id = ? AND org_id = ?", artifactID, orgID).Delete(&gwmodels.Artifact{}).Error; err != nil {
		return fmt.Errorf("delete the artifact of %s %s: %w", kind, id, err)
	}
	return nil
}

// Teardown is the model.deleted and model_endpoint.deleted handlers' work: it sends the deleted artifact's delete
// event to the gateways its teardown names, then removes the teardown. It returns an error while that fails, so the
// event is retried.
func (s *ModelGatewayService) Teardown(ctx context.Context, id string) error {
	var td gwmodels.ModelTeardown
	err := s.tx(ctx, func(tx *gorm.DB) error { return tx.Where("artifact_id = ?", id).Take(&td).Error })
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	ref := gwmodels.ArtifactRef{OUID: td.OrgID, ArtifactUUID: td.ArtifactID, Kind: td.Kind}
	err = s.tx(ctx, func(tx *gorm.DB) error {
		events, err := s.core.DeleteEventsOn(ref, td.Gateways)
		if err != nil {
			return err
		}
		if err := events.Publish(ctx, tx); err != nil {
			return err
		}
		return tx.Delete(&gwmodels.ModelTeardown{}, "artifact_id = ?", td.ArtifactID).Error
	})
	if err != nil {
		msg := err.Error()
		if len(msg) > 2000 {
			msg = msg[:2000]
		}
		_ = s.tx(ctx, func(tx *gorm.DB) error {
			return tx.Model(&gwmodels.ModelTeardown{}).Where("artifact_id = ?", td.ArtifactID).
				Updates(map[string]any{"last_error": msg, "updated_at": time.Now().UTC()}).Error
		})
		return fmt.Errorf("tear down %s %s: %w", td.Kind, id, err)
	}
	return nil
}

// RevokeModelKeys revokes the provider keys a deleted Model was issued. An error is returned for the event to be
// retried: what was revoked stays revoked.
func (s *ModelGatewayService) RevokeModelKeys(ctx context.Context, ouID string, m modkit.Model) error {
	if s.targetKeys == nil {
		return nil
	}
	// A Model whose id isn't a UUID was issued no keys.
	if !isUUID(m.ID) {
		return nil
	}
	return s.targetKeys.Revoke(ctx, ouID, &gwmodels.Model{UUID: uuid.MustParse(m.ID), OrgID: ouID, Core: m}, nil)
}

// SetBindingLookup sets how the agent model configurations bound to Models are found.
func (s *ModelGatewayService) SetBindingLookup(fn func(ctx context.Context, ouID string) ([]ModelBindingUse, error)) {
	s.bindings = fn
}

// [agent-model-binding] Agents calling Models is held for the next cut: uncomment to restore.
// // ModelConsumer is an agent model configuration that binds a Model: who calls it, through which endpoint, with
// // which key.
// type ModelConsumer struct {
// 	AgentName         string
// 	ProjectName       string
// 	ConfigurationName string
// 	Endpoint          string
// 	APIKeyName        string
// }
//
// // ListModelConsumers lists the agent model configurations bound to a Model, one per configuration.
// func (s *ModelGatewayService) ListModelConsumers(ctx context.Context, ouID, handle string) ([]ModelConsumer, error) {
// 	m, err := s.model(ctx, ouID, handle)
// 	if err != nil {
// 		return nil, err
// 	}
// 	out := []ModelConsumer{}
// 	if s.bindings == nil {
// 		return out, nil
// 	}
// 	all, err := s.bindings(ctx, ouID)
// 	if err != nil {
// 		return nil, err
// 	}
// 	seen := map[string]bool{}
// 	for _, b := range all {
// 		key := b.Project + "/" + b.AgentID + "/" + b.Config
// 		if b.ModelID != m.UUID || seen[key] {
// 			continue
// 		}
// 		seen[key] = true
// 		out = append(out, ModelConsumer{AgentName: b.AgentID, ProjectName: b.Project, ConfigurationName: b.Config, Endpoint: b.Endpoint, APIKeyName: b.KeyName})
// 	}
// 	return out, nil
// }

// boundUses returns the agent bindings that match, as refusals list them.
func (s *ModelGatewayService) boundUses(ctx context.Context, ouID string, match func(ModelBindingUse) bool) ([]gwerr.BoundAgentUse, error) {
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

// modelChangeBreaks refuses, unless forced, a Model update that breaks bound agents: every agent bound to the Model
// when its modelName changes (they send the old name), and those bound through an endpoint the update drops.
func (s *ModelGatewayService) modelChangeBreaks(ctx context.Context, ouID string, before, after modkit.Model, force bool) error {
	if force {
		return nil
	}
	renamed := before.ModelName != after.ModelName
	uses, err := s.boundUses(ctx, ouID, func(b ModelBindingUse) bool {
		return b.ModelID.String() == before.ID && (renamed || !slices.Contains(after.Endpoints, b.Endpoint))
	})
	if err != nil || len(uses) == 0 {
		return err
	}
	change := "dropping an endpoint they call"
	if renamed {
		change = fmt.Sprintf("changing modelName from %s to %s", before.ModelName, after.ModelName)
	}
	return &gwerr.BoundAgentsError{Err: gwerr.ErrModelInUse, Change: change, Uses: uses}
}

// endpointChangeBreaks refuses, unless forced, an endpoint update that changes how bound agents call it: the
// context (their URL) or the inbound format (their requests).
func (s *ModelGatewayService) endpointChangeBreaks(ctx context.Context, ouID string, before, after modkit.ModelEndpoint, force bool) error {
	if force {
		return nil
	}
	var changes []string
	if before.Context != after.Context {
		changes = append(changes, fmt.Sprintf("changing the context from %s to %s", before.Context, after.Context))
	}
	if before.InboundFormat != after.InboundFormat {
		changes = append(changes, fmt.Sprintf("changing the inbound format from %s to %s", before.InboundFormat, after.InboundFormat))
	}
	if len(changes) == 0 {
		return nil
	}
	uses, err := s.boundUses(ctx, ouID, func(b ModelBindingUse) bool { return b.Endpoint == before.Handle })
	if err != nil || len(uses) == 0 {
		return err
	}
	return &gwerr.BoundAgentsError{Err: gwerr.ErrModelEndpointInUse, Change: strings.Join(changes, " and "), Uses: uses}
}

// EndpointContextOn is the context the gateway serves the endpoint at. A gateway that pushed the endpoint serves its
// own copy, whose context may differ from the row's: each gateway may give the built-in `openai` its own. Otherwise
// it is the endpoint's context.
func EndpointContextOn(ctx context.Context, deployments gwrepo.DeploymentRepository, e *gwmodels.ModelEndpoint, gatewayID uuid.UUID) string {
	fallback := e.Core.Context
	if fallback == "" {
		fallback = gwmodels.DefaultModelEndpointContext
	}
	if e.UUID == uuid.Nil {
		return fallback
	}
	rows, err := deployments.StatusRecordsFor(ctx, e.OrgID, []uuid.UUID{e.UUID})
	if err != nil {
		return fallback
	}
	for _, row := range rows {
		if row.GatewayUUID != gatewayID || row.DeploymentID == nil {
			continue
		}
		d, err := deployments.GetWithContent(row.DeploymentID.String(), e.UUID.String(), e.OrgID)
		if err != nil || d.Name != gwrepo.ImportedDeploymentName {
			return fallback
		}
		var pushed struct {
			Spec struct {
				Context string `json:"context"`
			} `json:"spec"`
		}
		if json.Unmarshal(d.Content, &pushed) == nil && pushed.Spec.Context != "" {
			return strings.TrimRight(pushed.Spec.Context, "/")
		}
		return fallback
	}
	return fallback
}

// isUUID reports whether s is a UUID.
func isUUID(s string) bool { return uuid.Validate(s) == nil }
