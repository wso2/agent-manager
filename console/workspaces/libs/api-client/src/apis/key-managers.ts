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
  CreateKeyManagerPathParams,
  DeleteKeyManagerPathParams,
  DiscoverKeyManagerEndpointsPathParams,
  GetKeyManagerPathParams,
  KeyManager,
  KeyManagerDiscoveryRequest,
  KeyManagerDiscoveryResponse,
  KeyManagerListResponse,
  KeyManagerRequest,
  ListKeyManagersPathParams,
  UpdateKeyManagerPathParams,
} from "@agent-management-platform/types";
import {
  encodeRequired,
  httpDELETE,
  httpGET,
  httpPOST,
  httpPUT,
  SERVICE_BASE,
} from "../utils";

const keyManagersPath = (orgName: string | undefined) =>
  `${SERVICE_BASE}/orgs/${encodeRequired(orgName, "orgName")}/key-managers`;

const keyManagerPath = (params: GetKeyManagerPathParams) =>
  `${keyManagersPath(params.orgName)}/${encodeRequired(params.keyManagerName, "keyManagerName")}`;

/** Every key manager in the organization: a list without a limit is not paged. */
export async function listKeyManagers(
  params: ListKeyManagersPathParams,
  getToken?: () => Promise<string>,
): Promise<KeyManagerListResponse> {
  const token = getToken ? await getToken() : undefined;
  const res = await httpGET(keyManagersPath(params.orgName), { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

export async function getKeyManager(
  params: GetKeyManagerPathParams,
  getToken?: () => Promise<string>,
): Promise<KeyManager> {
  const path = keyManagerPath(params);
  const token = getToken ? await getToken() : undefined;
  const res = await httpGET(path, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

export async function createKeyManager(
  params: CreateKeyManagerPathParams,
  body: KeyManagerRequest,
  getToken?: () => Promise<string>,
): Promise<KeyManager> {
  const path = keyManagersPath(params.orgName);
  const token = getToken ? await getToken() : undefined;
  const res = await httpPOST(path, body, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

/** Replaces the settings; `provisioning` or a secret left out keeps the stored one. */
export async function updateKeyManager(
  params: UpdateKeyManagerPathParams,
  body: KeyManagerRequest,
  getToken?: () => Promise<string>,
): Promise<KeyManager> {
  const path = keyManagerPath(params);
  const token = getToken ? await getToken() : undefined;
  const res = await httpPUT(path, body, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

export async function deleteKeyManager(
  params: DeleteKeyManagerPathParams,
  getToken?: () => Promise<string>,
): Promise<void> {
  const path = keyManagerPath(params);
  const token = getToken ? await getToken() : undefined;
  const res = await httpDELETE(path, { token });
  if (!res.ok) throw await res.json();
}

/** Reads the endpoints from an identity server's discovery document. Nothing is stored. */
export async function discoverKeyManagerEndpoints(
  params: DiscoverKeyManagerEndpointsPathParams,
  body: KeyManagerDiscoveryRequest,
  getToken?: () => Promise<string>,
): Promise<KeyManagerDiscoveryResponse> {
  const token = getToken ? await getToken() : undefined;
  const res = await httpPOST(`${keyManagersPath(params.orgName)}/discover`, body, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}
