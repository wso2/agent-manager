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

import type {
  CreateOAuth2KeyPathParams,
  DeleteOAuth2KeyPathParams,
  GenerateOAuth2KeyTokenPathParams,
  GetOAuth2KeyPathParams,
  ListOAuth2KeysPathParams,
  OAuth2Key,
  OAuth2KeyListQuery,
  OAuth2KeyListResponse,
  OAuth2KeyRequest,
  OAuth2KeyTokenRequest,
  OAuth2KeyTokenResponse,
  UpdateOAuth2KeyPathParams,
} from "@agent-management-platform/types";
import {
  encodeRequired,
  httpDELETE,
  httpGET,
  httpPOST,
  httpPUT,
  SERVICE_BASE,
} from "../utils";

const oauth2KeysPath = (orgName: string | undefined) =>
  `${SERVICE_BASE}/orgs/${encodeRequired(orgName, "orgName")}/oauth2-keys`;

const oauth2KeyPath = (params: GetOAuth2KeyPathParams) =>
  `${oauth2KeysPath(params.orgName)}/${encodeRequired(params.keyName, "keyName")}`;

export async function listOAuth2Keys(
  params: ListOAuth2KeysPathParams,
  getToken?: () => Promise<string>,
  query: OAuth2KeyListQuery = {},
): Promise<OAuth2KeyListResponse> {
  const path = oauth2KeysPath(params.orgName);
  const searchParams: Record<string, string> = {};
  if (query.keyManager) searchParams.keyManager = query.keyManager;
  if (query.limit !== undefined) searchParams.limit = String(query.limit);
  if (query.offset !== undefined) searchParams.offset = String(query.offset);
  const token = getToken ? await getToken() : undefined;
  const res = await httpGET(path, { searchParams, token });
  if (!res.ok) throw await res.json();
  return res.json();
}

/** The key with its properties read back from the key manager. */
export async function getOAuth2Key(
  params: GetOAuth2KeyPathParams,
  getToken?: () => Promise<string>,
): Promise<OAuth2Key> {
  const path = oauth2KeyPath(params);
  const token = getToken ? await getToken() : undefined;
  const res = await httpGET(path, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

/** The response is the only one that carries the consumer secret. */
export async function createOAuth2Key(
  params: CreateOAuth2KeyPathParams,
  body: OAuth2KeyRequest,
  getToken?: () => Promise<string>,
): Promise<OAuth2Key> {
  const path = oauth2KeysPath(params.orgName);
  const token = getToken ? await getToken() : undefined;
  const res = await httpPOST(path, body, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

/** Replaces the client's properties at the key manager. */
export async function updateOAuth2Key(
  params: UpdateOAuth2KeyPathParams,
  body: OAuth2KeyRequest,
  getToken?: () => Promise<string>,
): Promise<OAuth2Key> {
  const path = oauth2KeyPath(params);
  const token = getToken ? await getToken() : undefined;
  const res = await httpPUT(path, body, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

/** Deletes the client at the key manager, then the key; `keepClient` deletes only the key. */
export async function deleteOAuth2Key(
  params: DeleteOAuth2KeyPathParams,
  getToken?: () => Promise<string>,
): Promise<void> {
  const path = oauth2KeyPath(params);
  const token = getToken ? await getToken() : undefined;
  const searchParams: Record<string, string> = params.keepClient ? { keepClient: "true" } : {};
  const res = await httpDELETE(path, { searchParams, token });
  if (!res.ok) throw await res.json();
}

export async function generateOAuth2KeyToken(
  params: GenerateOAuth2KeyTokenPathParams,
  body: OAuth2KeyTokenRequest,
  getToken?: () => Promise<string>,
): Promise<OAuth2KeyTokenResponse> {
  const path = `${oauth2KeyPath(params)}/token`;
  const token = getToken ? await getToken() : undefined;
  const res = await httpPOST(path, body, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}
