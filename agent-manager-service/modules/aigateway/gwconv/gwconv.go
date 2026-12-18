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

// Package gwconv converts between the AI Gateway's API types (pkg/apiv2) and
// its models.
package gwconv

import (
	"fmt"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwutil"

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv2"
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
func GetOrDefaultProxyConfig(cfg *apiv2.LLMProxyConfig) apiv2.LLMProxyConfig {
	if cfg == nil {
		return apiv2.LLMProxyConfig{}
	}
	return *cfg
}

// ---- LLM Provider Template Gateway Settings ----

// ConvertSpecToModelExtractionIdentifier converts spec to model ExtractionIdentifier
func ConvertSpecToModelExtractionIdentifier(ei *apiv2.ExtractionIdentifier) *gwmodels.ExtractionIdentifier {
	if ei == nil {
		return nil
	}
	return &gwmodels.ExtractionIdentifier{
		Location:   ei.Location,
		Identifier: ei.Identifier,
	}
}

// ConvertModelToSpecExtractionIdentifier converts model to spec ExtractionIdentifier
func ConvertModelToSpecExtractionIdentifier(ei *gwmodels.ExtractionIdentifier) *apiv2.ExtractionIdentifier {
	if ei == nil {
		return nil
	}
	return &apiv2.ExtractionIdentifier{
		Location:   ei.Location,
		Identifier: ei.Identifier,
	}
}

// LLMProviderTemplateGatewayConfig renders a template's gateway settings.
func LLMProviderTemplateGatewayConfig(cfg gwmodels.TokenExtraction) apiv2.LlmProviderTemplateGatewayConfig {
	return apiv2.LlmProviderTemplateGatewayConfig{
		PromptTokens:     ConvertModelToSpecExtractionIdentifier(cfg.PromptTokens),
		CompletionTokens: ConvertModelToSpecExtractionIdentifier(cfg.CompletionTokens),
		TotalTokens:      ConvertModelToSpecExtractionIdentifier(cfg.TotalTokens),
		RemainingTokens:  ConvertModelToSpecExtractionIdentifier(cfg.RemainingTokens),
		RequestModel:     ConvertModelToSpecExtractionIdentifier(cfg.RequestModel),
		ResponseModel:    ConvertModelToSpecExtractionIdentifier(cfg.ResponseModel),
	}
}

// TokenExtractionFromSpec turns a put template's gateway settings into the model.
func TokenExtractionFromSpec(cfg apiv2.LlmProviderTemplateGatewayConfig) gwmodels.TokenExtraction {
	return gwmodels.TokenExtraction{
		PromptTokens:     ConvertSpecToModelExtractionIdentifier(cfg.PromptTokens),
		CompletionTokens: ConvertSpecToModelExtractionIdentifier(cfg.CompletionTokens),
		TotalTokens:      ConvertSpecToModelExtractionIdentifier(cfg.TotalTokens),
		RemainingTokens:  ConvertSpecToModelExtractionIdentifier(cfg.RemainingTokens),
		RequestModel:     ConvertSpecToModelExtractionIdentifier(cfg.RequestModel),
		ResponseModel:    ConvertSpecToModelExtractionIdentifier(cfg.ResponseModel),
	}
}

// ---- LLM Provider Gateway Config Conversions ----

// LLMProviderGatewayConfig renders a provider's gateway settings and the handles of the gateways it is placed on.
func LLMProviderGatewayConfig(p *gwmodels.LLMProvider, gateways []string) apiv2.LlmProviderGatewayConfig {
	cfg := p.Configuration
	out := apiv2.LlmProviderGatewayConfig{
		Context:    cfg.Context,
		Vhost:      cfg.VHost,
		Resilience: ConvertModelToSpecResilience(cfg.Resilience),
		InCatalog:  &p.InCatalog,
		Gateways:   gateways,
	}
	exposure := cfg.ExposureOrDefault()
	out.Exposure = &exposure
	if out.Context == nil {
		root := "/"
		out.Context = &root
	}
	if out.Gateways == nil {
		out.Gateways = []string{}
	}
	if cfg.AccessControl != nil {
		ac := ConvertModelToSpecLLMAccessControl(*cfg.AccessControl)
		out.AccessControl = &ac
	}
	if cfg.RateLimiting != nil {
		rl := ConvertModelToSpecLLMRateLimitingConfig(*cfg.RateLimiting)
		out.RateLimiting = &rl
	}
	if len(cfg.Policies) > 0 {
		out.Policies = make([]apiv2.LLMPolicy, len(cfg.Policies))
		for i, pol := range cfg.Policies {
			out.Policies[i] = ConvertModelToSpecLLMPolicy(pol)
		}
	}
	if cfg.Security != nil {
		sec := ConvertModelToSpecSecurityConfig(*cfg.Security)
		out.Security = &sec
	}
	return out
}

// ApplyLLMProviderGatewayConfig replaces the provider's gateway settings with the ones a PUT carries: a setting it
// leaves out, or sends as null, is cleared (an absent context is the root). The placement is not a setting.
func ApplyLLMProviderGatewayConfig(p *gwmodels.LLMProvider, req apiv2.LlmProviderGatewayConfig) {
	cfg := &p.Configuration
	cfg.Context = req.Context
	cfg.VHost = req.Vhost
	cfg.Exposure = req.GetExposure()
	cfg.Resilience = ConvertSpecToModelResilience(req.Resilience)
	cfg.AccessControl, cfg.RateLimiting, cfg.Policies, cfg.Security = nil, nil, nil, nil
	if req.AccessControl != nil {
		ac := ConvertSpecToModelLLMAccessControl(*req.AccessControl)
		cfg.AccessControl = &ac
	}
	if req.RateLimiting != nil {
		rl := ConvertSpecToModelLLMRateLimitingConfig(*req.RateLimiting)
		cfg.RateLimiting = &rl
	}
	if len(req.Policies) > 0 {
		cfg.Policies = make([]gwmodels.LLMPolicy, len(req.Policies))
		for i, pol := range req.Policies {
			cfg.Policies[i] = ConvertSpecToModelLLMPolicy(pol)
		}
	}
	if req.Security != nil {
		sec := ConvertSpecToModelSecurityConfig(*req.Security)
		cfg.Security = &sec
	}
}

// ---- LLM Proxy Conversions ----

// ConvertSpecToModelLLMProxy converts apiv2.CreateLLMProxyRequest to gwmodels.LLMProxy
func ConvertSpecToModelLLMProxy(req *apiv2.CreateLLMProxyRequest, projectID string) (*gwmodels.LLMProxy, error) {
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

// ConvertModelToSpecLLMProxyResponse converts gwmodels.LLMProxy to apiv2.LLMProxyResponse
func ConvertModelToSpecLLMProxyResponse(model *gwmodels.LLMProxy) apiv2.LLMProxyResponse {
	resp := &apiv2.LLMProxyResponse{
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
func ConvertSpecToModelLLMProxyConfig(config apiv2.LLMProxyConfig) gwmodels.LLMProxyConfig {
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
func ConvertModelToSpecLLMProxyConfig(config gwmodels.LLMProxyConfig) apiv2.LLMProxyConfig {
	specConfig := apiv2.LLMProxyConfig{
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
		specConfig.Policies = make([]apiv2.LLMPolicy, len(config.Policies))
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
func ConvertSpecToModelLLMModelProvider(specProvider apiv2.LLMModelProvider) gwmodels.LLMModelProvider {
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
func ConvertModelToSpecLLMModelProvider(model gwmodels.LLMModelProvider) apiv2.LLMModelProvider {
	provider := apiv2.LLMModelProvider{
		Id:   model.ID,
		Name: stringToPtr(model.Name),
	}

	if len(model.Models) > 0 {
		provider.Models = make([]apiv2.LLMModel, len(model.Models))
		for i, m := range model.Models {
			provider.Models[i] = apiv2.LLMModel{
				Id:          m.ID,
				Name:        stringToPtr(m.Name),
				Description: stringToPtr(m.Description),
			}
		}
	}

	return provider
}

// ConvertSpecToModelResilience converts spec Resilience to model Resilience.
func ConvertSpecToModelResilience(r *apiv2.Resilience) *gwmodels.Resilience {
	if r == nil {
		return nil
	}
	return &gwmodels.Resilience{
		Timeout:     r.Timeout,
		IdleTimeout: r.IdleTimeout,
	}
}

// ConvertModelToSpecResilience converts model Resilience to spec Resilience.
func ConvertModelToSpecResilience(r *gwmodels.Resilience) *apiv2.Resilience {
	if r == nil {
		return nil
	}
	return &apiv2.Resilience{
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

func ConvertSpecToModelUpstreamConfig(config apiv2.UpstreamConfig) gwmodels.UpstreamConfig {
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
func ConvertModelToSpecUpstreamConfig(config gwmodels.UpstreamConfig) apiv2.UpstreamConfig {
	specConfig := apiv2.UpstreamConfig{}

	if config.Main != nil {
		main := apiv2.UpstreamEndpoint{
			Url: &config.Main.URL,
			Ref: stringToPtr(config.Main.Ref),
		}
		if config.Main.Auth != nil {
			main.Auth = maskedSpecUpstreamAuth(config.Main.Auth)
		}
		specConfig.Main = &main
	}

	if config.Sandbox != nil {
		sandbox := apiv2.UpstreamEndpoint{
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
func maskedSpecUpstreamAuth(auth *gwmodels.UpstreamAuth) *apiv2.UpstreamAuth {
	masked := redactedMarker
	return &apiv2.UpstreamAuth{
		Type:   gwutil.StrPointerAsStr(auth.Type, ""),
		Header: auth.Header,
		Value:  &masked,
	}
}

// ConvertSpecToModelLLMAccessControl converts spec to model LLMAccessControl
func ConvertSpecToModelLLMAccessControl(ac apiv2.LLMAccessControl) gwmodels.LLMAccessControl {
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
func ConvertModelToSpecLLMAccessControl(ac gwmodels.LLMAccessControl) apiv2.LLMAccessControl {
	specAC := apiv2.LLMAccessControl{
		Mode: ac.Mode,
	}

	if len(ac.Exceptions) > 0 {
		specAC.Exceptions = make([]apiv2.RouteException, len(ac.Exceptions))
		for i, e := range ac.Exceptions {
			specAC.Exceptions[i] = apiv2.RouteException{
				Path:    e.Path,
				Methods: e.Methods,
			}
		}
	}

	return specAC
}

// ConvertSpecToModelLLMRateLimitingConfig converts spec to model LLMRateLimitingConfig
func ConvertSpecToModelLLMRateLimitingConfig(rl apiv2.LLMRateLimitingConfig) gwmodels.LLMRateLimitingConfig {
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
func ConvertModelToSpecLLMRateLimitingConfig(rl gwmodels.LLMRateLimitingConfig) apiv2.LLMRateLimitingConfig {
	specRL := apiv2.LLMRateLimitingConfig{}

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
func ConvertSpecToModelRateLimitingScopeConfig(scope apiv2.RateLimitingScopeConfig) gwmodels.RateLimitingScopeConfig {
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
func ConvertModelToSpecRateLimitingScopeConfig(scope gwmodels.RateLimitingScopeConfig) apiv2.RateLimitingScopeConfig {
	specScope := apiv2.RateLimitingScopeConfig{}

	if scope.Global != nil {
		global := ConvertModelToSpecRateLimitingLimitConfig(*scope.Global)
		specScope.Global = &global
	}
	if scope.ResourceWise != nil {
		resourceWise := apiv2.ResourceWiseRateLimitingConfig{
			Default: ConvertModelToSpecRateLimitingLimitConfig(scope.ResourceWise.Default),
		}
		if len(scope.ResourceWise.Resources) > 0 {
			resourceWise.Resources = make([]apiv2.RateLimitingResourceLimit, len(scope.ResourceWise.Resources))
			for i, r := range scope.ResourceWise.Resources {
				resourceWise.Resources[i] = apiv2.RateLimitingResourceLimit{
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
func ConvertSpecToModelRateLimitingLimitConfig(limit apiv2.RateLimitingLimitConfig) gwmodels.RateLimitingLimitConfig {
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
func ConvertModelToSpecRateLimitingLimitConfig(limit gwmodels.RateLimitingLimitConfig) apiv2.RateLimitingLimitConfig {
	specLimit := apiv2.RateLimitingLimitConfig{}

	if limit.Request != nil {
		specLimit.Request = &apiv2.RequestRateLimit{
			Enabled: limit.Request.Enabled,
			Count:   int32(limit.Request.Count),
			Reset: apiv2.RateLimitResetWindow{
				Duration: int32(limit.Request.Reset.Duration),
				Unit:     limit.Request.Reset.Unit,
			},
		}
	}
	if limit.Token != nil {
		specLimit.Token = &apiv2.TokenRateLimit{
			Enabled: limit.Token.Enabled,
			Count:   int32(limit.Token.Count),
			Reset: apiv2.RateLimitResetWindow{
				Duration: int32(limit.Token.Reset.Duration),
				Unit:     limit.Token.Reset.Unit,
			},
		}
	}
	if limit.Cost != nil {
		specLimit.Cost = &apiv2.CostRateLimit{
			Enabled: limit.Cost.Enabled,
			Amount:  limit.Cost.Amount,
			Reset: apiv2.RateLimitResetWindow{
				Duration: int32(limit.Cost.Reset.Duration),
				Unit:     limit.Cost.Reset.Unit,
			},
		}
	}

	return specLimit
}

// ConvertSpecToModelLLMPolicy converts spec to model LLMPolicy
func ConvertSpecToModelLLMPolicy(policy apiv2.LLMPolicy) gwmodels.LLMPolicy {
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
func ConvertModelToSpecLLMPolicy(policy gwmodels.LLMPolicy) apiv2.LLMPolicy {
	specPolicy := apiv2.LLMPolicy{
		Name:    policy.Name,
		Version: policy.Version,
	}

	if len(policy.Paths) > 0 {
		specPolicy.Paths = make([]apiv2.LLMPolicyPath, len(policy.Paths))
		for i, p := range policy.Paths {
			specPolicy.Paths[i] = apiv2.LLMPolicyPath{
				Path:    p.Path,
				Methods: p.Methods,
				Params:  p.Params,
			}
		}
	}

	return specPolicy
}

// ConvertSpecToModelSecurityConfig converts spec to model SecurityConfig
func ConvertSpecToModelSecurityConfig(sec apiv2.SecurityConfig) gwmodels.SecurityConfig {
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
func ConvertModelToSpecSecurityConfig(sec gwmodels.SecurityConfig) apiv2.SecurityConfig {
	specSec := apiv2.SecurityConfig{
		Enabled: sec.Enabled,
	}

	if sec.APIKey != nil {
		specSec.ApiKey = &apiv2.APIKeySecurity{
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
func ConvertModelToSpecLLMDeploymentResponse(d *gwmodels.Deployment) apiv2.LLMDeploymentResponse {
	shown := d.UserStatus()
	resp := apiv2.LLMDeploymentResponse{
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
func ConvertModelToSpecLLMDeploymentResponses(deployments []*gwmodels.Deployment) []apiv2.LLMDeploymentResponse {
	resp := make([]apiv2.LLMDeploymentResponse, 0, len(deployments))
	for _, d := range deployments {
		resp = append(resp, ConvertModelToSpecLLMDeploymentResponse(d))
	}
	return resp
}

func ConvertToDeploymentDetailsResponse(deploymentDetails []*gwmodels.DeploymentResponse) map[string]apiv2.DeploymentDetailsResponse {
	result := make(map[string]apiv2.DeploymentDetailsResponse)

	if len(deploymentDetails) == 0 {
		return result
	}

	for _, deployment := range deploymentDetails {
		// Convert model endpoints to spec endpoints
		endpoints := make([]apiv2.DeploymentEndpoint, len(deployment.Endpoints))
		for i, endpoint := range deployment.Endpoints {
			endpoints[i] = apiv2.DeploymentEndpoint{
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

		deploymentResponse := apiv2.DeploymentDetailsResponse{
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
func PopulateAgentConfiguration(resp *apiv2.AgentConfigurationResponse, cfg *gwmodels.AgentConfig) {
	if resp == nil || cfg == nil {
		return
	}
	resp.EnableAutoInstrumentation = apiv2.PtrBool(cfg.EnableAutoInstrumentation)
	resp.InstrumentationVersion = cfg.InstrumentationVersion
	resp.EnableApiKeySecurity = apiv2.PtrBool(cfg.EnableApiKeySecurity)
	resp.EnableOAuthSecurity = apiv2.PtrBool(cfg.EnableOAuthSecurity)
	resp.ResilienceTimeoutSeconds = cfg.ResilienceTimeoutSeconds
	resp.CorsConfig = &apiv2.CORSConfig{
		Enabled:          apiv2.PtrBool(cfg.CORSEnabled),
		AllowOrigin:      cfg.CORSAllowOrigins,
		AllowMethods:     cfg.CORSAllowMethods,
		AllowHeaders:     cfg.CORSAllowHeaders,
		AllowCredentials: apiv2.PtrBool(cfg.CORSAllowCredentials),
	}
	resp.OauthConfig = &apiv2.OAuthConfig{
		Issuers:          cfg.OAuthIssuers,
		Audiences:        cfg.OAuthAudiences,
		HeaderName:       &cfg.OAuthHeaderName,
		AuthHeaderPrefix: &cfg.OAuthAuthHeaderPrefix,
		ForwardToken:     &cfg.OAuthForwardToken,
	}
	card := cfg.EffectiveCardCORS()
	resp.AgentCardCorsConfig = &apiv2.AgentCardCORSConfig{
		Inherit:          apiv2.PtrBool(card.Inherited),
		Enabled:          apiv2.PtrBool(card.Enabled),
		AllowOrigin:      card.AllowOrigins,
		AllowHeaders:     card.AllowHeaders,
		AllowCredentials: apiv2.PtrBool(card.AllowCredentials),
	}
}
