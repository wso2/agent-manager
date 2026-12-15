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

import type {
  CreateOAuth2KeyPathParams,
  DeleteOAuth2KeyPathParams,
  GenerateOAuth2KeyTokenPathParams,
  GetOAuth2KeyPathParams,
  ListOAuth2KeysPathParams,
  OAuth2Key,
  OAuth2KeyCreateRequest,
  OAuth2KeyListQuery,
  OAuth2KeyDocument,
  OAuth2KeyDocumentList,
  OAuth2KeyListResponse,
  OAuth2KeyTokenRequest,
  OAuth2KeyTokenResponse,
  OAuth2KeyUpdateRequest,
  UpdateOAuth2KeyPathParams,
} from "@agent-management-platform/types";
import {
  encodeRequired,
  httpDELETE,
  httpGET,
  httpPOST,
  httpPUT,
  SERVICE_BASE,
} from "../../shared/utils";

// The organization comes from the access token; `orgName` in the params only keys the cache.
const OAUTH2_KEYS = `${SERVICE_BASE}/oauth2-keys`;
const API_VERSION = "ai-control-plane.choreolabs.com/v1" as const;
const KIND = "OAuth2Key" as const;

const oauth2KeyPath = (params: GetOAuth2KeyPathParams) =>
  `${OAUTH2_KEYS}/${encodeRequired(params.keyId, "keyId")}`;

/** The console's flat OAuth2 key from its document. */
export function oauth2KeyFromDocument({ metadata, spec, status }: OAuth2KeyDocument): OAuth2Key {
  return {
    id: metadata.name,
    displayName: status?.displayName ?? metadata.name,
    identityProviderId: spec.identityProvider,
    identityProviderDisplayName: status?.identityProviderDisplayName ?? spec.identityProvider,
    consumerKey: status?.consumerKey ?? "",
    consumerSecret: status?.consumerSecret,
    consumerSecretExpiresAt: status?.consumerSecretExpiresAt,
    tokenEndpoint: status?.tokenEndpoint,
    properties: spec.properties,
    createdBy: status?.createdBy,
    createdAt: metadata.creationTimestamp,
    updatedAt: status?.updateTimestamp,
  };
}

export function oauth2KeyListFromDocuments(list: OAuth2KeyDocumentList): OAuth2KeyListResponse {
  return { count: list.count, list: list.list.map(oauth2KeyFromDocument) };
}

export async function listOAuth2Keys(
  _params: ListOAuth2KeysPathParams,
  getToken?: () => Promise<string>,
  query: OAuth2KeyListQuery = {},
): Promise<OAuth2KeyDocumentList> {
  const searchParams: Record<string, string> = {};
  if (query.identityProviderId) searchParams.identityProvider = query.identityProviderId;
  if (query.limit !== undefined) searchParams.limit = String(query.limit);
  if (query.offset !== undefined) searchParams.offset = String(query.offset);
  const token = getToken ? await getToken() : undefined;
  const res = await httpGET(OAUTH2_KEYS, { searchParams, token });
  if (!res.ok) throw await res.json();
  return res.json();
}

/** The key with its properties read back from the identity provider. */
export async function getOAuth2Key(
  params: GetOAuth2KeyPathParams,
  getToken?: () => Promise<string>,
): Promise<OAuth2KeyDocument> {
  const token = getToken ? await getToken() : undefined;
  const res = await httpGET(oauth2KeyPath(params), { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

/** The response is the only one that carries the consumer secret, in `status.consumerSecret`. */
export async function createOAuth2Key(
  _params: CreateOAuth2KeyPathParams,
  body: OAuth2KeyCreateRequest,
  getToken?: () => Promise<string>,
): Promise<OAuth2KeyDocument> {
  const doc: OAuth2KeyDocument = {
    apiVersion: API_VERSION,
    kind: KIND,
    metadata: { name: body.id },
    spec: { identityProvider: body.identityProviderId, properties: body.properties },
  };
  const token = getToken ? await getToken() : undefined;
  const res = await httpPOST(OAUTH2_KEYS, doc, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

/** Replaces the client's properties at the identity provider. */
export async function updateOAuth2Key(
  params: UpdateOAuth2KeyPathParams,
  body: OAuth2KeyUpdateRequest,
  getToken?: () => Promise<string>,
): Promise<OAuth2KeyDocument> {
  const path = oauth2KeyPath(params); // throws without a keyId
  const doc: OAuth2KeyDocument = {
    apiVersion: API_VERSION,
    kind: KIND,
    metadata: { name: params.keyId ?? "" },
    spec: { identityProvider: body.identityProviderId, properties: body.properties },
  };
  const token = getToken ? await getToken() : undefined;
  const res = await httpPUT(path, doc, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

export async function deleteOAuth2Key(
  params: DeleteOAuth2KeyPathParams,
  getToken?: () => Promise<string>,
): Promise<void> {
  const token = getToken ? await getToken() : undefined;
  const searchParams: Record<string, string> = params.keepClient ? { keepClient: "true" } : {};
  const res = await httpDELETE(oauth2KeyPath(params), { searchParams, token });
  if (!res.ok) throw await res.json();
}

export async function generateOAuth2KeyToken(
  params: GenerateOAuth2KeyTokenPathParams,
  body: OAuth2KeyTokenRequest,
  getToken?: () => Promise<string>,
): Promise<OAuth2KeyTokenResponse> {
  const token = getToken ? await getToken() : undefined;
  const res = await httpPOST(`${oauth2KeyPath(params)}/token`, body, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}
