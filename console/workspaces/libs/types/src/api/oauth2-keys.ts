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

// OAuth2 keys: OAuth2 clients registered on, or recorded for, an organization's key managers
// (`/orgs/{orgName}/oauth2-keys`).

/**
 * Create and update body. `name` and `keyManager` are fixed at creation; on update they must
 * match the key's.
 */
export interface OAuth2KeyRequest {
  /** The key's handle, unique in the organization. */
  name: string;
  /** The name of the key manager the client is on. */
  keyManager: string;
  /** The values for the key manager's `keyProperties`. */
  properties?: Record<string, unknown>;
}

export interface OAuth2Key extends OAuth2KeyRequest {
  /** The client's name at the key manager, from `client_name`. */
  displayName: string;
  keyManagerDisplayName: string;
  /** The client's client ID at the key manager. */
  consumerKey: string;
  /** Only in the response that registered the client. It is not stored. */
  consumerSecret?: string;
  /** When the consumer secret expires (ISO 8601), beside it; absent when it never expires. */
  consumerSecretExpiresAt?: string;
  /** Returned when the key is created, updated or read. */
  tokenEndpoint?: string;
  createdBy?: string;
  createdAt: string;
  updatedAt: string;
}

export interface OAuth2KeyListResponse {
  count: number;
  /** Properties are left out of a list: only a read of one key fetches them. */
  list: OAuth2Key[];
  pagination?: { limit: number; offset: number; total: number };
}

/** List options; a limit left out lists every key. */
export interface OAuth2KeyListQuery {
  /** Only keys on this key manager. */
  keyManager?: string;
  limit?: number;
  offset?: number;
}

/** The consumer secret is used for this request only and never stored. */
export interface OAuth2KeyTokenRequest {
  consumerSecret: string;
  scopes?: string[];
  /** RFC 8707 resource indicators: absolute URIs of the APIs the token is for. */
  resources?: string[];
  /** Requested lifetime in seconds. A key manager may ignore it. */
  validityPeriod?: number;
}

export interface OAuth2KeyTokenResponse {
  accessToken: string;
  tokenType: string;
  /** Lifetime in seconds; 0 when the key manager did not say. */
  expiresIn: number;
  /**
   * The scopes granted, which may be narrower than those requested. When `scopesReported` is
   * false the key manager did not name them, and they are those requested (RFC 6749 §5.1).
   */
  scopes: string[];
  /** Whether the key manager's token response named the granted scopes. */
  scopesReported: boolean;
}

// Path params
export type ListOAuth2KeysPathParams = OrgPathParams;
export type CreateOAuth2KeyPathParams = OrgPathParams;

export interface OAuth2KeyPathParams extends OrgPathParams {
  keyName: string | undefined;
}

export type GetOAuth2KeyPathParams = OAuth2KeyPathParams;
export type UpdateOAuth2KeyPathParams = OAuth2KeyPathParams;
export interface DeleteOAuth2KeyPathParams extends OAuth2KeyPathParams {
  /** Delete only the platform's record, leaving the client at the key manager. */
  keepClient?: boolean;
}
export type GenerateOAuth2KeyTokenPathParams = OAuth2KeyPathParams;
