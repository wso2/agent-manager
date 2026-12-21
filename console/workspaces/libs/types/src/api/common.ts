/**
 * Copyright (c) 2025, Choreo Labs LLC. (https://choreolabs.com).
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

// Shared/common API types reused across subjects

export interface PaginationMeta {
  total: number;
  limit: number;
  offset: number;
}

export interface ListQuery {
  limit?: number;
  offset?: number;
}

/** One page of a list the server can also search: what a paged listing asks for. */
export interface ListPageQuery {
  limit: number;
  offset: number;
  /** Keep only the items that contain this text (ignoring case); blank means all. */
  search?: string;
}

export interface RepositoryConfig {
  url: string;
  branch: string;
  appPath: string;
  secretRef: string | null;
}

export interface EnvironmentVariable {
  key: string;
  value: string;
  isSensitive?: boolean;
  secretRef?: string;
  // System-managed entries are injected by the platform (e.g. LLM_PROVIDER_URL).
  // They are read-only and should be excluded from user-editable lists.
  isSystem?: boolean;
}

export interface FileMount {
  key: string;
  mountPath: string;
  value: string;
  isSensitive?: boolean;
  secretRef?: string;
}

export interface RuntimeConfiguration {
  language: string;
  languageVersion: string;
  runCommand?: string;
  env?: EnvironmentVariable[];
}

export interface RuntimeConfigurationWithoutEnv {
  language: string;
  languageVersion?: string;
  runCommand?: string;
}

export interface BuildpackConfig {
  language: string;
  languageVersion?: string;
  runCommand?: string;
}

export interface DockerConfig {
  dockerfilePath: string;
}

export interface BuildpackBuild {
  type: 'buildpack';
  buildpack: BuildpackConfig;
}

export interface DockerBuild {
  type: 'docker';
  docker: DockerConfig;
}

export type Build = BuildpackBuild | DockerBuild;

export interface CorsConfig {
  enabled?: boolean;
  allowOrigin?: string[];
  allowMethods?: string[];
  allowHeaders?: string[];
  allowCredentials?: boolean;
}

/** CORS for an A2A agent's public Agent Card route. Methods are always GET and OPTIONS. */
export interface AgentCardCorsConfig {
  /**
   * True when the card follows the agent's CORS. On a request it clears any override and the
   * other fields are ignored; on a response the other fields hold the effective values.
   */
  inherit?: boolean;
  enabled?: boolean;
  allowOrigin?: string[];
  allowHeaders?: string[];
  allowCredentials?: boolean;
}

export interface OAuthConfig {
  /** Token issuers the gateway accepts. */
  issuers?: string[];
  /** Accepted token audiences (aud claim). Empty disables audience validation. */
  audiences?: string[];
  /** Request header carrying the token. Defaults to "Authorization". */
  headerName?: string;
  /** Prefix before the token in the header value. Defaults to "Bearer". */
  authHeaderPrefix?: string;
  /** Forward the validated token header to the upstream service. Defaults to true. */
  forwardToken?: boolean;
}

export interface Configurations {
  env?: EnvironmentVariable[];
  files?: FileMount[];
  enableAutoInstrumentation?: boolean;
  instrumentationVersion?: string;
  enableApiKeySecurity?: boolean;
  enableOAuthSecurity?: boolean;
  corsConfig?: CorsConfig;
  oauthConfig?: OAuthConfig;
}

export interface EndpointSchema {
  content: string;
}

export interface SchemaPath {
  path: string;
}

export interface EndpointSpec {
  port: number; // 1 - 65535
  schema: SchemaPath;
  basePath: string;
}

export interface ErrorResponse {
  message: string;
  reason?: string;
  code: string;
  additionalData?: Record<string, unknown>;
}

// Masked, read-only view of a stored API key returned when listing an
// artifact's keys (LLM providers, MCP proxies). The plain key value is never
// returned — only the masked representation.
export interface APIKeyInfo {
  name: string;
  displayName?: string;
  maskedApiKey: string;
  status: string;
  createdAt: string;
  expiresAt?: string;
  /**
   * Set on a key ACP issued to an agent's model configuration: it is managed
   * from that configuration, and the key routes refuse to rotate or revoke it.
   */
  managedBy?: APIKeyManagedBy;
}

export interface APIKeyManagedBy {
  agentName: string;
  configurationName: string;
  /** The agent's project; set on model endpoint keys. */
  projectName?: string;
}

// Response shape for listing an artifact's API keys.
export interface ListAPIKeysResponse {
  keys: APIKeyInfo[];
}

// Common path parameters
export interface OrgPathParams {
  orgName: string | undefined;
}

export interface OrgProjPathParams extends OrgPathParams {
  projName: string | undefined;
}

export interface AgentPathParams extends OrgProjPathParams {
  agentName: string | undefined;
}

// Resource name generation
export type ResourceType = 'agent' | 'project' | 'environment';

export interface ResourceNameRequest {
  displayName: string;
  resourceType: ResourceType;
  projectName?: string; // Required if resourceType is 'agent'
}

export interface ResourceNameResponse {
  name: string;
  displayName: string;
  resourceType: ResourceType;
}

export interface GenerateResourceNamePathParams {
  orgName: string | undefined;
}

/**
 * Record fields every document carries. metadata.name is the resource's handle (the flat
 * body's `id`); the rest are server-owned and ignored on input.
 */
export interface DocumentMetadata {
  /** The resource's handle. */
  name: string;
  uid?: string;
  creationTimestamp?: string;
  /**
   * Free-form key-value pairs. A kind inside a project names it in ACP_PROJECT_ANNOTATION; a kind
   * under an agent also names the agent in ACP_AGENT_ANNOTATION.
   */
  annotations?: Record<string, string>;
}

/** Names the project a project-scoped document lives in; the value is the project's handle. */
export const ACP_PROJECT_ANNOTATION = "acp.choreolabs.com/project-id";

/** The annotations that place a document in a project. */
export const projectAnnotations = (project: string): Record<string, string> => ({
  [ACP_PROJECT_ANNOTATION]: project,
});

/**
 * Names the agent an agent-scoped document (AgentModelConfig, AgentMcpConfig) belongs to; the value
 * is the agent's handle (agentName in the request path, not its display name) and must match it.
 */
export const ACP_AGENT_ANNOTATION = "acp.choreolabs.com/agent";

/** The annotations that place a document in a project under an agent. */
export const agentAnnotations = (project: string, agent: string): Record<string, string> => ({
  [ACP_PROJECT_ANNOTATION]: project,
  [ACP_AGENT_ANNOTATION]: agent,
});

/** The project a document's metadata names, or "" when it names none. */
export const projectOf = (metadata: DocumentMetadata): string =>
  metadata.annotations?.[ACP_PROJECT_ANNOTATION] ?? "";

/**
 * Present on a resource a module manages, keeping it in sync with an outside system such as a
 * gateway: only the editable fields may change, it cannot be deleted, and an administrator may
 * detach it.
 */
export interface ManagedStatus {
  /** The managing module, e.g. "ai-gateway". */
  manager: string;
  managerDisplayName: string;
  /** Whether the managing module is on; the resource stays locked while it is off. */
  managerActive: boolean;
  /** Where the module got the resource, e.g. a gateway's name. */
  sourceLabel: string;
  /** The spec fields users may change, e.g. "description". */
  editableFields: string[];
}

/** The status of a document a module can manage. */
export interface ManagedDocumentStatus extends DocumentAudit {
  managed?: ManagedStatus;
}

/** Server-written facts every document's status may carry. Read only. */
export interface DocumentAudit {
  /** Who created the resource. */
  createdBy?: string;
  /** When the resource last changed. */
  updateTimestamp?: string;
}

/** The status of a kind that has nothing else to report. */
export type DocumentStatus = DocumentAudit;
