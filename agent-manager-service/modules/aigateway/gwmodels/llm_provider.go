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

package gwmodels

import (
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

// LLMProvider is a core LLM provider as the gateway sees it: the core's
// provider (its handle, display name, template, upstream and models, read
// through the core) with the gateway config the gateway keeps of it. The
// upstream carries no credential value; the gateway reads it from the core
// only when a gateway pulls a deployment.
type LLMProvider struct {
	UUID           uuid.UUID         `json:"uuid"`
	OrgID          string            `json:"-"`
	Description    string            `json:"description,omitempty"`
	CreatedBy      string            `json:"createdBy,omitempty"`
	TemplateHandle string            `json:"templateHandle"`
	OpenAPISpec    string            `json:"openapi,omitempty"`
	Configuration  LLMProviderConfig `json:"configuration"`

	// Artifact is the provider's gateway artifact, nil until its gateway config is first saved.
	Artifact       *Artifact          `json:"artifact,omitempty"`
	ModelProviders []LLMModelProvider `json:"modelProviders,omitempty"`
	InCatalog      bool               `json:"inCatalog"`
}

// HasGatewayConfig reports whether the gateway keeps a config of the provider.
func (p *LLMProvider) HasGatewayConfig() bool { return p != nil && p.Artifact != nil }

// LLMProviderConfig represents the LLM provider configuration. Name, Handle,
// Template and Upstream are the core's; the rest is the gateway config.
type LLMProviderConfig struct {
	Name          string                 `json:"name"`
	Handle        string                 `json:"handle"`
	Version       string                 `json:"version,omitempty"`
	Context       *string                `json:"context,omitempty"`
	VHost         *string                `json:"vhost,omitempty"`
	Template      string                 `json:"template,omitempty"`
	Upstream      *UpstreamConfig        `json:"upstream,omitempty"`
	Resilience    *Resilience            `json:"resilience,omitempty"`
	AccessControl *LLMAccessControl      `json:"accessControl,omitempty"`
	RateLimiting  *LLMRateLimitingConfig `json:"rateLimiting,omitempty"`
	Policies      []LLMPolicy            `json:"policies,omitempty"`
	Security      *SecurityConfig        `json:"security,omitempty"`
	// Exposure is route (the provider has its own route) or none (only Models call it); empty is route.
	Exposure string `json:"exposure,omitempty"`
}

// LLMProviderExposure values.
const (
	LLMProviderExposureRoute = "route"
	LLMProviderExposureNone  = "none"
)

// ExposureOrDefault is the provider's exposure, route when unset.
func (c LLMProviderConfig) ExposureOrDefault() string {
	if c.Exposure == "" {
		return LLMProviderExposureRoute
	}
	return c.Exposure
}

// LLMProviderGateway is a row of mod_ai_gateway_llm_providers: the gateway
// config of a core LLM provider, keyed by the provider's id.
type LLMProviderGateway struct {
	ProviderID    uuid.UUID              `gorm:"column:provider_id;primaryKey"`
	OrgID         string                 `gorm:"column:org_id"`
	Context       *string                `gorm:"column:context"`
	VHost         *string                `gorm:"column:vhost"`
	Resilience    *Resilience            `gorm:"column:resilience;serializer:json"`
	AccessControl *LLMAccessControl      `gorm:"column:access_control;serializer:json"`
	RateLimiting  *LLMRateLimitingConfig `gorm:"column:rate_limiting;serializer:json"`
	Policies      []LLMPolicy            `gorm:"column:policies;serializer:json"`
	Security      *SecurityConfig        `gorm:"column:security;serializer:json"`
	Exposure      *string                `gorm:"column:exposure"`
	CreatedBy     string                 `gorm:"column:created_by"`
	CreatedAt     time.Time              `gorm:"column:created_at"`
	UpdatedAt     time.Time              `gorm:"column:updated_at"`
}

// TableName is the module's table.
func (LLMProviderGateway) TableName() string { return "mod_ai_gateway_llm_providers" }

// LLMProviderArtifactVersion is the version every LLM provider artifact is
// deployed under: the core keeps no provider versions.
const LLMProviderArtifactVersion = "v1.0"

// LLMModelProvider represents a model provider
type LLMModelProvider struct {
	ID     string     `json:"id"`
	Name   string     `json:"name,omitempty"`
	Models []LLMModel `json:"models,omitempty"`
}

// LLMModel represents an LLM model
type LLMModel struct {
	ID          string `json:"id"`
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
}

// LLMAccessControl represents access control configuration
type LLMAccessControl struct {
	Mode       string           `json:"mode"`
	Exceptions []RouteException `json:"exceptions,omitempty"`
}

// AllowsNothing reports whether the access control lets no request through: no access control (rendered as
// deny_all), or any mode but allow_all with no exceptions.
func (a *LLMAccessControl) AllowsNothing() bool {
	return a == nil || (a.Mode != "allow_all" && len(a.Exceptions) == 0)
}

// RouteException represents a route exception
type RouteException struct {
	Path    string   `json:"path"`
	Methods []string `json:"methods"`
}

// LLMPolicy represents an LLM policy
type LLMPolicy struct {
	Name    string          `json:"name"`
	Version string          `json:"version"`
	Paths   []LLMPolicyPath `json:"paths"`
}

// LLMPolicyPath represents a policy path
type LLMPolicyPath struct {
	Path    string                 `json:"path"`
	Methods []string               `json:"methods"`
	Params  map[string]interface{} `json:"params"`
}

// LLMPolicyAvailabilityResponse lists LLM guardrail policies reported by active gateways.
type LLMPolicyAvailabilityResponse struct {
	Count int32                 `json:"count"`
	List  []LLMPolicyDefinition `json:"list"`
}

// LLMPolicyDefinition is one gateway-installed guardrail policy, including the metadata
// and parameter schema needed to render it in the console without a policy-hub round-trip.
type LLMPolicyDefinition struct {
	Name             string                 `json:"name"`
	Version          string                 `json:"version"`
	DisplayName      string                 `json:"displayName,omitempty"`
	Description      string                 `json:"description,omitempty"`
	Parameters       map[string]interface{} `json:"parameters,omitempty"`
	SystemParameters map[string]interface{} `json:"systemParameters,omitempty"`
}

// LLMRateLimitingConfig represents rate limiting configuration
type LLMRateLimitingConfig struct {
	ProviderLevel *RateLimitingScopeConfig `json:"providerLevel,omitempty"`
	ConsumerLevel *RateLimitingScopeConfig `json:"consumerLevel,omitempty"`
}

// RateLimitingScopeConfig represents scope-level rate limiting configuration
type RateLimitingScopeConfig struct {
	Global       *RateLimitingLimitConfig        `json:"global,omitempty"`
	ResourceWise *ResourceWiseRateLimitingConfig `json:"resourceWise,omitempty"`
}

// ResourceWiseRateLimitingConfig represents resource-wise rate limiting configuration
type ResourceWiseRateLimitingConfig struct {
	Default   RateLimitingLimitConfig     `json:"default"`
	Resources []RateLimitingResourceLimit `json:"resources"`
}

// RateLimitingResourceLimit represents a resource-specific rate limit
type RateLimitingResourceLimit struct {
	Resource string                  `json:"resource"`
	Limit    RateLimitingLimitConfig `json:"limit"`
}

// RateLimitingLimitConfig represents rate limit configuration
type RateLimitingLimitConfig struct {
	Request *RequestRateLimit `json:"request,omitempty"`
	Token   *TokenRateLimit   `json:"token,omitempty"`
	Cost    *CostRateLimit    `json:"cost,omitempty"`
}

// RequestRateLimit represents request rate limiting
type RequestRateLimit struct {
	Enabled bool                 `json:"enabled"`
	Count   int                  `json:"count"`
	Reset   RateLimitResetWindow `json:"reset"`
}

// TokenRateLimit represents token rate limiting
type TokenRateLimit struct {
	Enabled bool                 `json:"enabled"`
	Count   int                  `json:"count"`
	Reset   RateLimitResetWindow `json:"reset"`
}

// CostRateLimit represents cost rate limiting
type CostRateLimit struct {
	Enabled bool                 `json:"enabled"`
	Amount  float64              `json:"amount"`
	Reset   RateLimitResetWindow `json:"reset"`
}

// RateLimitResetWindow represents a rate limit reset window
type RateLimitResetWindow struct {
	Duration int    `json:"duration"`
	Unit     string `json:"unit"`
}

// SecurityConfig represents security configuration. Exactly one variant is active:
// apiKey or identity (both nil / enabled=false => no security). The identity variant
// is a shared primitive — LLM providers may adopt it later.
type SecurityConfig struct {
	Enabled  *bool             `json:"enabled,omitempty" yaml:"enabled,omitempty"`
	APIKey   *APIKeySecurity   `json:"apiKey,omitempty" yaml:"apiKey,omitempty"`
	Identity *IdentitySecurity `json:"identity,omitempty" yaml:"identity,omitempty"`
}

// IdentitySecurity selects Agent Identity security: callers authenticate with a JWT
// from the environment's Thunder IdP. v1 pins the issuer to the gateway key-manager
// named ThunderKeyManager, so there is no issuer field yet.
type IdentitySecurity struct {
	Enabled *bool `json:"enabled,omitempty" yaml:"enabled,omitempty"`
}

// APIKeySecurity represents API key security configuration
type APIKeySecurity struct {
	Enabled *bool  `json:"enabled,omitempty" yaml:"enabled,omitempty"`
	Key     string `json:"key,omitempty" yaml:"key,omitempty"`
	In      string `json:"in,omitempty" yaml:"in,omitempty"`
}

// APIKeyNameAndLocation returns the credential's parameter name and location, defaulting
// to defName and "header". It reports what is actually stored rather than coercing, so
// legacy query-based rows still describe themselves accurately; new writes are held to
// header-only by ValidateAPIKeyLocation.
func (s *SecurityConfig) APIKeyNameAndLocation(defName string) (name, in string) {
	if s == nil || s.APIKey == nil {
		return defName, "header"
	}
	in = strings.ToLower(strings.TrimSpace(s.APIKey.In))
	if in != "header" && in != "query" {
		in = "header"
	}
	if key := strings.TrimSpace(s.APIKey.Key); key != "" {
		return key, in
	}
	return defName, in
}

// RequiresAPIKey reports whether this config asks callers for an API key. Only an
// explicit false removes the requirement: an absent security.enabled counts as enabled,
// so a provider edit can't silently drop the key from proxies enforcing one today.
func (s *SecurityConfig) RequiresAPIKey() bool {
	return s != nil &&
		(s.Enabled == nil || *s.Enabled) &&
		s.APIKey != nil &&
		s.APIKey.Enabled != nil && *s.APIKey.Enabled
}

// ValidateAPIKeyLocation rejects a location the gateway cannot enforce. The api-key-auth
// policy declares `in` as enum: ["header"], so anything else yields proxies that 401
// every request. Blank means the default, "header". Single definition of the rule —
// callers needing a typed error wrap it.
func (s *SecurityConfig) ValidateAPIKeyLocation() error {
	if s == nil || s.APIKey == nil {
		return nil
	}
	in := strings.ToLower(strings.TrimSpace(s.APIKey.In))
	if in == "" || in == "header" {
		return nil
	}
	return fmt.Errorf(
		"api key location %q is not supported — the gateway's api-key-auth policy reads the credential from a header only",
		s.APIKey.In,
	)
}
