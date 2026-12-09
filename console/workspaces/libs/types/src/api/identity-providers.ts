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
export type IdpAuthMethod = "client_credentials" | "basic" | "api_key";

/**
 * An identity provider's type, as the API Portal's key manager type: the identity server
 * product the platform registers OAuth2 applications on (a type from the settings'
 * `identityProviderConfiguration`), or `provision`, whose applications are created in the
 * identity server and only recorded here.
 */
export type IdpType = string;

/** The type of an identity provider whose applications are created in the identity server. */
export const IDP_TYPE_PROVISION = "provision";

export type IdpKeyPropertyType =
  | "string"
  | "string_list"
  | "uri"
  | "number"
  | "boolean"
  | "select"
  | "multiselect";

export interface IdpOption {
  value: string;
  label: string;
}

/** One property an OAuth2 key on an identity provider takes. */
export interface IdpKeyProperty {
  /** The member name, an RFC 7591 client metadata name where one exists. */
  name: string;
  label: string;
  type: IdpKeyPropertyType;
  description?: string;
  required: boolean;
  options?: IdpOption[];
  /** Required only when another property holds, or includes, one of these values. */
  requiredWhen?: { property: string; anyOf: string[] };
  /** What the form starts with: a string, or a list for a multiselect. */
  default?: string | string[];
}

/**
 * An identity provider type the platform registers applications on, from
 * `identityProviderConfiguration` in the settings.
 */
export interface IdpConfiguration {
  type: IdpType;
  displayName: string;
  /** The grants its applications can use, for `supportedGrantTypes`. */
  grantTypes: IdpOption[];
}

/** How the platform registers applications on an identity provider, without its secret. */
export interface IdpProvisioning {
  registrationEndpoint: string;
  authMethod: IdpAuthMethod;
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

export interface Idp {
  id: string;
  displayName: string;
  description?: string;
  /** Fixed at creation. */
  type: IdpType;
  tokenEndpoint: string;
  authorizationEndpoint?: string;
  provisioning?: IdpProvisioning;
  /** What an OAuth2 key on this identity provider takes, grants narrowed. */
  keyProperties: IdpKeyProperty[];
  createdBy?: string;
  createdAt?: string;
  updatedAt?: string;
}

export interface IdpListResponse {
  count: number;
  list: Idp[];
}

/**
 * The credential the platform presents to register applications. Secrets are
 * write-only: on update, one left out keeps the stored value while `method`
 * is unchanged.
 */
export interface IdpProvisioningAuthRequest {
  method: IdpAuthMethod;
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

export interface IdpProvisioningRequest {
  registrationEndpoint: string;
  auth: IdpProvisioningAuthRequest;
  supportedGrantTypes?: string[];
}

/**
 * An identity provider's spec. Every type but `provision` sets provisioning. On update,
 * provisioning left out keeps its stored value.
 */
export interface IdpSpec {
  displayName: string;
  description?: string;
  type: IdpType;
  tokenEndpoint: string;
  authorizationEndpoint?: string;
  provisioning?: IdpProvisioningRequest;
}

/** `id` is the identity provider's handle, its document's metadata.name. */
export interface IdpCreateRequest extends IdpSpec {
  id: string;
}

export type IdpUpdateRequest = IdpSpec;

/** Server-populated: whether a provisioning secret is stored, and the key form. */
export interface IdpStatus extends DocumentAudit {
  credentialStored: boolean;
  keyProperties: IdpKeyProperty[];
}

/** An identity provider as the API serves it; metadata.name is its handle. */
export interface IdpDocument {
  apiVersion: "ai-control-plane.choreolabs.com/v1";
  kind: "IdentityProvider";
  metadata: DocumentMetadata;
  /** Served without secrets; sent with the ones being set. */
  spec: IdpSpec;
  status?: IdpStatus;
}

export interface IdpDocumentList {
  count: number;
  list: IdpDocument[];
}

export interface IdpDiscoveryRequest {
  url: string;
}

/** The endpoints the discovery document declares; one it doesn't declare is left out. */
export interface IdpDiscoveryResponse {
  tokenEndpoint?: string;
  authorizationEndpoint?: string;
  registrationEndpoint?: string;
}

// Path params
export type ListIdpsPathParams = OrgPathParams;
export type CreateIdpPathParams = OrgPathParams;
export type DiscoverIdpEndpointsPathParams = OrgPathParams;

export interface IdpPathParams extends OrgPathParams {
  idpId: string | undefined;
}

export type GetIdpPathParams = IdpPathParams;
export type UpdateIdpPathParams = IdpPathParams;
export type DeleteIdpPathParams = IdpPathParams;
