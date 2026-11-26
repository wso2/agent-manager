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
  CreateIdpPathParams,
  DeleteIdpPathParams,
  DiscoverIdpEndpointsPathParams,
  GetIdpPathParams,
  ListIdpsPathParams,
  Idp,
  IdpCreateRequest,
  IdpDiscoveryRequest,
  IdpDiscoveryResponse,
  IdpDocument,
  IdpDocumentList,
  IdpListResponse,
  IdpUpdateRequest,
  UpdateIdpPathParams,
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
const IDPS = `${SERVICE_BASE}/identity-providers`;
const API_VERSION = "ai-control-plane.choreolabs.com/v1" as const;
const KIND = "IdentityProvider" as const;

const idpPath = (params: GetIdpPathParams) =>
  `${IDPS}/${encodeRequired(params.idpId, "idpId")}`;

/** The console's flat identity provider from its document. */
export function idpFromDocument({ metadata, spec, status }: IdpDocument): Idp {
  const p = spec.provisioning;
  const stored = status?.credentialStored ?? false;
  return {
    id: metadata.name,
    displayName: spec.displayName,
    description: spec.description,
    type: spec.type,
    tokenEndpoint: spec.tokenEndpoint,
    authorizationEndpoint: spec.authorizationEndpoint,
    keyProperties: status?.keyProperties ?? [],
    provisioning: p && {
      registrationEndpoint: p.registrationEndpoint,
      supportedGrantTypes: p.supportedGrantTypes ?? [],
      authMethod: p.auth.method,
      clientId: p.auth.clientId,
      scopes: p.auth.scopes,
      resource: p.auth.resource,
      username: p.auth.username,
      headerName: p.auth.headerName,
      scheme: p.auth.scheme,
      hasClientSecret: stored && p.auth.method === "client_credentials",
      hasPassword: stored && p.auth.method === "basic",
      hasApiKey: stored && p.auth.method === "api_key",
    },
    createdBy: status?.createdBy,
    createdAt: metadata.creationTimestamp,
    updatedAt: status?.updateTimestamp,
  };
}

export function idpListFromDocuments(list: IdpDocumentList): IdpListResponse {
  return { count: list.count, list: list.list.map(idpFromDocument) };
}

/** The document for an identity provider; `name` is its handle. */
function documentFromIdpSpec(
  name: string,
  spec: IdpUpdateRequest,
): IdpDocument {
  return { apiVersion: API_VERSION, kind: KIND, metadata: { name }, spec };
}

export async function listIdps(
  _params: ListIdpsPathParams,
  getToken?: () => Promise<string>,
): Promise<IdpDocumentList> {
  const token = getToken ? await getToken() : undefined;
  const res = await httpGET(IDPS, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

export async function getIdp(
  params: GetIdpPathParams,
  getToken?: () => Promise<string>,
): Promise<IdpDocument> {
  const path = idpPath(params);
  const token = getToken ? await getToken() : undefined;
  const res = await httpGET(path, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

export async function createIdp(
  _params: CreateIdpPathParams,
  body: IdpCreateRequest,
  getToken?: () => Promise<string>,
): Promise<IdpDocument> {
  const { id, ...spec } = body;
  const token = getToken ? await getToken() : undefined;
  const res = await httpPOST(IDPS, documentFromIdpSpec(id, spec), { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

/** Replaces the spec; `provisioning` left out keeps its stored value. */
export async function updateIdp(
  params: UpdateIdpPathParams,
  body: IdpUpdateRequest,
  getToken?: () => Promise<string>,
): Promise<IdpDocument> {
  const path = idpPath(params); // throws without a idpId
  const token = getToken ? await getToken() : undefined;
  const res = await httpPUT(path, documentFromIdpSpec(params.idpId ?? "", body), { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

export async function deleteIdp(
  params: DeleteIdpPathParams,
  getToken?: () => Promise<string>,
): Promise<void> {
  const path = idpPath(params);
  const token = getToken ? await getToken() : undefined;
  const res = await httpDELETE(path, { token });
  if (!res.ok) throw await res.json();
}

/** Reads the endpoints from an identity server's discovery document. Nothing is stored. */
export async function discoverIdpEndpoints(
  _params: DiscoverIdpEndpointsPathParams,
  body: IdpDiscoveryRequest,
  getToken?: () => Promise<string>,
): Promise<IdpDiscoveryResponse> {
  const token = getToken ? await getToken() : undefined;
  const res = await httpPOST(`${IDPS}/discover`, body, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}
