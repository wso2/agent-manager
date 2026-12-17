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

import type { DocumentAudit, DocumentMetadata, OrgPathParams } from "./common";

// Identity providers: the OAuth2 authorization servers that issue tokens for an
// organization's applications (`/identity-providers`, served as IdentityProvider
// documents). The console works on the flat shapes below; the api-client converts at
// the edge.

/** How the platform authenticates to the identity server to register applications. */
export type IdentityProviderAuthMethod = "client_credentials" | "basic" | "api_key";

/**
 * An identity provider's type, as the API Portal's key manager type: the identity server
 * product the platform registers OAuth2 applications on (a type from the settings'
 * `identityProviderConfiguration`), or `provision`, whose applications are created in the
 * identity server and only recorded here.
 */
export type IdentityProviderType = string;

/** The type of an identity provider whose applications are created in the identity server. */
export const IDENTITY_PROVIDER_TYPE_PROVISION = "provision";

export type IdentityProviderKeyPropertyType =
  | "string"
  | "string_list"
  | "uri"
  | "number"
  | "boolean"
  | "select"
  | "multiselect";

export interface IdentityProviderOption {
  value: string;
  label: string;
}

/** One property an OAuth2 key on an identity provider takes. */
export interface IdentityProviderKeyProperty {
  /** The member name, an RFC 7591 client metadata name where one exists. */
  name: string;
  label: string;
  type: IdentityProviderKeyPropertyType;
  description?: string;
  required: boolean;
  options?: IdentityProviderOption[];
  /** Required only when another property holds, or includes, one of these values. */
  requiredWhen?: { property: string; anyOf: string[] };
  /** What the form starts with: a string, or a list for a multiselect. */
  default?: string | string[];
}

/**
 * An identity provider type the platform registers applications on, from
 * `identityProviderConfiguration` in the settings.
 */
export interface IdentityProviderConfiguration {
  type: IdentityProviderType;
  displayName: string;
  /** The grants its applications can use, for `supportedGrantTypes`. */
  grantTypes: IdentityProviderOption[];
}

/** How the platform registers applications on an identity provider, without its secret. */
export interface IdentityProviderProvisioning {
  registrationEndpoint: string;
  authMethod: IdentityProviderAuthMethod;
  clientId?: string;
  scopes?: string[];
  resource?: string;
  username?: string;
  headerName?: string;
  scheme?: string;
  /** The grants its keys may choose; empty allows every grant the provider offers. */
  supportedGrantTypes: string[];
  hasClientSecret: boolean;
  hasPassword: boolean;
  hasApiKey: boolean;
}

/**
 * Whether agents take their identity from an identity provider, and the claims that
 * name an agent in its tokens (`oid` and `tid` for Microsoft Entra ID). `claims` is
 * required when enabled and left out otherwise.
 */
export interface IdentityProviderAgentId {
  enabled: boolean;
  claims?: string[];
}

export interface IdentityProvider {
  id: string;
  displayName: string;
  description?: string;
  /** Fixed at creation. */
  type: IdentityProviderType;
  tokenEndpoint: string;
  authorizationEndpoint?: string;
  /** The `iss` claim of its tokens, which a gateway trusts it by. */
  issuer?: string;
  /** Where the keys that sign its tokens are published. */
  jwksUri?: string;
  /** Whether a gateway skips TLS certificate verification when it fetches jwksUri. */
  jwksSkipTlsVerify?: boolean;
  /** Left out when agents do not take their identity from it. */
  agentId?: IdentityProviderAgentId;
  provisioning?: IdentityProviderProvisioning;
  /** What an OAuth2 key on this identity provider takes, grants narrowed. */
  keyProperties: IdentityProviderKeyProperty[];
  createdBy?: string;
  createdAt?: string;
  updatedAt?: string;
}

export interface IdentityProviderListResponse {
  count: number;
  list: IdentityProvider[];
}

/**
 * The credential the platform presents to register applications. Secrets are
 * write-only: on update, one left out keeps the stored value while `method`
 * is unchanged.
 */
export interface IdentityProviderProvisioningAuthRequest {
  method: IdentityProviderAuthMethod;
  clientId?: string;
  clientSecret?: string;
  scopes?: string[];
  resource?: string;
  username?: string;
  password?: string;
  headerName?: string;
  scheme?: string;
  apiKey?: string;
}

export interface IdentityProviderProvisioningRequest {
  registrationEndpoint: string;
  auth: IdentityProviderProvisioningAuthRequest;
  supportedGrantTypes?: string[];
}

/**
 * An identity provider's spec. Every type but `provision` sets provisioning. On update,
 * provisioning left out keeps its stored value.
 */
export interface IdentityProviderSpec {
  displayName: string;
  description?: string;
  type: IdentityProviderType;
  tokenEndpoint: string;
  authorizationEndpoint?: string;
  /** The `iss` claim of its tokens, which a gateway trusts it by. */
  issuer?: string;
  /** Where the keys that sign its tokens are published. */
  jwksUri?: string;
  /** Whether a gateway skips TLS certificate verification when it fetches jwksUri. */
  jwksSkipTlsVerify?: boolean;
  /** Left out when agents do not take their identity from it. */
  agentId?: IdentityProviderAgentId;
  provisioning?: IdentityProviderProvisioningRequest;
}

/** `id` is the identity provider's handle, its document's metadata.name. */
export interface IdentityProviderCreateRequest extends IdentityProviderSpec {
  id: string;
}

export type IdentityProviderUpdateRequest = IdentityProviderSpec;

/** Server-populated: whether a provisioning secret is stored, and the key form. */
export interface IdentityProviderStatus extends DocumentAudit {
  credentialStored: boolean;
  keyProperties: IdentityProviderKeyProperty[];
}

/** An identity provider as the API serves it; metadata.name is its handle. */
export interface IdentityProviderDocument {
  apiVersion: "ai-control-plane.choreolabs.com/v1";
  kind: "IdentityProvider";
  metadata: DocumentMetadata;
  /** Served without secrets; sent with the ones being set. */
  spec: IdentityProviderSpec;
  status?: IdentityProviderStatus;
}

export interface IdentityProviderDocumentList {
  count: number;
  list: IdentityProviderDocument[];
}

export interface IdentityProviderDiscoveryRequest {
  url: string;
}

/** The issuer and endpoints the discovery document declares; one it doesn't declare is left out. */
export interface IdentityProviderDiscoveryResponse {
  tokenEndpoint?: string;
  authorizationEndpoint?: string;
  registrationEndpoint?: string;
  issuer?: string;
  jwksUri?: string;
}

// Path params
export type ListIdentityProvidersPathParams = OrgPathParams;
export type CreateIdentityProviderPathParams = OrgPathParams;
export type DiscoverIdentityProviderEndpointsPathParams = OrgPathParams;

export interface IdentityProviderPathParams extends OrgPathParams {
  identityProviderId: string | undefined;
}

export type GetIdentityProviderPathParams = IdentityProviderPathParams;
export type UpdateIdentityProviderPathParams = IdentityProviderPathParams;
export type DeleteIdentityProviderPathParams = IdentityProviderPathParams;
