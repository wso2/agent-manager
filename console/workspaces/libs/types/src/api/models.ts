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

// Models and model endpoints. The core serves the documents at /models and /model-endpoints;
// the AI Gateway module serves each one's gateway settings and placement at .../gateway-config,
// and an endpoint's API keys at .../api-keys. Both are organization-level (no project).

import type { DocumentMetadata, ErrorResponse, ManagedStatus, OrgPathParams } from "./common";
import type { GatewayPlacement } from "./llm-providers";

export const MODEL_API_VERSION = "ai-control-plane.choreolabs.com/v1";
export const MODEL_KIND = "Model";
export const MODEL_ENDPOINT_KIND = "ModelEndpoint";
/** The endpoint every gateway provisions; read-only in the console. */
export const RESERVED_MODEL_ENDPOINT = "openai";

// -----------------------------------------------------------------------------
// Shared pieces
// -----------------------------------------------------------------------------

/** A gateway policy, as on the gateway's Model kind (not the path-scoped LLMPolicy). */
export interface GatewayPolicy {
  name: string;
  /** e.g. "v1" */
  version: string;
  params?: Record<string, unknown>;
  executionCondition?: string;
}

/** Status of a Model or endpoint on one gateway. */
export type ModelDeploymentStatus =
  | "DEPLOYING"
  | "DEPLOYED"
  | "UNDEPLOYING"
  | "UNDEPLOYED"
  | "FAILED";

/**
 * Per-gateway placement (DeploymentSummary). `reason` is one string: "CODE" or
 * "CODE: detail"; split at the first ": " to display it.
 */
export interface ModelGatewayStatus extends GatewayPlacement {
  status: ModelDeploymentStatus | string;
  reason?: string;
}

/** The core's observed state of a Model or endpoint; server-populated and ignored on input. */
export interface ModelResourceStatus {
  createdBy?: string;
  updateTimestamp?: string;
  /**
   * Set when a module manages the resource, e.g. a Model or endpoint a gateway created: only
   * the editable fields change here, and it cannot be deleted until released.
   */
  managed?: ManagedStatus;
}

/**
 * Where a Model or endpoint runs: its placement on each gateway (the gateway config's
 * deployments).
 */
export interface ModelPlacement {
  gateways?: ModelGatewayStatus[];
}

export interface ModelListPagination {
  limit?: number;
  offset?: number;
  total?: number;
}

// -----------------------------------------------------------------------------
// Models
// -----------------------------------------------------------------------------

/** One LLM provider plus the model name it knows. */
export interface ModelTarget {
  /** The LLM provider's name (rendered back as its name). */
  provider: string;
  /** Model name sent to the provider; for Azure OpenAI, the deployment name. */
  name: string;
  /** Short name routing params use for this target; defaults to name. */
  alias?: string;
}

/**
 * A routing policy's name: any policy the routing catalog lists (for=routing). The routers the
 * gateways ship, model-round-robin and model-weighted-round-robin, are named at v1.
 */
export type ModelRoutingPolicyName = string;

/** One entry of a router's `models` param; `model` names a target by alias (or name). */
export interface ModelRoutingTargetParam {
  model: string;
  weight?: number;
  [key: string]: unknown;
}

export interface ModelRoutingParams {
  models?: ModelRoutingTargetParam[];
  /** Seconds a failing target is skipped. */
  suspendDuration?: number;
  [key: string]: unknown;
}

/** Chooses a target per request. Required with 2+ targets. */
export interface ModelRouting {
  /** version is the policy's major version, such as "v1". */
  policy: { name: ModelRoutingPolicyName; version: string };
  params?: ModelRoutingParams;
}

export interface ModelSpec {
  displayName: string;
  description?: string;
  /** e.g. "v1.0" */
  version: string;
  /** The name clients send in `model`. Unique in the organization. */
  modelName: string;
  /** Endpoint names that serve this Model. Defaults to ["openai"]. */
  endpoints?: string[];
  /** The first target is the default. */
  targets: ModelTarget[];
  routing?: ModelRouting;
}

export interface ModelDocument {
  apiVersion: typeof MODEL_API_VERSION;
  kind: typeof MODEL_KIND;
  metadata: DocumentMetadata;
  spec: ModelSpec;
  status?: ModelResourceStatus;
}

export interface ModelListResponse {
  count: number;
  list: ModelDocument[];
  pagination: ModelListPagination;
}

/** Filters and paging for GET /models. */
export interface ListModelsQuery {
  limit?: number;
  offset?: number;
  /** Only Models with a target on this LLM provider (name or UUID). */
  provider?: string;
  /** Only Models served on this endpoint (name). */
  endpoint?: string;
}

// -----------------------------------------------------------------------------
// Model endpoints
// -----------------------------------------------------------------------------

export type ModelEndpointInboundFormat = "openai" | "anthropic" | "gemini";

/** Converts the endpoint's inbound format to a provider's; exactly one of provider or template. */
export interface ModelEndpointTransformer {
  provider?: string;
  template?: string;
  /** Transformer policy, or "none". */
  type: string;
  /** Required unless type is "none", e.g. "v1". */
  version?: string;
  params?: Record<string, unknown>;
}

export interface ModelEndpointSecurity {
  /** On by default: the endpoint checks API keys sent as a bearer token. */
  enabled?: boolean;
}

export interface ModelEndpointSpec {
  displayName: string;
  description?: string;
  version: string;
  /** Base path (max 200); /openai/v1 is reserved. */
  context: string;
  inboundFormat?: ModelEndpointInboundFormat;
}

/** Where clients call an endpoint on one gateway. */
export interface ModelEndpointBaseUrl {
  gatewayId: string;
  gatewayName?: string;
  url: string;
}

export interface ModelEndpointStatus extends ModelResourceStatus {
  /** How many of the organization's Models name the endpoint. */
  modelCount?: number;
  /** True for `openai`, which each gateway provisions. */
  builtIn?: boolean;
}

export interface ModelEndpointDocument {
  apiVersion: typeof MODEL_API_VERSION;
  kind: typeof MODEL_ENDPOINT_KIND;
  metadata: DocumentMetadata;
  spec: ModelEndpointSpec;
  status?: ModelEndpointStatus;
}

export interface ModelEndpointListResponse {
  count: number;
  list: ModelEndpointDocument[];
  pagination: ModelListPagination;
}

export interface ListModelEndpointsQuery {
  limit?: number;
  offset?: number;
}

// -----------------------------------------------------------------------------
// Gateway settings (the AI Gateway module's .../gateway-config)
// -----------------------------------------------------------------------------

/**
 * A Model's gateway settings and placement. PUT replaces the policies; omit gateways to keep
 * the placement.
 */
export interface ModelGatewayConfig {
  policies?: GatewayPolicy[];
  faultPolicies?: GatewayPolicy[];
  /** Handles (metadata.name) of the gateways the Model is placed on; a UUID is refused. */
  gateways?: string[];
  /** Read only: the Model on each gateway. */
  deployments?: ModelGatewayStatus[];
  warnings?: string[];
}

/** An endpoint's gateway settings and placement; gateways works as on a Model. */
export interface ModelEndpointGatewayConfig {
  security?: ModelEndpointSecurity;
  /** Left out on a PUT, the endpoint gets the default transformers for its inbound format. */
  transformers?: ModelEndpointTransformer[];
  policies?: GatewayPolicy[];
  gateways?: string[];
  /** Read only. */
  deployments?: ModelGatewayStatus[];
  baseUrls?: ModelEndpointBaseUrl[];
  warnings?: string[];
}

// -----------------------------------------------------------------------------
// Refusals (409 bodies)
// -----------------------------------------------------------------------------

/** Codes the Model and endpoint APIs refuse with. */
export type ModelErrorCode =
  | "MODEL_IN_USE"
  | "MODEL_ENDPOINT_IN_USE"
  | "MODEL_ENDPOINT_UNSERVABLE"
  | "PROVIDER_ROUTE_CLOSED"
  | "PREREQUISITE_NOT_DEPLOYED"
  | "GATEWAY_PLACEMENT"
  | "MODEL_NAME_IN_USE"
  | "MODEL_EXISTS"
  | "MODEL_ENDPOINT_EXISTS"
  | "FORBIDDEN"
  | "AGENT_MANAGED_KEY"
  | "ENDPOINT_KEY_UNCHECKABLE"
  | "PROVIDER_USED_BY_MODELS"
  | "LLM_PROVIDER_USED_BY_MODELS"
  | "PROVIDER_MODELS_ONLY"
  | "RESERVED_CONTEXT"
  | "CONTEXT_IN_USE"
  | "MODEL_ENDPOINT_CONTEXT_TAKEN"
  | "MODEL_NOT_FOUND"
  | "MODEL_NOT_AVAILABLE";

/** An agent model configuration a change would break (BoundAgentBindings). */
export interface AffectedBinding {
  agentName: string;
  projectName: string;
  configurationName: string;
  /** The Model's metadata.name. */
  model: string;
  /** The endpoint the agent calls. */
  endpoint: string;
}

/** A Model an endpoint change would stop serving, or that still names it (EndpointModels). */
export interface EndpointModelIssue {
  model: string;
  reason?: string;
}

export interface ModelErrorAdditionalData {
  affectedBindings?: AffectedBinding[];
  models?: EndpointModelIssue[];
  [key: string]: unknown;
}

export interface ModelErrorResponse extends ErrorResponse {
  code: ModelErrorCode | string;
  additionalData?: ModelErrorAdditionalData;
}

// -----------------------------------------------------------------------------
// Path params
// -----------------------------------------------------------------------------

export type ListModelsPathParams = OrgPathParams;
export type CreateModelPathParams = OrgPathParams;

export interface ModelPathParams extends OrgPathParams {
  /** The Model's name or UUID. */
  modelId: string | undefined;
}

export type GetModelPathParams = ModelPathParams;
export type UpdateModelPathParams = ModelPathParams;
export type DeleteModelPathParams = ModelPathParams;

export type ListModelEndpointsPathParams = OrgPathParams;
export type CreateModelEndpointPathParams = OrgPathParams;

export interface ModelEndpointPathParams extends OrgPathParams {
  /** The endpoint's name or UUID. */
  endpointId: string | undefined;
}

export type ListModelEndpointAPIKeysPathParams = ModelEndpointPathParams;
export type CreateModelEndpointAPIKeyPathParams = ModelEndpointPathParams;

export interface ModelEndpointAPIKeyPathParams extends ModelEndpointPathParams {
  keyName: string | undefined;
}

export type RotateModelEndpointAPIKeyPathParams = ModelEndpointAPIKeyPathParams;
export type RevokeModelEndpointAPIKeyPathParams = ModelEndpointAPIKeyPathParams;

export type GetModelEndpointPathParams = ModelEndpointPathParams;
export type UpdateModelEndpointPathParams = ModelEndpointPathParams;
export type DeleteModelEndpointPathParams = ModelEndpointPathParams;

/** PUT options: force applies a change that breaks bound agents (409 MODEL_IN_USE etc.). */
export interface ModelUpdateOptions {
  force?: boolean;
}

// [agent-model-binding] Agents calling Models is held for the next cut. Uncomment to restore.
// /** An agent model configuration bound to the Model. */
// export interface ModelConsumerItem {
//   consumerType: "agent";
//   /** The agent's name. */
//   consumerName: string;
//   projectName: string;
//   configurationName: string;
//   endpointName: string;
//   /** The Model key AMP issued the configuration. */
//   apiKeyName?: string;
// }
//
// export interface ModelConsumerListResponse {
//   consumers: ModelConsumerItem[];
//   total: number;
// }
//
// export type ListModelConsumersPathParams = ModelPathParams;
