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

// Package gwconv converts between the AI Gateway's API types (pkg/apiv1) and
// its models.
package gwconv

import (
	"fmt"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwutil"

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
)

// Helper function to convert *string to string
func ptrToString(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// Helper function to convert string to *string
func stringToPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// GetOrDefault returns the value of a pointer or a default value
func GetOrDefault(ptr *string, defaultVal string) string {
	if ptr == nil {
		return defaultVal
	}
	return *ptr
}

// GetOrDefaultProxyConfig returns the value of a proxy config pointer or empty config
func GetOrDefaultProxyConfig(cfg *apiv1.LLMProxyConfig) apiv1.LLMProxyConfig {
	if cfg == nil {
		return apiv1.LLMProxyConfig{}
	}
	return *cfg
}

// ---- LLM Provider Template Conversions ----

// ConvertSpecToModelExtractionIdentifier converts spec to model ExtractionIdentifier
func ConvertSpecToModelExtractionIdentifier(ei *apiv1.ExtractionIdentifier) *gwmodels.ExtractionIdentifier {
	if ei == nil {
		return nil
	}
	return &gwmodels.ExtractionIdentifier{
		Location:   ei.Location,
		Identifier: ei.Identifier,
	}
}

// ConvertModelToSpecExtractionIdentifier converts model to spec ExtractionIdentifier
func ConvertModelToSpecExtractionIdentifier(ei *gwmodels.ExtractionIdentifier) *apiv1.ExtractionIdentifier {
	if ei == nil {
		return nil
	}
	return &apiv1.ExtractionIdentifier{
		Location:   ei.Location,
		Identifier: ei.Identifier,
	}
}

// ConvertSpecToModelLLMProviderTemplateMetadata converts spec to model LLMProviderTemplateMetadata
func ConvertSpecToModelLLMProviderTemplateMetadata(meta *apiv1.LLMProviderTemplateMetadata) *gwmodels.LLMProviderTemplateMetadata {
	if meta == nil {
		return nil
	}
	metadata := &gwmodels.LLMProviderTemplateMetadata{
		EndpointURL:    ptrToString(meta.EndpointUrl),
		LogoURL:        ptrToString(meta.LogoUrl),
		OpenapiSpecURL: ptrToString(meta.OpenapiSpecUrl),
	}
	if meta.Auth != nil {
		metadata.Auth = &gwmodels.LLMProviderTemplateAuth{
			Type:        ptrToString(meta.Auth.Type),
			Header:      ptrToString(meta.Auth.Header),
			ValuePrefix: ptrToString(meta.Auth.ValuePrefix),
		}
	}
	return metadata
}

// ConvertModelToSpecLLMProviderTemplateMetadata converts model to spec LLMProviderTemplateMetadata
func ConvertModelToSpecLLMProviderTemplateMetadata(meta *gwmodels.LLMProviderTemplateMetadata) *apiv1.LLMProviderTemplateMetadata {
	if meta == nil {
		return nil
	}
	metadata := &apiv1.LLMProviderTemplateMetadata{
		EndpointUrl:    stringToPtr(meta.EndpointURL),
		LogoUrl:        stringToPtr(meta.LogoURL),
		OpenapiSpecUrl: stringToPtr(meta.OpenapiSpecURL),
	}
	if meta.Auth != nil {
		metadata.Auth = &apiv1.LLMProviderTemplateAuth{
			Type:        stringToPtr(meta.Auth.Type),
			Header:      stringToPtr(meta.Auth.Header),
			ValuePrefix: stringToPtr(meta.Auth.ValuePrefix),
		}
	}
	return metadata
}

// ---- LLM Provider Conversions ----

// ConvertSpecToModelLLMProvider converts apiv1.CreateLLMProviderRequest to gwmodels.LLMProvider
func ConvertSpecToModelLLMProvider(req *apiv1.CreateLLMProviderRequest, orgName string) *gwmodels.LLMProvider {
	provider := &gwmodels.LLMProvider{
		UUID:           uuid.New(),
		TemplateHandle: req.Template,
		Description:    ptrToString(req.Description),
		OpenAPISpec:    ptrToString(req.Openapi),
		Configuration:  ConvertSpecToModelLLMProviderConfigFromRequest(req),
	}

	// Convert model providers if present
	if len(req.ModelProviders) > 0 {
		provider.ModelProviders = make([]gwmodels.LLMModelProvider, len(req.ModelProviders))
		for i, mp := range req.ModelProviders {
			provider.ModelProviders[i] = ConvertSpecToModelLLMModelProvider(mp)
		}
	}

	return provider
}

// ConvertModelToSpecLLMProviderResponse converts gwmodels.LLMProvider to apiv1.LLMProviderResponse
func ConvertModelToSpecLLMProviderResponse(model *gwmodels.LLMProvider) apiv1.LLMProviderResponse {
	var upstream apiv1.UpstreamConfig
	if model.Configuration.Upstream != nil {
		upstream = ConvertModelToSpecUpstreamConfig(*model.Configuration.Upstream)
	}

	resp := &apiv1.LLMProviderResponse{
		Uuid:        model.UUID.String(),
		Id:          model.Artifact.Handle,
		Name:        model.Artifact.Name,
		Description: stringToPtr(model.Description),
		CreatedBy:   stringToPtr(model.CreatedBy),
		Version:     model.Artifact.Version,
		Context:     ptrToString(model.Configuration.Context),
		Template:    model.TemplateHandle,
		Upstream:    upstream,
		Resilience:  ConvertModelToSpecResilience(model.Configuration.Resilience),
		Openapi:     stringToPtr(model.OpenAPISpec),
		Status:      model.Status,
	}

	// Convert optional fields from configuration
	if model.Configuration.AccessControl != nil {
		ac := ConvertModelToSpecLLMAccessControl(*model.Configuration.AccessControl)
		resp.AccessControl = &ac
	}
	if len(model.Configuration.Policies) > 0 {
		resp.Policies = make([]apiv1.LLMPolicy, len(model.Configuration.Policies))
		for i, p := range model.Configuration.Policies {
			resp.Policies[i] = ConvertModelToSpecLLMPolicy(p)
		}
	}
	if model.Configuration.RateLimiting != nil {
		rl := ConvertModelToSpecLLMRateLimitingConfig(*model.Configuration.RateLimiting)
		resp.RateLimiting = &rl
	}
	if model.Configuration.Security != nil {
		sec := ConvertModelToSpecSecurityConfig(*model.Configuration.Security)
		resp.Security = &sec
	}

	// Set catalog status
	resp.InCatalog = &model.InCatalog

	// Convert model providers
	if len(model.ModelProviders) > 0 {
		resp.ModelProviders = make([]apiv1.LLMModelProvider, len(model.ModelProviders))
		for i, mp := range model.ModelProviders {
			resp.ModelProviders[i] = ConvertModelToSpecLLMModelProvider(mp)
		}
	}
	return *resp
}

// ConvertSpecToModelLLMProviderConfigFromRequest converts spec request to model configuration
// This is used for the new flat structure where all fields are at the top level
func ConvertSpecToModelLLMProviderConfigFromRequest(req *apiv1.CreateLLMProviderRequest) gwmodels.LLMProviderConfig {
	upstream := ConvertSpecToModelUpstreamConfig(req.Upstream)

	modelConfig := gwmodels.LLMProviderConfig{
		Name:       req.Name,
		Handle:     req.Id,
		Version:    req.Version,
		Context:    &req.Context,
		VHost:      nil,
		Template:   req.Template,
		Upstream:   &upstream,
		Resilience: ConvertSpecToModelResilience(req.Resilience),
	}

	if req.AccessControl != nil {
		ac := ConvertSpecToModelLLMAccessControl(*req.AccessControl)
		modelConfig.AccessControl = &ac
	}
	if req.RateLimiting != nil {
		rl := ConvertSpecToModelLLMRateLimitingConfig(*req.RateLimiting)
		modelConfig.RateLimiting = &rl
	}
	if len(req.Policies) > 0 {
		modelConfig.Policies = make([]gwmodels.LLMPolicy, len(req.Policies))
		for i, p := range req.Policies {
			modelConfig.Policies[i] = ConvertSpecToModelLLMPolicy(p)
		}
	}
	if req.Security != nil {
		sec := ConvertSpecToModelSecurityConfig(*req.Security)
		modelConfig.Security = &sec
	}

	return modelConfig
}

// ---- LLM Proxy Conversions ----

// ConvertSpecToModelLLMProxy converts apiv1.CreateLLMProxyRequest to gwmodels.LLMProxy
func ConvertSpecToModelLLMProxy(req *apiv1.CreateLLMProxyRequest, projectID string) (*gwmodels.LLMProxy, error) {
	projectUUID, err := uuid.Parse(projectID)
	if err != nil {
		return nil, fmt.Errorf("invalid project UUID: %w", err)
	}

	providerUUID, err := uuid.Parse(req.ProviderUuid)
	if err != nil {
		return nil, fmt.Errorf("invalid provider UUID: %w", err)
	}

	proxy := &gwmodels.LLMProxy{
		UUID:          uuid.New(),
		ProjectUUID:   projectUUID,
		ProviderUUID:  providerUUID,
		Description:   ptrToString(req.Description),
		OpenAPISpec:   ptrToString(req.Openapi),
		Configuration: ConvertSpecToModelLLMProxyConfig(req.Configuration),
	}

	return proxy, nil
}

// ConvertModelToSpecLLMProxyResponse converts gwmodels.LLMProxy to apiv1.LLMProxyResponse
func ConvertModelToSpecLLMProxyResponse(model *gwmodels.LLMProxy) apiv1.LLMProxyResponse {
	resp := &apiv1.LLMProxyResponse{
		Uuid:          model.UUID.String(),
		ProjectId:     model.ProjectUUID.String(),
		ProviderUuid:  model.ProviderUUID.String(),
		Status:        model.Status,
		Description:   stringToPtr(model.Description),
		CreatedBy:     stringToPtr(model.CreatedBy),
		Openapi:       stringToPtr(model.OpenAPISpec),
		Configuration: ConvertModelToSpecLLMProxyConfig(model.Configuration),
	}

	return *resp
}

// ConvertSpecToModelLLMProxyConfig converts spec proxy config to model proxy config
func ConvertSpecToModelLLMProxyConfig(config apiv1.LLMProxyConfig) gwmodels.LLMProxyConfig {
	modelConfig := gwmodels.LLMProxyConfig{
		Name:       ptrToString(config.Name),
		Version:    ptrToString(config.Version),
		Context:    config.Context,
		Vhost:      config.Vhost,
		Provider:   ptrToString(config.Provider),
		Resilience: ConvertSpecToModelResilience(config.Resilience),
	}

	// Note: UpstreamAuth is not part of the OpenAPI spec and is handled separately
	// in the preserveUpstreamAuthCredential function during updates

	if len(config.Policies) > 0 {
		modelConfig.Policies = make([]gwmodels.LLMPolicy, len(config.Policies))
		for i, p := range config.Policies {
			modelConfig.Policies[i] = ConvertSpecToModelLLMPolicy(p)
		}
	}
	if config.Security != nil {
		sec := ConvertSpecToModelSecurityConfig(*config.Security)
		modelConfig.Security = &sec
	}

	return modelConfig
}

// ConvertModelToSpecLLMProxyConfig converts model proxy config to spec proxy config
func ConvertModelToSpecLLMProxyConfig(config gwmodels.LLMProxyConfig) apiv1.LLMProxyConfig {
	specConfig := apiv1.LLMProxyConfig{
		Name:       stringToPtr(config.Name),
		Version:    stringToPtr(config.Version),
		Context:    config.Context,
		Vhost:      config.Vhost,
		Provider:   stringToPtr(config.Provider),
		Resilience: ConvertModelToSpecResilience(config.Resilience),
	}

	// Note: UpstreamAuth is intentionally not included in the spec response for security.
	// Credentials should not be exposed via API responses.

	if len(config.Policies) > 0 {
		specConfig.Policies = make([]apiv1.LLMPolicy, len(config.Policies))
		for i, p := range config.Policies {
			specConfig.Policies[i] = ConvertModelToSpecLLMPolicy(p)
		}
	}
	if config.Security != nil {
		sec := ConvertModelToSpecSecurityConfig(*config.Security)
		specConfig.Security = &sec
	}

	return specConfig
}

// ---- Nested Type Conversions ----

// ConvertSpecToModelLLMModelProvider converts spec to model LLMModelProvider
func ConvertSpecToModelLLMModelProvider(specProvider apiv1.LLMModelProvider) gwmodels.LLMModelProvider {
	provider := gwmodels.LLMModelProvider{
		ID:   specProvider.Id,
		Name: ptrToString(specProvider.Name),
	}

	if len(specProvider.Models) > 0 {
		provider.Models = make([]gwmodels.LLMModel, len(specProvider.Models))
		for i, m := range specProvider.Models {
			provider.Models[i] = gwmodels.LLMModel{
				ID:          m.Id,
				Name:        ptrToString(m.Name),
				Description: ptrToString(m.Description),
			}
		}
	}

	return provider
}

// ConvertModelToSpecLLMModelProvider converts model to spec LLMModelProvider
func ConvertModelToSpecLLMModelProvider(model gwmodels.LLMModelProvider) apiv1.LLMModelProvider {
	provider := apiv1.LLMModelProvider{
		Id:   model.ID,
		Name: stringToPtr(model.Name),
	}

	if len(model.Models) > 0 {
		provider.Models = make([]apiv1.LLMModel, len(model.Models))
		for i, m := range model.Models {
			provider.Models[i] = apiv1.LLMModel{
				Id:          m.ID,
				Name:        stringToPtr(m.Name),
				Description: stringToPtr(m.Description),
			}
		}
	}

	return provider
}

// ConvertSpecToModelResilience converts spec Resilience to model Resilience.
func ConvertSpecToModelResilience(r *apiv1.Resilience) *gwmodels.Resilience {
	if r == nil {
		return nil
	}
	return &gwmodels.Resilience{
		Timeout:     r.Timeout,
		IdleTimeout: r.IdleTimeout,
	}
}

// ConvertModelToSpecResilience converts model Resilience to spec Resilience.
func ConvertModelToSpecResilience(r *gwmodels.Resilience) *apiv1.Resilience {
	if r == nil {
		return nil
	}
	return &apiv1.Resilience{
		Timeout:     r.Timeout,
		IdleTimeout: r.IdleTimeout,
	}
}

// ConvertSpecToModelUpstreamConfig converts spec to model UpstreamConfig
// redactedMarker is the placeholder returned in API responses to mask credential values.
// When received back in an update request it must be treated as "no change" rather than
// stored as the literal secret value.
const redactedMarker = "***REDACTED***"

// nonRedactedPtr returns the pointer only when the value is not the redaction marker.
// Returns nil (no-op) when the value is the marker or the pointer itself is nil.
func nonRedactedPtr(v *string) *string {
	if v == nil || *v == redactedMarker {
		return nil
	}
	return v
}

func ConvertSpecToModelUpstreamConfig(config apiv1.UpstreamConfig) gwmodels.UpstreamConfig {
	modelConfig := gwmodels.UpstreamConfig{}

	if config.Main != nil {
		main := gwmodels.UpstreamEndpoint{
			URL: config.Main.GetUrl(),
			Ref: ptrToString(config.Main.Ref),
		}
		if config.Main.Auth != nil {
			main.Auth = &gwmodels.UpstreamAuth{
				Type:   &config.Main.Auth.Type,
				Value:  nonRedactedPtr(config.Main.Auth.Value),
				Header: config.Main.Auth.Header,
			}
		}
		modelConfig.Main = &main
	}

	if config.Sandbox != nil {
		sandbox := gwmodels.UpstreamEndpoint{
			URL: config.Sandbox.GetUrl(),
			Ref: ptrToString(config.Sandbox.Ref),
		}
		if config.Sandbox.Auth != nil {
			sandbox.Auth = &gwmodels.UpstreamAuth{
				Type:   &config.Sandbox.Auth.Type,
				Value:  nonRedactedPtr(config.Sandbox.Auth.Value),
				Header: config.Sandbox.Auth.Header,
			}
		}
		modelConfig.Sandbox = &sandbox
	}

	return modelConfig
}

// ConvertModelToSpecUpstreamConfig converts model to spec UpstreamConfig
func ConvertModelToSpecUpstreamConfig(config gwmodels.UpstreamConfig) apiv1.UpstreamConfig {
	specConfig := apiv1.UpstreamConfig{}

	if config.Main != nil {
		main := apiv1.UpstreamEndpoint{
			Url: &config.Main.URL,
			Ref: stringToPtr(config.Main.Ref),
		}
		if config.Main.Auth != nil {
			main.Auth = maskedSpecUpstreamAuth(config.Main.Auth)
		}
		specConfig.Main = &main
	}

	if config.Sandbox != nil {
		sandbox := apiv1.UpstreamEndpoint{
			Url: &config.Sandbox.URL,
			Ref: stringToPtr(config.Sandbox.Ref),
		}
		if config.Sandbox.Auth != nil {
			sandbox.Auth = maskedSpecUpstreamAuth(config.Sandbox.Auth)
		}
		specConfig.Sandbox = &sandbox
	}

	return specConfig
}

// maskedSpecUpstreamAuth converts an upstream auth block for a response, replacing
// the credential with a fixed mask. Both endpoints share it: the sandbox branch used
// to read its header from config.Main.Auth, which panics for a provider that has a
// sandbox credential and no main one.
func maskedSpecUpstreamAuth(auth *gwmodels.UpstreamAuth) *apiv1.UpstreamAuth {
	masked := redactedMarker
	return &apiv1.UpstreamAuth{
		Type:   gwutil.StrPointerAsStr(auth.Type, ""),
		Header: auth.Header,
		Value:  &masked,
	}
}

// ConvertSpecToModelLLMAccessControl converts spec to model LLMAccessControl
func ConvertSpecToModelLLMAccessControl(ac apiv1.LLMAccessControl) gwmodels.LLMAccessControl {
	modelAC := gwmodels.LLMAccessControl{
		Mode: ac.Mode,
	}

	if len(ac.Exceptions) > 0 {
		modelAC.Exceptions = make([]gwmodels.RouteException, len(ac.Exceptions))
		for i, e := range ac.Exceptions {
			modelAC.Exceptions[i] = gwmodels.RouteException{
				Path:    e.Path,
				Methods: e.Methods,
			}
		}
	}

	return modelAC
}

// ConvertModelToSpecLLMAccessControl converts model to spec LLMAccessControl
func ConvertModelToSpecLLMAccessControl(ac gwmodels.LLMAccessControl) apiv1.LLMAccessControl {
	specAC := apiv1.LLMAccessControl{
		Mode: ac.Mode,
	}

	if len(ac.Exceptions) > 0 {
		specAC.Exceptions = make([]apiv1.RouteException, len(ac.Exceptions))
		for i, e := range ac.Exceptions {
			specAC.Exceptions[i] = apiv1.RouteException{
				Path:    e.Path,
				Methods: e.Methods,
			}
		}
	}

	return specAC
}

// ConvertSpecToModelLLMRateLimitingConfig converts spec to model LLMRateLimitingConfig
func ConvertSpecToModelLLMRateLimitingConfig(rl apiv1.LLMRateLimitingConfig) gwmodels.LLMRateLimitingConfig {
	modelRL := gwmodels.LLMRateLimitingConfig{}

	if rl.ProviderLevel != nil {
		providerLevel := ConvertSpecToModelRateLimitingScopeConfig(*rl.ProviderLevel)
		modelRL.ProviderLevel = &providerLevel
	}
	if rl.ConsumerLevel != nil {
		consumerLevel := ConvertSpecToModelRateLimitingScopeConfig(*rl.ConsumerLevel)
		modelRL.ConsumerLevel = &consumerLevel
	}

	return modelRL
}

// ConvertModelToSpecLLMRateLimitingConfig converts model to spec LLMRateLimitingConfig
func ConvertModelToSpecLLMRateLimitingConfig(rl gwmodels.LLMRateLimitingConfig) apiv1.LLMRateLimitingConfig {
	specRL := apiv1.LLMRateLimitingConfig{}

	if rl.ProviderLevel != nil {
		providerLevel := ConvertModelToSpecRateLimitingScopeConfig(*rl.ProviderLevel)
		specRL.ProviderLevel = &providerLevel
	}
	if rl.ConsumerLevel != nil {
		consumerLevel := ConvertModelToSpecRateLimitingScopeConfig(*rl.ConsumerLevel)
		specRL.ConsumerLevel = &consumerLevel
	}

	return specRL
}

// ConvertSpecToModelRateLimitingScopeConfig converts spec to model RateLimitingScopeConfig
func ConvertSpecToModelRateLimitingScopeConfig(scope apiv1.RateLimitingScopeConfig) gwmodels.RateLimitingScopeConfig {
	modelScope := gwmodels.RateLimitingScopeConfig{}

	if scope.Global != nil {
		global := ConvertSpecToModelRateLimitingLimitConfig(*scope.Global)
		modelScope.Global = &global
	}
	if scope.ResourceWise != nil {
		resourceWise := gwmodels.ResourceWiseRateLimitingConfig{
			Default: ConvertSpecToModelRateLimitingLimitConfig(scope.ResourceWise.Default),
		}
		if len(scope.ResourceWise.Resources) > 0 {
			resourceWise.Resources = make([]gwmodels.RateLimitingResourceLimit, len(scope.ResourceWise.Resources))
			for i, r := range scope.ResourceWise.Resources {
				resourceWise.Resources[i] = gwmodels.RateLimitingResourceLimit{
					Resource: r.Resource,
					Limit:    ConvertSpecToModelRateLimitingLimitConfig(r.Limit),
				}
			}
		}
		modelScope.ResourceWise = &resourceWise
	}

	return modelScope
}

// ConvertModelToSpecRateLimitingScopeConfig converts model to spec RateLimitingScopeConfig
func ConvertModelToSpecRateLimitingScopeConfig(scope gwmodels.RateLimitingScopeConfig) apiv1.RateLimitingScopeConfig {
	specScope := apiv1.RateLimitingScopeConfig{}

	if scope.Global != nil {
		global := ConvertModelToSpecRateLimitingLimitConfig(*scope.Global)
		specScope.Global = &global
	}
	if scope.ResourceWise != nil {
		resourceWise := apiv1.ResourceWiseRateLimitingConfig{
			Default: ConvertModelToSpecRateLimitingLimitConfig(scope.ResourceWise.Default),
		}
		if len(scope.ResourceWise.Resources) > 0 {
			resourceWise.Resources = make([]apiv1.RateLimitingResourceLimit, len(scope.ResourceWise.Resources))
			for i, r := range scope.ResourceWise.Resources {
				resourceWise.Resources[i] = apiv1.RateLimitingResourceLimit{
					Resource: r.Resource,
					Limit:    ConvertModelToSpecRateLimitingLimitConfig(r.Limit),
				}
			}
		}
		specScope.ResourceWise = &resourceWise
	}

	return specScope
}

// ConvertSpecToModelRateLimitingLimitConfig converts spec to model RateLimitingLimitConfig
func ConvertSpecToModelRateLimitingLimitConfig(limit apiv1.RateLimitingLimitConfig) gwmodels.RateLimitingLimitConfig {
	modelLimit := gwmodels.RateLimitingLimitConfig{}

	if limit.Request != nil {
		modelLimit.Request = &gwmodels.RequestRateLimit{
			Enabled: limit.Request.Enabled,
			Count:   int(limit.Request.Count),
			Reset: gwmodels.RateLimitResetWindow{
				Duration: int(limit.Request.Reset.Duration),
				Unit:     limit.Request.Reset.Unit,
			},
		}
	}
	if limit.Token != nil {
		modelLimit.Token = &gwmodels.TokenRateLimit{
			Enabled: limit.Token.Enabled,
			Count:   int(limit.Token.Count),
			Reset: gwmodels.RateLimitResetWindow{
				Duration: int(limit.Token.Reset.Duration),
				Unit:     limit.Token.Reset.Unit,
			},
		}
	}
	if limit.Cost != nil {
		modelLimit.Cost = &gwmodels.CostRateLimit{
			Enabled: limit.Cost.Enabled,
			Amount:  limit.Cost.Amount,
			Reset: gwmodels.RateLimitResetWindow{
				Duration: int(limit.Cost.Reset.Duration),
				Unit:     limit.Cost.Reset.Unit,
			},
		}
	}

	return modelLimit
}

// ConvertModelToSpecRateLimitingLimitConfig converts model to spec RateLimitingLimitConfig
func ConvertModelToSpecRateLimitingLimitConfig(limit gwmodels.RateLimitingLimitConfig) apiv1.RateLimitingLimitConfig {
	specLimit := apiv1.RateLimitingLimitConfig{}

	if limit.Request != nil {
		specLimit.Request = &apiv1.RequestRateLimit{
			Enabled: limit.Request.Enabled,
			Count:   int32(limit.Request.Count),
			Reset: apiv1.RateLimitResetWindow{
				Duration: int32(limit.Request.Reset.Duration),
				Unit:     limit.Request.Reset.Unit,
			},
		}
	}
	if limit.Token != nil {
		specLimit.Token = &apiv1.TokenRateLimit{
			Enabled: limit.Token.Enabled,
			Count:   int32(limit.Token.Count),
			Reset: apiv1.RateLimitResetWindow{
				Duration: int32(limit.Token.Reset.Duration),
				Unit:     limit.Token.Reset.Unit,
			},
		}
	}
	if limit.Cost != nil {
		specLimit.Cost = &apiv1.CostRateLimit{
			Enabled: limit.Cost.Enabled,
			Amount:  limit.Cost.Amount,
			Reset: apiv1.RateLimitResetWindow{
				Duration: int32(limit.Cost.Reset.Duration),
				Unit:     limit.Cost.Reset.Unit,
			},
		}
	}

	return specLimit
}

// ConvertSpecToModelLLMPolicy converts spec to model LLMPolicy
func ConvertSpecToModelLLMPolicy(policy apiv1.LLMPolicy) gwmodels.LLMPolicy {
	modelPolicy := gwmodels.LLMPolicy{
		Name:    policy.Name,
		Version: policy.Version,
	}

	if len(policy.Paths) > 0 {
		modelPolicy.Paths = make([]gwmodels.LLMPolicyPath, len(policy.Paths))
		for i, p := range policy.Paths {
			modelPolicy.Paths[i] = gwmodels.LLMPolicyPath{
				Path:    p.Path,
				Methods: p.Methods,
				Params:  p.Params,
			}
		}
	}

	return modelPolicy
}

// ConvertModelToSpecLLMPolicy converts model to spec LLMPolicy
func ConvertModelToSpecLLMPolicy(policy gwmodels.LLMPolicy) apiv1.LLMPolicy {
	specPolicy := apiv1.LLMPolicy{
		Name:    policy.Name,
		Version: policy.Version,
	}

	if len(policy.Paths) > 0 {
		specPolicy.Paths = make([]apiv1.LLMPolicyPath, len(policy.Paths))
		for i, p := range policy.Paths {
			specPolicy.Paths[i] = apiv1.LLMPolicyPath{
				Path:    p.Path,
				Methods: p.Methods,
				Params:  p.Params,
			}
		}
	}

	return specPolicy
}

// ConvertSpecToModelSecurityConfig converts spec to model SecurityConfig
func ConvertSpecToModelSecurityConfig(sec apiv1.SecurityConfig) gwmodels.SecurityConfig {
	modelSec := gwmodels.SecurityConfig{
		Enabled: sec.Enabled,
	}

	if sec.ApiKey != nil {
		modelSec.APIKey = &gwmodels.APIKeySecurity{
			Enabled: sec.ApiKey.Enabled,
			In:      ptrToString(sec.ApiKey.In),
			Key:     ptrToString(sec.ApiKey.Key),
		}
	}

	return modelSec
}

// ConvertModelToSpecSecurityConfig converts model to spec SecurityConfig
func ConvertModelToSpecSecurityConfig(sec gwmodels.SecurityConfig) apiv1.SecurityConfig {
	specSec := apiv1.SecurityConfig{
		Enabled: sec.Enabled,
	}

	if sec.APIKey != nil {
		specSec.ApiKey = &apiv1.APIKeySecurity{
			Enabled: sec.APIKey.Enabled,
			In:      stringToPtr(sec.APIKey.In),
			Key:     stringToPtr(sec.APIKey.Key),
		}
	}

	return specSec
}

// ConvertModelToSpecLLMDeploymentResponse is an LLM provider's or proxy's deployment as the API shows it: the status
// a user is shown for it on its gateway, where the transition is heading and why. An ARCHIVED deployment has no
// status row, so it has neither.
func ConvertModelToSpecLLMDeploymentResponse(d *gwmodels.Deployment) apiv1.LLMDeploymentResponse {
	shown := d.UserStatus()
	resp := apiv1.LLMDeploymentResponse{
		DeploymentId: d.DeploymentID.String(),
		Name:         d.Name,
		ArtifactId:   d.ArtifactUUID.String(),
		GatewayId:    d.GatewayUUID.String(),
		Metadata:     d.Metadata,
		CreatedAt:    d.CreatedAt,
		Status:       string(shown.Status),
		UpdatedAt:    d.UpdatedAt,
	}
	if d.OUID != "" {
		resp.OrganizationId = &d.OUID
	}
	if d.BaseDeploymentID != nil {
		base := d.BaseDeploymentID.String()
		resp.BaseDeploymentId = &base
	}
	if shown.Status != gwmodels.DeploymentStatusArchived {
		desired := string(*d.StatusDesired)
		resp.StatusDesired = &desired
	}
	if shown.Reason != "" {
		resp.StatusReason = &shown.Reason
	}
	return resp
}

// ConvertModelToSpecLLMDeploymentResponses converts a deployments list.
func ConvertModelToSpecLLMDeploymentResponses(deployments []*gwmodels.Deployment) []apiv1.LLMDeploymentResponse {
	resp := make([]apiv1.LLMDeploymentResponse, 0, len(deployments))
	for _, d := range deployments {
		resp = append(resp, ConvertModelToSpecLLMDeploymentResponse(d))
	}
	return resp
}

func ConvertToDeploymentDetailsResponse(deploymentDetails []*gwmodels.DeploymentResponse) map[string]apiv1.DeploymentDetailsResponse {
	result := make(map[string]apiv1.DeploymentDetailsResponse)

	if len(deploymentDetails) == 0 {
		return result
	}

	for _, deployment := range deploymentDetails {
		// Convert model endpoints to spec endpoints
		endpoints := make([]apiv1.DeploymentEndpoint, len(deployment.Endpoints))
		for i, endpoint := range deployment.Endpoints {
			endpoints[i] = apiv1.DeploymentEndpoint{
				Name:       endpoint.Name,
				Visibility: endpoint.Visibility,
				Url:        endpoint.URL,
			}
		}

		// Create the deployment details response
		var envDisplayName *string
		if deployment.EnvironmentDisplayName != "" {
			envDisplayName = &deployment.EnvironmentDisplayName
		}

		deploymentResponse := apiv1.DeploymentDetailsResponse{
			Status:                 deployment.Status,
			Endpoints:              endpoints,
			EnvironmentDisplayName: envDisplayName,
			GatewayStatus:          stringToPtr(deployment.GatewayStatus),
			GatewayStatusReason:    stringToPtr(deployment.GatewayStatusReason),
		}

		// Add to result map with environment name as key
		result[deployment.Environment] = deploymentResponse
	}

	return result
}

// PopulateAgentConfiguration fills the per-environment tracing, CORS and endpoint-authentication
// fields of resp from the agent's gateway settings row. No-op when cfg is nil (none stored yet).
func PopulateAgentConfiguration(resp *apiv1.AgentConfigurationResponse, cfg *gwmodels.AgentConfig) {
	if resp == nil || cfg == nil {
		return
	}
	resp.EnableAutoInstrumentation = apiv1.PtrBool(cfg.EnableAutoInstrumentation)
	resp.InstrumentationVersion = cfg.InstrumentationVersion
	resp.EnableApiKeySecurity = apiv1.PtrBool(cfg.EnableApiKeySecurity)
	resp.EnableOAuthSecurity = apiv1.PtrBool(cfg.EnableOAuthSecurity)
	resp.ResilienceTimeoutSeconds = cfg.ResilienceTimeoutSeconds
	resp.CorsConfig = &apiv1.CORSConfig{
		Enabled:          apiv1.PtrBool(cfg.CORSEnabled),
		AllowOrigin:      cfg.CORSAllowOrigins,
		AllowMethods:     cfg.CORSAllowMethods,
		AllowHeaders:     cfg.CORSAllowHeaders,
		AllowCredentials: apiv1.PtrBool(cfg.CORSAllowCredentials),
	}
	resp.OauthConfig = &apiv1.OAuthConfig{
		Issuers:          cfg.OAuthIssuers,
		Audiences:        cfg.OAuthAudiences,
		HeaderName:       &cfg.OAuthHeaderName,
		AuthHeaderPrefix: &cfg.OAuthAuthHeaderPrefix,
		ForwardToken:     &cfg.OAuthForwardToken,
	}
	card := cfg.EffectiveCardCORS()
	resp.AgentCardCorsConfig = &apiv1.AgentCardCORSConfig{
		Inherit:          apiv1.PtrBool(card.Inherited),
		Enabled:          apiv1.PtrBool(card.Enabled),
		AllowOrigin:      card.AllowOrigins,
		AllowHeaders:     card.AllowHeaders,
		AllowCredentials: apiv1.PtrBool(card.AllowCredentials),
	}
}
