/**
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

import type { OrgPathParams } from "./common";

// Key managers: the OAuth2 authorization servers that issue tokens for an organization's
// applications (`/orgs/{orgName}/key-managers`). Not the gateways' identity providers.

/** How the platform authenticates to the identity server to register applications. */
export type KeyManagerAuthMethod = "client_credentials" | "basic" | "api_key";

/**
 * A key manager's type, as the API Portal's key manager type: the identity server product the
 * platform registers OAuth2 applications on (a type from the settings'
 * `keyManagerConfiguration`), or `provision`, whose applications are created in the identity
 * server and only recorded here.
 */
export type KeyManagerType = string;

/** The type of a key manager whose applications are created in the identity server. */
export const KEY_MANAGER_TYPE_PROVISION = "provision";

export type KeyManagerKeyPropertyType =
  | "string"
  | "string_list"
  | "uri"
  | "number"
  | "boolean"
  | "select"
  | "multiselect";

export interface KeyManagerOption {
  value: string;
  label: string;
}

/** One property an OAuth2 key on a key manager takes. */
export interface KeyManagerKeyProperty {
  /** The member name, an RFC 7591 client metadata name where one exists. */
  name: string;
  label: string;
  type: KeyManagerKeyPropertyType;
  description?: string;
  required: boolean;
  options?: KeyManagerOption[];
  /** Required only when another property holds, or includes, one of these values. */
  requiredWhen?: { property: string; anyOf: string[] };
  /** What the form starts with: a string, or a list for a multiselect. */
  default?: string | string[];
}

/**
 * A key manager type the platform registers applications on, from `keyManagerConfiguration` in
 * the settings.
 */
export interface KeyManagerConfiguration {
  type: KeyManagerType;
  displayName: string;
  /** The grants its applications can use, for `supportedGrantTypes`. */
  grantTypes: KeyManagerOption[];
}

/**
 * The credential the platform presents to register applications. Secrets are write-only: never
 * returned, and on update one left out keeps the stored value while `method` is unchanged.
 */
export interface KeyManagerProvisioningAuth {
  method: KeyManagerAuthMethod;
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

/** How the platform registers applications on a key manager. */
export interface KeyManagerProvisioning {
  registrationEndpoint: string;
  auth: KeyManagerProvisioningAuth;
  /** The grants its keys may choose; empty or left out allows every grant the type offers. */
  supportedGrantTypes?: string[];
}

/**
 * A key manager's settings, as create and update send them. Every type but `provision` sets
 * provisioning. `name` is the handle, fixed at creation; on update it must match the path.
 */
export interface KeyManagerRequest {
  name: string;
  displayName: string;
  description?: string;
  /** Fixed at creation. */
  type: KeyManagerType;
  tokenEndpoint: string;
  authorizationEndpoint?: string;
  /** The `iss` claim of its tokens, which a gateway trusts it by. */
  issuer?: string;
  /** Where the keys that sign its tokens are published. */
  jwksUri?: string;
  /** Whether a gateway skips TLS certificate verification when it fetches jwksUri. */
  jwksSkipTlsVerify?: boolean;
  provisioning?: KeyManagerProvisioning;
}

/** A key manager as the API serves it, without secrets. */
export interface KeyManager extends KeyManagerRequest {
  /** Whether a provisioning secret for `provisioning.auth.method` is stored. */
  credentialStored: boolean;
  /** What an OAuth2 key on this key manager takes, grants narrowed. */
  keyProperties: KeyManagerKeyProperty[];
  createdBy?: string;
  createdAt: string;
  updatedAt: string;
}

export interface KeyManagerListResponse {
  count: number;
  list: KeyManager[];
  pagination?: { limit: number; offset: number; total: number };
}

export interface KeyManagerDiscoveryRequest {
  url: string;
}

/** The issuer and endpoints the discovery document declares; one it doesn't declare is left out. */
export interface KeyManagerDiscoveryResponse {
  tokenEndpoint?: string;
  authorizationEndpoint?: string;
  registrationEndpoint?: string;
  issuer?: string;
  jwksUri?: string;
}

// Path params
export type ListKeyManagersPathParams = OrgPathParams;
export type CreateKeyManagerPathParams = OrgPathParams;
export type DiscoverKeyManagerEndpointsPathParams = OrgPathParams;

export interface KeyManagerPathParams extends OrgPathParams {
  keyManagerName: string | undefined;
}

export type GetKeyManagerPathParams = KeyManagerPathParams;
export type UpdateKeyManagerPathParams = KeyManagerPathParams;
export type DeleteKeyManagerPathParams = KeyManagerPathParams;
