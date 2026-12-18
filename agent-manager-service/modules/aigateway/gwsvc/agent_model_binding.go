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

// [agent-model-binding] Agents calling Models is held for the next cut: uncomment to restore.
// import (
// 	"context"
// 	"crypto/sha256"
// 	"encoding/hex"
// 	"errors"
// 	"fmt"
// 	"regexp"
// 	"slices"
// 	"sort"
// 	"strings"
//
// 	"github.com/google/uuid"
// 	"gorm.io/gorm"
//
// 	"github.com/wso2/agent-manager/agent-manager-service/modkit"
// 	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
// 	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
// 	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
// 	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
// 	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
// )
//
// // ModelBinder is implemented by the agent configuration service: it gives agents Models once the Model services
// // are connected.
// type ModelBinder interface {
// 	SetModelBinding(models *gwrepo.ModelRepo, keys *ModelEndpointAPIKeyService, deployments *ModelDeploymentService)
// }
//
// // SetModelBinding connects the Model repository, key service and placement lookup that type `model`
// // configurations use.
// func (s *agentConfigurationService) SetModelBinding(models *gwrepo.ModelRepo, keys *ModelEndpointAPIKeyService, deployments *ModelDeploymentService) {
// 	s.models, s.modelKeys, s.modelDeployments = models, keys, deployments
// }
//
// // modelBindingHeader is how an agent sends its Model key: what OpenAI SDKs send.
// const modelBindingHeader = "Authorization"
//
// var keyNameUnsafe = regexp.MustCompile(`[^a-z0-9-]+`)
//
// // maxGatewayKeyName is the longest API key name a gateway accepts (3-63 characters, no repeated separators); a longer
// // one is dropped there without an ack, which would leave the agent with a key no gateway knows.
// const maxGatewayKeyName = 63
//
// var keyNameRepeats = regexp.MustCompile(`-{2,}`)
//
// // modelBindingKeyName names the Model key an agent configuration is issued in an environment:
// // agent-<agent>-<config>-<env>. A name over 63 characters is cut and ends in 8 hex characters of a hash of the full
// // name, so two long names that share a prefix still differ.
// func modelBindingKeyName(agentID, configName, envName string) string {
// 	full := keyNameUnsafe.ReplaceAllString(strings.ToLower("agent-"+agentID+"-"+configName+"-"+envName), "-")
// 	full = strings.Trim(keyNameRepeats.ReplaceAllString(full, "-"), "-")
// 	if len(full) <= maxGatewayKeyName {
// 		return full
// 	}
// 	sum := sha256.Sum256([]byte(full))
// 	suffix := hex.EncodeToString(sum[:4])
// 	return strings.TrimRight(full[:maxGatewayKeyName-len(suffix)-1], "-") + "-" + suffix
// }
//
// // modelBindingTarget is where an agent reaches a Model in one environment.
// type modelBindingTarget struct {
// 	model    *gwmodels.Model
// 	endpoint string
// 	gateway  *gwmodels.Gateway
// 	url      string
// }
//
// // resolveModelBinding finds the gateway of the environment the Model is deployed on, and the endpoint URL there.
// func (s *agentConfigurationService) resolveModelBinding(
// 	ctx context.Context, ouID string, envUUID uuid.UUID, envMapping gwmodels.EnvModelConfigRequest,
// ) (*modelBindingTarget, error) {
// 	endpoint := envMapping.EndpointID
// 	if endpoint == "" {
// 		endpoint = gwmodels.DefaultModelEndpointHandle
// 	}
// 	m, context, err := s.modelAndEndpoint(ctx, ouID, envMapping.ModelID, endpoint)
// 	if err != nil {
// 		return nil, err
// 	}
//
// 	deployments, err := s.modelDeployments.PlacedGateways(ctx, ouID, m.UUID)
// 	if err != nil {
// 		return nil, fmt.Errorf("failed to list the model's gateways: %w", err)
// 	}
// 	mappings, err := s.gatewayRepo.GetEnvironmentMappingsByEnvironmentID(envUUID.String())
// 	if err != nil {
// 		return nil, fmt.Errorf("failed to read the environment's gateways: %w", err)
// 	}
// 	inEnv := map[string]bool{}
// 	for _, mp := range mappings {
// 		inEnv[mp.GatewayUUID.String()] = true
// 	}
// 	sort.Strings(deployments)
// 	for _, g := range deployments {
// 		if !inEnv[g] {
// 			continue
// 		}
// 		gateway, err := s.gatewayRepo.GetByUUID(g)
// 		if err != nil || gateway == nil || !gateway.IsEgressCapable() {
// 			continue
// 		}
// 		return &modelBindingTarget{
// 			model: m, endpoint: endpoint, gateway: gateway,
// 			url: mcpProxyServingBase(gateway, nil) + context,
// 		}, nil
// 	}
// 	return nil, fmt.Errorf("%w: %s", gwerr.ErrModelNotDeployed, m.Handle())
// }
//
// // createModelConfig gives an agent a Model in each environment: the endpoint URL on the environment's gateway and
// // a Model key, returned once.
// func (s *agentConfigurationService) createModelConfig(ctx context.Context, ouID, projectName, agentID string,
// 	req gwmodels.CreateAgentModelConfigRequest,
// ) (*gwmodels.AgentModelConfigResponse, error) {
// 	if s.models == nil {
// 		return nil, fmt.Errorf("%w: model configurations", httpx.ErrNotImplemented)
// 	}
// 	if len(req.EnvMappings) == 0 {
// 		return nil, fmt.Errorf("%w: at least one environment mapping is required", httpx.ErrInvalidInput)
// 	}
// 	templates, err := s.buildEnvironmentVariables(req.Name, req.EnvironmentVariables)
// 	if err != nil {
// 		return nil, errors.Join(httpx.ErrInvalidInput, err)
// 	}
// 	envs, err := ListEnvironments(ctx, s.ocClient, ouID)
// 	if err != nil {
// 		return nil, fmt.Errorf("failed to list environments: %w", err)
// 	}
// 	envByName := map[string]uuid.UUID{}
// 	for _, e := range envs {
// 		if id, err := uuid.Parse(e.ID); err == nil {
// 			envByName[e.Name] = id
// 		}
// 	}
//
// 	// Resolve every environment before anything is written.
// 	type planned struct {
// 		env    string
// 		envID  uuid.UUID
// 		target *modelBindingTarget
// 	}
// 	var plan []planned
// 	names := make([]string, 0, len(req.EnvMappings))
// 	for name := range req.EnvMappings {
// 		names = append(names, name)
// 	}
// 	sort.Strings(names)
// 	for _, name := range names {
// 		envID, ok := envByName[name]
// 		if !ok {
// 			return nil, fmt.Errorf("%w: %s", gwerr.ErrEnvironmentNotFound, name)
// 		}
// 		target, err := s.resolveModelBinding(ctx, ouID, envID, req.EnvMappings[name])
// 		if err != nil {
// 			return nil, err
// 		}
// 		plan = append(plan, planned{env: name, envID: envID, target: target})
// 	}
//
// 	config := &gwmodels.AgentConfiguration{
// 		Name: req.Name, Description: req.Description, OUID: ouID, AgentID: agentID, ProjectName: projectName,
// 		TypeID: gwmodels.AgentConfigTypeIDModel,
// 	}
// 	if err := s.db.Transaction(func(tx *gorm.DB) error {
// 		return s.agentConfigRepo.Create(ctx, tx, config)
// 	}); err != nil {
// 		if errors.Is(err, gwerr.ErrAgentConfigAlreadyExists) {
// 			return nil, err
// 		}
// 		return nil, fmt.Errorf("failed to create configuration: %w", err)
// 	}
//
// 	type issued struct {
// 		endpoint string
// 		key      string
// 	}
// 	var keys []issued
// 	rollback := func() {
// 		for _, k := range keys {
// 			if err := s.modelKeys.RevokeAPIKey(context.WithoutCancel(ctx), ouID, k.endpoint, k.key); err != nil {
// 				s.logger.Warn("Failed to revoke a model key while rolling back", "error", err)
// 			}
// 		}
// 		s.compensatingDeleteConfig(ctx, config.UUID, ouID)
// 	}
//
// 	resp := &gwmodels.AgentModelConfigResponse{
// 		UUID: config.UUID.String(), Name: config.Name, Description: config.Description, AgentID: agentID,
// 		Type: gwmodels.AgentConfigTypeModel, ProjectName: projectName,
// 		EnvModelConfig: map[string]gwmodels.EnvModelConfigResponse{}, CreatedAt: config.CreatedAt, UpdatedAt: config.UpdatedAt,
// 	}
// 	for _, p := range plan {
// 		keyName := modelBindingKeyName(agentID, config.Name, p.env)
// 		// The key is on the endpoint the agent calls: clients authenticate at the endpoint.
// 		key, err := s.modelKeys.CreateAPIKey(ctx, ouID, p.target.endpoint, &gwmodels.CreateAPIKeyRequest{
// 			Name: keyName, DisplayName: keyName, Purpose: gwmodels.APIKeyPurposeConsoleManaged,
// 		})
// 		if err != nil {
// 			rollback()
// 			return nil, fmt.Errorf("failed to issue a model key for environment %s: %w", p.env, err)
// 		}
// 		keys = append(keys, issued{endpoint: p.target.endpoint, key: keyName})
//
// 		variables := make([]gwmodels.AgentEnvConfigVariable, 0, len(templates))
// 		for _, t := range templates {
// 			variables = append(variables, gwmodels.AgentEnvConfigVariable{
// 				ConfigUUID: config.UUID, EnvironmentUUID: p.envID, VariableName: t.Name, VariableKey: t.Key,
// 			})
// 		}
// 		binding := &gwmodels.AgentModelBinding{
// 			ConfigUUID: config.UUID, EnvironmentUUID: p.envID, OrgID: ouID, ModelUUID: p.target.model.UUID,
// 			EndpointHandle: p.target.endpoint, GatewayUUID: p.target.gateway.UUID, KeyName: keyName, CreatedAt: dbx.Now(),
// 		}
// 		if err := s.db.Transaction(func(tx *gorm.DB) error {
// 			if err := tx.Create(binding).Error; err != nil {
// 				return fmt.Errorf("failed to store the model binding for %s: %w", p.env, err)
// 			}
// 			return s.envVariableRepo.CreateBatch(ctx, tx, variables)
// 		}); err != nil {
// 			rollback()
// 			return nil, err
// 		}
// 		resp.EnvModelConfig[p.env] = modelBindingResponse(p.env, p.target.model, p.target.endpoint, p.target.url, &key.APIKey)
// 	}
// 	for _, t := range templates {
// 		resp.EnvironmentVariables = append(resp.EnvironmentVariables, gwmodels.EnvironmentVariableConfig{Key: t.Key, Name: t.Name})
// 	}
// 	return resp, nil
// }
//
// func modelBindingResponse(env string, m *gwmodels.Model, endpoint, url string, apiKey *string) gwmodels.EnvModelConfigResponse {
// 	id, handle, name, header, in := m.UUID.String(), m.Handle(), m.Core.ModelName, modelBindingHeader, "header"
// 	return gwmodels.EnvModelConfigResponse{
// 		EnvironmentName: env,
// 		LLMProxy: &gwmodels.LLMProxyInfo{
// 			URL: &url, APIKey: apiKey, AuthHeaderName: &header, AuthIn: &in,
// 			ProxyUUID: &id, ProviderName: &handle, ModelID: &id, ModelName: &name, EndpointName: &endpoint,
// 		},
// 	}
// }
//
// // buildModelConfigResponse reads a type `model` configuration back: its Model, URL and variables per environment.
// // The Model key is shown only when it is issued.
// func (s *agentConfigurationService) buildModelConfigResponse(ctx context.Context, config *gwmodels.AgentConfiguration) (*gwmodels.AgentModelConfigResponse, error) {
// 	var bindings []gwmodels.AgentModelBinding
// 	if err := s.db.WithContext(ctx).Where("config_id = ?", config.UUID).Find(&bindings).Error; err != nil {
// 		return nil, fmt.Errorf("failed to read model bindings: %w", err)
// 	}
// 	envs, err := ListEnvironments(ctx, s.ocClient, config.OUID)
// 	if err != nil {
// 		return nil, fmt.Errorf("failed to list environments: %w", err)
// 	}
// 	envName := map[string]string{}
// 	for _, e := range envs {
// 		envName[e.ID] = e.Name
// 	}
// 	resp := &gwmodels.AgentModelConfigResponse{
// 		UUID: config.UUID.String(), Name: config.Name, Description: config.Description, AgentID: config.AgentID,
// 		Type: gwmodels.AgentConfigTypeModel, ProjectName: config.ProjectName,
// 		EnvModelConfig: map[string]gwmodels.EnvModelConfigResponse{}, CreatedAt: config.CreatedAt, UpdatedAt: config.UpdatedAt,
// 	}
// 	for _, b := range bindings {
// 		m, err := s.models.GetModel(ctx, config.OUID, b.ModelUUID)
// 		if err != nil {
// 			return nil, fmt.Errorf("failed to get model: %w", err)
// 		}
// 		url := ""
// 		if gateway, err := s.gatewayRepo.GetByUUID(b.GatewayUUID.String()); err == nil && gateway != nil {
// 			context := gwmodels.DefaultModelEndpointContext
// 			if e, err := s.models.GetEndpointByHandle(ctx, config.OUID, b.EndpointHandle); err == nil {
// 				// Each gateway may serve the built-in endpoint at its own context.
// 				context = EndpointContextOn(ctx, gwrepo.NewDeploymentRepo(s.db), e, b.GatewayUUID)
// 			}
// 			url = mcpProxyServingBase(gateway, nil) + context
// 		}
// 		name := envName[b.EnvironmentUUID.String()]
// 		resp.EnvModelConfig[name] = modelBindingResponse(name, m, b.EndpointHandle, url, nil)
// 	}
// 	seen := map[string]bool{}
// 	for _, v := range config.EnvVariables {
// 		if !seen[v.VariableKey] {
// 			seen[v.VariableKey] = true
// 			resp.EnvironmentVariables = append(resp.EnvironmentVariables, gwmodels.EnvironmentVariableConfig{Key: v.VariableKey, Name: v.VariableName})
// 		}
// 	}
// 	return resp, nil
// }
//
// // deleteModelConfig revokes the configuration's Model keys and deletes it; its bindings and variables cascade.
// func (s *agentConfigurationService) deleteModelConfig(ctx context.Context, config *gwmodels.AgentConfiguration, ouID string) error {
// 	var bindings []gwmodels.AgentModelBinding
// 	if err := s.db.WithContext(ctx).Where("config_id = ?", config.UUID).Find(&bindings).Error; err != nil {
// 		return fmt.Errorf("failed to read model bindings: %w", err)
// 	}
// 	for _, b := range bindings {
// 		if s.modelKeys == nil {
// 			break
// 		}
// 		if err := s.modelKeys.RevokeAPIKey(ctx, ouID, b.EndpointHandle, b.KeyName); err != nil && !errors.Is(err, gwerr.ErrModelEndpointNotFound) {
// 			s.logger.Warn("Failed to revoke an agent's endpoint key", "config", config.UUID, "endpoint", b.EndpointHandle, "error", err)
// 		}
// 	}
// 	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
// 		return s.agentConfigRepo.Delete(ctx, tx, config.UUID, ouID)
// 	})
// }
//
// // ModelUsers returns the names of the agent configurations that give an agent the Model.
// func ModelUsers(db *gorm.DB) func(ctx context.Context, ouID string, modelID uuid.UUID) ([]string, error) {
// 	return func(ctx context.Context, ouID string, modelID uuid.UUID) ([]string, error) {
// 		return bindingConfigNames(ctx, db, "b.org_id = ? AND b.model_id = ?", ouID, modelID)
// 	}
// }
//
// // EndpointUsers returns the names of the agent configurations that call the model endpoint.
// func EndpointUsers(db *gorm.DB) func(ctx context.Context, ouID, endpoint string) ([]string, error) {
// 	return func(ctx context.Context, ouID, endpoint string) ([]string, error) {
// 		return bindingConfigNames(ctx, db, "b.org_id = ? AND b.endpoint_handle = ?", ouID, endpoint)
// 	}
// }
//
// func bindingConfigNames(ctx context.Context, db *gorm.DB, where string, args ...any) ([]string, error) {
// 	var names []string
// 	err := db.WithContext(ctx).Table("mod_ai_gateway_agent_model_config_model b").
// 		Joins("JOIN mod_ai_gateway_agent_model_configs c ON c.id = b.config_id").
// 		Where(where, args...).Distinct("c.name").Order("c.name").Pluck("c.name", &names).Error
// 	if err != nil {
// 		return nil, fmt.Errorf("failed to list agent model configurations: %w", err)
// 	}
// 	return names, nil
// }
//
// // ModelBindingUses returns every agent model binding of an organization, for the checks that refuse Model and
// // endpoint changes which would break them.
// func ModelBindingUses(db *gorm.DB, core modkit.CoreAPI) func(ctx context.Context, ouID string) ([]ModelBindingUse, error) {
// 	return func(ctx context.Context, ouID string) ([]ModelBindingUse, error) {
// 		return modelBindingUses(ctx, db, core, ouID, "b.org_id = ?", ouID)
// 	}
// }
//
// // modelBindingUses lists the bindings that match, naming each agent by name. The configuration table stores the
// // agent's id; loading the configurations runs the hook that resolves it to the agent's name.
// func modelBindingUses(ctx context.Context, db *gorm.DB, core modkit.CoreAPI, ouID, where string, args ...any) ([]ModelBindingUse, error) {
// 	var rows []struct {
// 		ConfigID       uuid.UUID
// 		ModelID        uuid.UUID
// 		EndpointHandle string
// 		KeyName        string
// 	}
// 	err := db.WithContext(ctx).Table("mod_ai_gateway_agent_model_config_model b").Where(where, args...).
// 		Select("b.config_id, b.model_id, b.endpoint_handle, b.key_name").Scan(&rows).Error
// 	if err != nil {
// 		return nil, fmt.Errorf("failed to list agent model bindings: %w", err)
// 	}
// 	if len(rows) == 0 {
// 		return nil, nil
// 	}
// 	ids := make([]uuid.UUID, 0, len(rows))
// 	for _, r := range rows {
// 		ids = append(ids, r.ConfigID)
// 	}
// 	var configs []gwmodels.AgentConfiguration
// 	if err := db.WithContext(ctx).Where("id IN ?", ids).Find(&configs).Error; err != nil {
// 		return nil, fmt.Errorf("failed to read agent model configurations: %w", err)
// 	}
// 	handles := map[string]string{}
// 	models, err := core.ListModels(ctx, ouID)
// 	if err != nil {
// 		return nil, fmt.Errorf("failed to list models: %w", err)
// 	}
// 	for _, m := range models {
// 		handles[m.ID] = m.Handle
// 	}
// 	byID := make(map[uuid.UUID]gwmodels.AgentConfiguration, len(configs))
// 	for _, c := range configs {
// 		byID[c.UUID] = c
// 	}
// 	out := make([]ModelBindingUse, 0, len(rows))
// 	for _, r := range rows {
// 		c := byID[r.ConfigID]
// 		out = append(out, ModelBindingUse{ModelID: r.ModelID, Model: handles[r.ModelID.String()], Endpoint: r.EndpointHandle, AgentID: c.AgentID, Project: c.ProjectName, Config: c.Name, KeyName: r.KeyName})
// 	}
// 	sort.Slice(out, func(i, j int) bool {
// 		if out[i].AgentID != out[j].AgentID {
// 			return out[i].AgentID < out[j].AgentID
// 		}
// 		return out[i].Config < out[j].Config
// 	})
// 	return out, nil
// }
//
// // ModelBindingsOnGateway returns the agent configurations that reach the Model on a gateway.
// func ModelBindingsOnGateway(db *gorm.DB, core modkit.CoreAPI) func(ctx context.Context, ouID string, modelID uuid.UUID, gatewayID string) ([]gwerr.BoundAgentUse, error) {
// 	return func(ctx context.Context, ouID string, modelID uuid.UUID, gatewayID string) ([]gwerr.BoundAgentUse, error) {
// 		uses, err := modelBindingUses(ctx, db, core, ouID, "b.org_id = ? AND b.model_id = ? AND b.gateway_id = ?", ouID, modelID, gatewayID)
// 		if err != nil {
// 			return nil, fmt.Errorf("failed to list the agents bound to the model: %w", err)
// 		}
// 		out := make([]gwerr.BoundAgentUse, 0, len(uses))
// 		for _, u := range uses {
// 			out = append(out, u.boundAgentUse())
// 		}
// 		return out, nil
// 	}
// }
//
// // updateModelConfig updates a type `model` configuration of an external agent. The name, description and variable
// // names change in place. Per environment, the binding can move to another Model on the same endpoint, which keeps
// // its key (an endpoint key works for every Model the endpoint serves), or to another endpoint, which issues a key on
// // the new endpoint, rebinds, and then revokes the old key; the new key is returned once. A binding can't become an LLM
// // provider binding, and environments the configuration doesn't bind yet are refused.
// func (s *agentConfigurationService) updateModelConfig(ctx context.Context, config *gwmodels.AgentConfiguration,
// 	ouID, projectName, agentName string, req gwmodels.UpdateAgentModelConfigRequest,
// ) (*gwmodels.AgentModelConfigResponse, error) {
// 	if s.models == nil {
// 		return nil, fmt.Errorf("%w: model configurations", httpx.ErrNotImplemented)
// 	}
// 	for envName, m := range req.EnvMappings {
// 		if m.ModelID == "" {
// 			return nil, fmt.Errorf("%w: environment %s: this configuration binds a Model; to bind an LLM provider, delete it and create a new configuration with spec.provider", httpx.ErrInvalidInput, envName)
// 		}
// 	}
//
// 	// Resolve every environment before anything is written.
// 	var bindings []gwmodels.AgentModelBinding
// 	if err := s.db.WithContext(ctx).Where("config_id = ?", config.UUID).Find(&bindings).Error; err != nil {
// 		return nil, fmt.Errorf("failed to read model bindings: %w", err)
// 	}
// 	byEnv := map[uuid.UUID]*gwmodels.AgentModelBinding{}
// 	for i := range bindings {
// 		byEnv[bindings[i].EnvironmentUUID] = &bindings[i]
// 	}
// 	envs, err := ListEnvironments(ctx, s.ocClient, ouID)
// 	if err != nil {
// 		return nil, fmt.Errorf("failed to list environments: %w", err)
// 	}
// 	envByName := map[string]uuid.UUID{}
// 	for _, e := range envs {
// 		if id, err := uuid.Parse(e.ID); err == nil {
// 			envByName[e.Name] = id
// 		}
// 	}
// 	type planned struct {
// 		env     string
// 		binding *gwmodels.AgentModelBinding
// 		target  *modelBindingTarget
// 	}
// 	var plan []planned
// 	names := make([]string, 0, len(req.EnvMappings))
// 	for name := range req.EnvMappings {
// 		names = append(names, name)
// 	}
// 	sort.Strings(names)
// 	for _, name := range names {
// 		envID, ok := envByName[name]
// 		if !ok {
// 			return nil, fmt.Errorf("%w: %s", gwerr.ErrEnvironmentNotFound, name)
// 		}
// 		binding := byEnv[envID]
// 		if binding == nil {
// 			return nil, fmt.Errorf("%w: this configuration doesn't bind a Model in environment %s", httpx.ErrInvalidInput, name)
// 		}
// 		target, err := s.resolveModelBinding(ctx, ouID, envID, req.EnvMappings[name])
// 		if err != nil {
// 			return nil, err
// 		}
// 		plan = append(plan, planned{env: name, binding: binding, target: target})
// 	}
//
// 	if err := s.updateNameAndVariables(ctx, config, req); err != nil {
// 		return nil, err
// 	}
//
// 	issuedKeys := map[string]string{} // environment → new key value, returned once
// 	for _, p := range plan {
// 		b, t := p.binding, p.target
// 		if t.endpoint == b.EndpointHandle {
// 			// Same endpoint: the key is the endpoint's, so it already calls the new Model on the new gateway.
// 			if err := s.db.WithContext(ctx).Model(&gwmodels.AgentModelBinding{}).
// 				Where("config_id = ? AND environment_id = ?", b.ConfigUUID, b.EnvironmentUUID).
// 				Updates(map[string]any{"model_id": t.model.UUID, "gateway_id": t.gateway.UUID}).Error; err != nil {
// 				return nil, fmt.Errorf("failed to update the model binding for %s: %w", p.env, err)
// 			}
// 			continue
// 		}
// 		// Another endpoint: issue its key first, rebind, then revoke the old key, so a failure leaves the old binding.
// 		key, err := s.modelKeys.CreateAPIKey(ctx, ouID, t.endpoint, &gwmodels.CreateAPIKeyRequest{
// 			Name: b.KeyName, DisplayName: b.KeyName, Purpose: gwmodels.APIKeyPurposeConsoleManaged,
// 		})
// 		if err != nil {
// 			return nil, fmt.Errorf("failed to issue a model key for environment %s: %w", p.env, err)
// 		}
// 		if err := s.db.WithContext(ctx).Model(&gwmodels.AgentModelBinding{}).
// 			Where("config_id = ? AND environment_id = ?", b.ConfigUUID, b.EnvironmentUUID).
// 			Updates(map[string]any{"model_id": t.model.UUID, "endpoint_handle": t.endpoint, "gateway_id": t.gateway.UUID}).Error; err != nil {
// 			if rerr := s.modelKeys.RevokeAPIKey(context.WithoutCancel(ctx), ouID, t.endpoint, b.KeyName); rerr != nil {
// 				s.logger.Warn("Failed to revoke a model key while rolling back", "error", rerr)
// 			}
// 			return nil, fmt.Errorf("failed to update the model binding for %s: %w", p.env, err)
// 		}
// 		if err := s.modelKeys.RevokeAPIKey(ctx, ouID, b.EndpointHandle, b.KeyName); err != nil && !errors.Is(err, gwerr.ErrModelEndpointNotFound) {
// 			s.logger.Warn("Failed to revoke the agent's previous endpoint key", "config", config.UUID, "endpoint", b.EndpointHandle, "error", err)
// 		}
// 		issuedKeys[p.env] = key.APIKey
// 	}
//
// 	s.recordConfigUpdate(ctx, config.UUID, ouID, projectName, agentName, config, req)
// 	resp, err := s.Get(ctx, config.UUID, ouID, projectName, agentName)
// 	if err != nil {
// 		return nil, err
// 	}
// 	for env, value := range issuedKeys {
// 		if e, ok := resp.EnvModelConfig[env]; ok && e.LLMProxy != nil {
// 			v := value
// 			e.LLMProxy.APIKey = &v
// 			resp.EnvModelConfig[env] = e
// 		}
// 	}
// 	return resp, nil
// }
//
// // modelBindingForKeys resolves the binding a key route of an agent configuration acts on, when the configuration
// // binds a Model: its key is a Model key, not one on an LLM proxy. ok is false for any other configuration type.
// func (s *agentConfigurationService) modelBindingForKeys(ctx context.Context, ouID, projectName, agentName string,
// 	configUUID uuid.UUID, envName string,
// ) (*gwmodels.AgentModelBinding, bool, error) {
// 	config, envUUID, err := s.resolveConfigAndEnvUUID(ctx, ouID, projectName, agentName, configUUID, envName)
// 	if err != nil {
// 		return nil, false, err
// 	}
// 	if config.Type != gwmodels.AgentConfigTypeModel {
// 		return nil, false, nil
// 	}
// 	if s.modelKeys == nil {
// 		return nil, true, fmt.Errorf("%w: model configurations", httpx.ErrNotImplemented)
// 	}
// 	var b gwmodels.AgentModelBinding
// 	err = s.db.WithContext(ctx).Where("config_id = ? AND environment_id = ?", config.UUID, envUUID).First(&b).Error
// 	if errors.Is(err, gorm.ErrRecordNotFound) {
// 		return nil, true, gwerr.ErrAgentConfigNotFound
// 	}
// 	if err != nil {
// 		return nil, true, fmt.Errorf("failed to read the model binding: %w", err)
// 	}
// 	return &b, true, nil
// }
//
// // listModelBindingKeys lists the endpoint key the binding was issued.
// func (s *agentConfigurationService) listModelBindingKeys(ctx context.Context, ouID string, b *gwmodels.AgentModelBinding) (*gwmodels.ListAPIKeysResponse, error) {
// 	all, err := s.modelKeys.ListAPIKeys(ctx, ouID, b.EndpointHandle)
// 	if err != nil {
// 		return nil, err
// 	}
// 	keys := []gwmodels.APIKeyInfo{}
// 	for _, k := range all.Keys {
// 		if k.Name == b.KeyName {
// 			keys = append(keys, k)
// 		}
// 	}
// 	return &gwmodels.ListAPIKeysResponse{Keys: keys}, nil
// }
//
// // reissueModelBindingKey issues the binding's Model key again, under its name: a binding has one key per
// // environment, so a create replaces the current value (or restores a revoked key) instead of adding a second key.
// func (s *agentConfigurationService) reissueModelBindingKey(ctx context.Context, ouID string, b *gwmodels.AgentModelBinding,
// 	req *gwmodels.CreateAPIKeyRequest,
// ) (*gwmodels.CreateAPIKeyResponse, error) {
// 	if req != nil && req.Name != "" && req.Name != b.KeyName {
// 		return nil, fmt.Errorf("%w: a Model configuration has one key per environment, named %s", httpx.ErrInvalidInput, b.KeyName)
// 	}
// 	issue := &gwmodels.CreateAPIKeyRequest{Name: b.KeyName, DisplayName: b.KeyName, Purpose: gwmodels.APIKeyPurposeConsoleManaged}
// 	if req != nil {
// 		issue.ExpiresAt = req.ExpiresAt
// 	}
// 	return s.modelKeys.CreateAPIKey(ctx, ouID, b.EndpointHandle, issue)
// }
//
// // modelAndEndpoint resolves a Model by handle and the endpoint a binding calls (openai when empty), refusing an
// // unknown Model, an endpoint the Model is not served on, and an endpoint that checks no API keys. It returns the
// // Model and the endpoint's context.
// func (s *agentConfigurationService) modelAndEndpoint(ctx context.Context, ouID, modelRef, endpoint string) (*gwmodels.Model, string, error) {
// 	m, err := s.models.GetModelByHandle(ctx, ouID, modelRef)
// 	if errors.Is(err, gorm.ErrRecordNotFound) {
// 		return nil, "", fmt.Errorf("%w: %s", gwerr.ErrModelNotFound, modelRef)
// 	}
// 	if err != nil {
// 		return nil, "", fmt.Errorf("failed to get model: %w", err)
// 	}
// 	if endpoint == "" {
// 		endpoint = gwmodels.DefaultModelEndpointHandle
// 	}
// 	if !slices.Contains(m.Core.Endpoints, endpoint) {
// 		return nil, "", fmt.Errorf("%w: model %s is not served on endpoint %s", httpx.ErrInvalidInput, m.Handle(), endpoint)
// 	}
// 	e, err := s.models.GetEndpointByHandle(ctx, ouID, endpoint)
// 	if err != nil {
// 		return nil, "", fmt.Errorf("failed to get endpoint %s: %w", endpoint, err)
// 	}
// 	// Each gateway provisions the built-in endpoint and pushes it, which imports it: AMP then issues the agent's key on
// 	// it. Until a gateway has pushed it, AMP holds no artifact to issue the key on.
// 	if e.Reserved() && !e.HasGatewayConfig() {
// 		return nil, "", fmt.Errorf("%w: endpoint %s is not on a gateway yet; connect a gateway that serves Models first",
// 			httpx.ErrInvalidInput, endpoint)
// 	}
// 	if e.Gateway == nil || !e.Gateway.Security.Enabled {
// 		return nil, "", fmt.Errorf("%w: endpoint %s does not check API keys, so it can't carry a Model key", httpx.ErrInvalidInput, endpoint)
// 	}
// 	return m, e.Core.Context, nil
// }
