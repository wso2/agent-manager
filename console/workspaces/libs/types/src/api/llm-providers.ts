/**
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs LLC licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License.
 * You may obtain a copy of the License at
 *
 * http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

import type { DocumentAudit, DocumentMetadata, DocumentOrigin, DocumentStatus, OrgPathParams } from "./common";

// -----------------------------------------------------------------------------
// ExtractionIdentifier — used for token/model extraction in templates
// -----------------------------------------------------------------------------

export type ExtractionIdentifierLocation = "payload" | "header" | "queryParam" | "pathParam";

export interface ExtractionIdentifier {
  location: ExtractionIdentifierLocation;
  identifier: string;
}

// -----------------------------------------------------------------------------
// LLM Provider Templates
// -----------------------------------------------------------------------------

export interface LLMProviderTemplateMetadata {
  endpointUrl?: string;
  logoUrl?: string;
  openapiSpecUrl?: string;
  auth?: LLMProviderTemplateAuth;
}

export interface LLMProviderTemplateAuth {
  type?: string;
  header?: string;
  valuePrefix?: string;
}

export interface LLMProviderTemplateResponse {
  uuid: string;
  id: string;
  name: string;
  description?: string;
  createdBy?: string;
  metadata?: LLMProviderTemplateMetadata;
  promptTokens?: ExtractionIdentifier;
  completionTokens?: ExtractionIdentifier;
  totalTokens?: ExtractionIdentifier;
  remainingTokens?: ExtractionIdentifier;
  requestModel?: ExtractionIdentifier;
  responseModel?: ExtractionIdentifier;
  createdAt: string;
  updatedAt: string;
}

export interface LLMProviderTemplateListResponse {
  templates: LLMProviderTemplateResponse[];
  total: number;
  limit: number;
  offset: number;
}

export interface CreateLLMProviderTemplateRequest {
  id: string;
  name: string;
  description?: string;
  metadata?: LLMProviderTemplateMetadata;
  promptTokens?: ExtractionIdentifier;
  completionTokens?: ExtractionIdentifier;
  totalTokens?: ExtractionIdentifier;
  remainingTokens?: ExtractionIdentifier;
  requestModel?: ExtractionIdentifier;
  responseModel?: ExtractionIdentifier;
}


/** The spec of an LLM provider template document; displayName is the flat body's `name`. */
export interface LLMProviderTemplateSpec {
  displayName: string;
  description?: string;
  metadata?: LLMProviderTemplateMetadata;
  promptTokens?: ExtractionIdentifier;
  completionTokens?: ExtractionIdentifier;
  totalTokens?: ExtractionIdentifier;
  remainingTokens?: ExtractionIdentifier;
  requestModel?: ExtractionIdentifier;
  responseModel?: ExtractionIdentifier;
}

export interface LLMProviderTemplateDocument {
  apiVersion: "ai-control-plane.choreolabs.com/v1";
  kind: "LlmProviderTemplate";
  metadata: DocumentMetadata;
  spec: LLMProviderTemplateSpec;
  status?: DocumentStatus;
}

export interface LLMProviderTemplateDocumentList {
  count?: number;
  list: LLMProviderTemplateDocument[];
  pagination?: { limit?: number; offset?: number; total?: number };
}

export type ListLLMProviderTemplatesPathParams = OrgPathParams;
export type CreateLLMProviderTemplatePathParams = OrgPathParams;

export interface LLMProviderTemplatePathParams extends OrgPathParams {
  templateId: string | undefined;
}

export type GetLLMProviderTemplatePathParams = LLMProviderTemplatePathParams;
export type UpdateLLMProviderTemplatePathParams = LLMProviderTemplatePathParams;
export type DeleteLLMProviderTemplatePathParams = LLMProviderTemplatePathParams;

// -----------------------------------------------------------------------------
// Nested configuration types (mirroring OpenAPI)
// -----------------------------------------------------------------------------

export interface LLMModelProvider {
  id: string;
  name?: string;
  models?: LLMModel[];
}

export interface LLMModel {
  id: string;
  name?: string;
  description?: string;
}

export type UpstreamAuthType = "api-key" | "none";

export interface UpstreamAuth {
  type: UpstreamAuthType;
  header?: string;
  value?: string;
}

export interface Resilience {
  /**
   * Max duration for the whole request→upstream-response. "0s" disables it;
   * omit to use the gateway's default.
   */
  timeout?: string;
  /** Per-route stream idle timeout. "0s" disables it; omit to use the gateway's default. */
  idleTimeout?: string;
}

export interface UpstreamEndpoint {
  url?: string;
  ref?: string;
  auth?: UpstreamAuth;
  /**
   * Provider API version sent with requests Models make, e.g. Azure OpenAI's
   * api-version (required for Azure OpenAI).
   */
  apiVersion?: string;
  /**
   * Environment UUIDs this endpoint serves. UUIDs (not names) are stored so the
   * mapping survives environment renames. Used by MCP proxies that configure a
   * separate upstream per environment; empty for the classic main/sandbox shape.
   */
  environments?: string[];
}

export interface UpstreamConfig {
  main?: UpstreamEndpoint;
  sandbox?: UpstreamEndpoint;
  /**
   * Per-environment upstream endpoints. When present, `main` is derived from these
   * server-side for backwards compatibility.
   */
  endpoints?: UpstreamEndpoint[];
}

export type AccessControlMode = "allow_all" | "deny_all";

export interface RouteException {
  path: string;
  methods: string[];
}

export interface LLMAccessControl {
  mode: AccessControlMode;
  exceptions?: RouteException[];
}

export interface LLMPolicyPath {
  path: string;
  methods: string[];
  params?: Record<string, unknown>;
}

export interface LLMPolicy {
  name: string;
  version: string;
  paths: LLMPolicyPath[];
}

export interface LLMPolicyDefinition {
  name: string;
  version: string;
  displayName?: string;
  description?: string;
  parameters?: Record<string, unknown>;
  systemParameters?: Record<string, unknown>;
}

export interface LLMPolicyAvailabilityResponse {
  count: number;
  list: LLMPolicyDefinition[];
}

export type ListAvailableLLMPoliciesPathParams = OrgPathParams;

export interface RateLimitingLimitConfig {
  request?: RequestRateLimit;
  token?: TokenRateLimit;
  cost?: CostRateLimit;
}

export interface RateLimitResetWindow {
  duration: number;
  unit: string;
}

export interface RequestRateLimit {
  enabled: boolean;
  count: number;
  reset: RateLimitResetWindow;
}

export interface TokenRateLimit {
  enabled: boolean;
  count: number;
  reset: RateLimitResetWindow;
}

export interface CostRateLimit {
  enabled: boolean;
  amount: number;
  reset: RateLimitResetWindow;
}

export interface RateLimitingResourceLimit {
  resource: string;
  limit: RateLimitingLimitConfig;
}

export interface ResourceWiseRateLimitingConfig {
  default: RateLimitingLimitConfig;
  resources: RateLimitingResourceLimit[];
}

export interface RateLimitingScopeConfig {
  global?: RateLimitingLimitConfig;
  resourceWise?: ResourceWiseRateLimitingConfig;
}

export interface LLMRateLimitingConfig {
  providerLevel?: RateLimitingScopeConfig;
  consumerLevel?: RateLimitingScopeConfig;
}

export type APIKeyLocation = "header" | "query";

export interface APIKeySecurity {
  enabled?: boolean;
  key?: string;
  in?: APIKeyLocation;
}

/**
 * Agent Identity security — callers present a JWT issued by the environment's
 * IdP. v1 pins the issuer to the ThunderKeyManager key manager.
 */
export interface IdentitySecurity {
  enabled?: boolean;
}

/**
 * Exactly one variant is active: apiKey or identity (both omitted /
 * enabled=false means no security).
 */
export interface SecurityConfig {
  enabled?: boolean;
  apiKey?: APIKeySecurity;
  identity?: IdentitySecurity;
}

/**
 * @deprecated Use the flat fields on CreateLLMProviderRequest / LLMProviderResponse instead.
 * Kept for backward compatibility with form state in UI components.
 */
export interface LLMProviderConfig {
  name?: string;
  version?: string;
  context?: string;
  vhost?: string;
  template?: string;
  upstream?: UpstreamConfig;
  resilience?: Resilience;
  accessControl?: LLMAccessControl;
  rateLimiting?: LLMRateLimitingConfig;
  policies?: LLMPolicy[];
  security?: SecurityConfig;
}

// -----------------------------------------------------------------------------
// LLM providers (Create/Update/List/Response)
// -----------------------------------------------------------------------------

/**
 * How a provider is used. "route" (default) gives it its own API route; "none"
 * makes it Models only: no route, policies, rate limits, guardrails or API keys.
 */
export type LLMProviderExposure = "route" | "none";

export interface CreateLLMProviderRequest {
  id: string;
  name: string;
  version: string;
  context: string;
  template: string;
  upstream: UpstreamConfig;
  resilience?: Resilience;
  description?: string;
  accessControl?: LLMAccessControl;
  policies?: LLMPolicy[];
  openapi?: string;
  modelProviders?: LLMModelProvider[];
  rateLimiting?: LLMRateLimitingConfig;
  security?: SecurityConfig;
  /** Handles (metadata.name) of the gateways to place the provider on; the API refuses a UUID. */
  gateways?: string[];
  exposure?: LLMProviderExposure;
}

export interface UpdateLLMProviderRequest {
  /** The provider's handle, sent as the document's metadata.name. */
  id?: string;
  name?: string;
  description?: string;
  version?: string;
  context?: string;
  template?: string;
  upstream?: UpstreamConfig;
  resilience?: Resilience;
  accessControl?: LLMAccessControl;
  policies?: LLMPolicy[];
  openapi?: string;
  modelProviders?: LLMModelProvider[];
  rateLimiting?: LLMRateLimitingConfig;
  security?: SecurityConfig;
  /** Handles (metadata.name) of the gateways to place the provider on; the API refuses a UUID. */
  gateways?: string[];
  exposure?: LLMProviderExposure;
}

export interface LLMProviderListItem {
  uuid: string;
  id: string;
  name: string;
  template: string;
  status?: "pending" | "deployed" | "failed";
  createdBy?: string;
  exposure?: LLMProviderExposure;
  readOnly?: boolean;
  gateways?: string[];
  createdAt?: string;
  updatedAt?: string;
}

export interface LLMProviderResponse {
  uuid: string;
  id: string;
  name: string;
  version: string;
  context: string;
  template: string;
  upstream: UpstreamConfig;
  resilience?: Resilience;
  status?: "pending" | "deployed" | "failed";
  description?: string;
  createdBy?: string;
  accessControl?: LLMAccessControl;
  policies?: LLMPolicy[];
  openapi?: string;
  modelProviders?: LLMModelProvider[];
  rateLimiting?: LLMRateLimitingConfig;
  security?: SecurityConfig;
  /** Handles (metadata.name) of the gateways the provider is placed on (spec.gateways). */
  gateways?: string[];
  inCatalog?: boolean;
  exposure?: LLMProviderExposure;
  readOnly?: boolean;
  createdAt?: string;
  updatedAt?: string;
}

export interface LLMProviderListResponse {
  providers: LLMProviderListItem[];
  total: number;
  limit: number;
  offset: number;
}

// -----------------------------------------------------------------------------
// LLM provider documents — the wire format at /m/ai-gateway/llm-providers
// -----------------------------------------------------------------------------

export interface LLMProviderSpec extends Omit<CreateLLMProviderRequest, "id" | "name"> {
  displayName: string;
  inCatalog?: boolean;
}

/** A PUT keeps any spec field it leaves out, so only displayName is required. */
export type LLMProviderUpdateSpec = Partial<LLMProviderSpec> & { displayName: string };

/** Placement on one gateway (the API's DeploymentSummary). */
export interface GatewayPlacement {
  gatewayId: string;
  gatewayName: string;
  status: string;
  deployedAt?: string;
  vhost?: string;
  /** Why the status is what it is: "CODE" or "CODE: detail". */
  reason?: string;
}

/** The API's name for a placement entry. */
export type DeploymentSummary = GatewayPlacement;

export interface LLMProviderDocument<S = LLMProviderSpec> {
  apiVersion: "ai-control-plane.choreolabs.com/v1";
  kind: "LlmProvider";
  metadata: DocumentMetadata;
  spec: S;
  status?: DocumentAudit & DocumentOrigin & { gateways?: GatewayPlacement[]; warnings?: string[] };
}

export interface LLMProviderDocumentList {
  count?: number;
  list: LLMProviderDocument[];
  pagination?: { limit?: number; offset?: number; total?: number };
}

export type ListLLMProvidersPathParams = OrgPathParams;
export type CreateLLMProviderPathParams = OrgPathParams;

export interface LLMProviderPathParams extends OrgPathParams {
  /**
   * Provider UUID (maps to `{id}` in the path).
   */
  providerId: string | undefined;
}

export type GetLLMProviderPathParams = LLMProviderPathParams;
export type UpdateLLMProviderPathParams = LLMProviderPathParams;
export type DeleteLLMProviderPathParams = LLMProviderPathParams;

// -----------------------------------------------------------------------------
// LLM proxies
// -----------------------------------------------------------------------------

/** One deployment of a proxy on a gateway, as the document's status reports it. */
export interface LlmProxyGatewayStatus {
  gatewayId: string;
  gatewayName?: string;
  status: string;
  deployedAt?: string;
  vhost?: string;
  reason?: string;
}

export interface LlmProxySpec {
  description?: string;
  /** Handle of the LLM provider the proxy fronts. */
  provider: string;
  version: string;
  context?: string;
  vhost?: string;
  openapi?: string;
  resilience?: Resilience;
  policies?: LLMPolicy[];
  security?: SecurityConfig;
  /**
   * Handles (metadata.name) of the gateways the proxy is placed on; the API refuses a UUID.
   * Absent on a PUT leaves the placement alone.
   */
  gateways?: string[];
}

export interface LlmProxyDocument {
  apiVersion: string;
  kind: "LlmProxy";
  metadata: DocumentMetadata;
  spec: LlmProxySpec;
  status?: DocumentAudit & DocumentOrigin & {
    gateways?: LlmProxyGatewayStatus[];
    warnings?: string[];
  };
}

export interface LLMProxyListResponse {
  count?: number;
  list: LlmProxyDocument[];
  pagination?: { limit?: number; offset?: number; total?: number };
}

/** A proxy route names its project in the query, not the path. */
export interface LLMProxyProjectParams {
  projName: string | undefined;
}

export type ListLLMProxiesPathParams = LLMProxyProjectParams;

export interface LLMProxyPathParams extends LLMProxyProjectParams {
  proxyId: string | undefined;
}

export type GetLLMProxyPathParams = LLMProxyPathParams;
export type UpdateLLMProxyPathParams = LLMProxyPathParams;
export type DeleteLLMProxyPathParams = LLMProxyPathParams;

// -----------------------------------------------------------------------------
// LLM deployments
// -----------------------------------------------------------------------------

/**
 * What a user is shown for one deployment on its gateway. ARCHIVED means the
 * gateway's current deployment is another one.
 */
export type LLMDeploymentStatus =
  | "DEPLOYING"
  | "DEPLOYED"
  | "UNDEPLOYING"
  | "UNDEPLOYED"
  | "FAILED"
  | "ARCHIVED";

export interface LLMDeploymentResponse {
  deploymentId: string;
  agentName: string;
  projectName: string;
  imageId: string;
  environment: string;
  /** Gateway UUID where the provider is deployed (returned by API) */
  gatewayId?: string;
  createdAt: string;
  status: LLMDeploymentStatus;
  statusReason?: string;
  /** Where the current transition is heading; absent when ARCHIVED. */
  statusDesired?: "DEPLOYED" | "UNDEPLOYED";
}

/** The status of the deployment a gateway currently serves (never ARCHIVED). */
export type GatewayDeploymentStatus = {
  status: LLMDeploymentStatus;
  statusReason?: string;
  statusDesired?: "DEPLOYED" | "UNDEPLOYED";
};

export type LLMDeploymentListResponse = LLMDeploymentResponse[];

export interface RestoreLLMDeploymentQuery {
  deploymentId: string;
  gatewayId: string;
}

export type ListLLMDeploymentsPathParams = LLMProviderPathParams;
export type RestoreLLMDeploymentPathParams = LLMProviderPathParams;

// -----------------------------------------------------------------------------
// LLM API keys (provider)
// -----------------------------------------------------------------------------

export interface CreateLLMAPIKeyRequest {
  name?: string;
  displayName?: string;
  expiresAt?: string;
}

export interface CreateLLMAPIKeyResponse {
  status: string;
  message: string;
  keyId?: string;
  apiKey?: string;
}

export interface RotateLLMAPIKeyRequest {
  displayName?: string;
  expiresAt?: string;
}

export interface RotateLLMAPIKeyResponse {
  status: string;
  message: string;
  keyId?: string;
  apiKey?: string;
}

export interface LLMProviderAPIKeyPathParams extends LLMProviderPathParams {
  keyName: string | undefined;
}

export type CreateLLMProviderAPIKeyPathParams = LLMProviderPathParams;
export type RotateLLMProviderAPIKeyPathParams = LLMProviderAPIKeyPathParams;
export type RevokeLLMProviderAPIKeyPathParams = LLMProviderAPIKeyPathParams;
export type ListLLMProviderAPIKeysPathParams = LLMProviderPathParams;

// -----------------------------------------------------------------------------
// LLM API keys (proxy)
// -----------------------------------------------------------------------------

export interface LLMProxyAPIKeyPathParams extends LLMProxyPathParams {
  keyName: string | undefined;
}

export type CreateLLMProxyAPIKeyPathParams = LLMProxyPathParams;
export type RotateLLMProxyAPIKeyPathParams = LLMProxyAPIKeyPathParams;
export type RevokeLLMProxyAPIKeyPathParams = LLMProxyAPIKeyPathParams;
export type ListLLMProxyAPIKeysPathParams = LLMProxyPathParams;

// -----------------------------------------------------------------------------
// LLM provider consumers
// -----------------------------------------------------------------------------

export type LLMProviderConsumerType = "agent";

export interface LLMProviderConsumerItem {
  proxyId: string;
  proxyName: string;
  projectName: string;
  consumerType: LLMProviderConsumerType;
  consumerName: string;
}

export interface LLMProviderConsumerListResponse {
  consumers: LLMProviderConsumerItem[];
  total: number;
}

export type ListLLMProviderConsumersPathParams = LLMProviderPathParams;
