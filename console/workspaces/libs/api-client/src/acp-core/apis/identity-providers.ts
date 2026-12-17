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
  CreateIdentityProviderPathParams,
  DeleteIdentityProviderPathParams,
  DiscoverIdentityProviderEndpointsPathParams,
  GetIdentityProviderPathParams,
  ListIdentityProvidersPathParams,
  IdentityProvider,
  IdentityProviderCreateRequest,
  IdentityProviderDiscoveryRequest,
  IdentityProviderDiscoveryResponse,
  IdentityProviderDocument,
  IdentityProviderDocumentList,
  IdentityProviderListResponse,
  IdentityProviderUpdateRequest,
  UpdateIdentityProviderPathParams,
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
const IDENTITY_PROVIDERS = `${SERVICE_BASE}/identity-providers`;
const API_VERSION = "ai-control-plane.choreolabs.com/v1" as const;
const KIND = "IdentityProvider" as const;

const identityProviderPath = (params: GetIdentityProviderPathParams) =>
  `${IDENTITY_PROVIDERS}/${encodeRequired(params.identityProviderId, "identityProviderId")}`;

/** The console's flat identity provider from its document. */
export function identityProviderFromDocument({
  metadata,
  spec,
  status,
}: IdentityProviderDocument): IdentityProvider {
  const p = spec.provisioning;
  const stored = status?.credentialStored ?? false;
  return {
    id: metadata.name,
    displayName: spec.displayName,
    description: spec.description,
    type: spec.type,
    tokenEndpoint: spec.tokenEndpoint,
    authorizationEndpoint: spec.authorizationEndpoint,
    issuer: spec.issuer,
    jwksUri: spec.jwksUri,
    jwksSkipTlsVerify: spec.jwksSkipTlsVerify,
    agentId: spec.agentId,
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

export function identityProviderListFromDocuments(
  list: IdentityProviderDocumentList,
): IdentityProviderListResponse {
  return { count: list.count, list: list.list.map(identityProviderFromDocument) };
}

/** The document for an identity provider; `name` is its handle. */
function documentFromIdentityProviderSpec(
  name: string,
  spec: IdentityProviderUpdateRequest,
): IdentityProviderDocument {
  return { apiVersion: API_VERSION, kind: KIND, metadata: { name }, spec };
}

export async function listIdentityProviders(
  _params: ListIdentityProvidersPathParams,
  getToken?: () => Promise<string>,
): Promise<IdentityProviderDocumentList> {
  const token = getToken ? await getToken() : undefined;
  const res = await httpGET(IDENTITY_PROVIDERS, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

export async function getIdentityProvider(
  params: GetIdentityProviderPathParams,
  getToken?: () => Promise<string>,
): Promise<IdentityProviderDocument> {
  const path = identityProviderPath(params);
  const token = getToken ? await getToken() : undefined;
  const res = await httpGET(path, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

export async function createIdentityProvider(
  _params: CreateIdentityProviderPathParams,
  body: IdentityProviderCreateRequest,
  getToken?: () => Promise<string>,
): Promise<IdentityProviderDocument> {
  const { id, ...spec } = body;
  const token = getToken ? await getToken() : undefined;
  const res = await httpPOST(IDENTITY_PROVIDERS, documentFromIdentityProviderSpec(id, spec), {
    token,
  });
  if (!res.ok) throw await res.json();
  return res.json();
}

/** Replaces the spec; `provisioning` left out keeps its stored value. */
export async function updateIdentityProvider(
  params: UpdateIdentityProviderPathParams,
  body: IdentityProviderUpdateRequest,
  getToken?: () => Promise<string>,
): Promise<IdentityProviderDocument> {
  const path = identityProviderPath(params); // throws without a identityProviderId
  const token = getToken ? await getToken() : undefined;
  const res = await httpPUT(path, documentFromIdentityProviderSpec(params.identityProviderId ?? "", body), { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

export async function deleteIdentityProvider(
  params: DeleteIdentityProviderPathParams,
  getToken?: () => Promise<string>,
): Promise<void> {
  const path = identityProviderPath(params);
  const token = getToken ? await getToken() : undefined;
  const res = await httpDELETE(path, { token });
  if (!res.ok) throw await res.json();
}

/** Reads the endpoints from an identity server's discovery document. Nothing is stored. */
export async function discoverIdentityProviderEndpoints(
  _params: DiscoverIdentityProviderEndpointsPathParams,
  body: IdentityProviderDiscoveryRequest,
  getToken?: () => Promise<string>,
): Promise<IdentityProviderDiscoveryResponse> {
  const token = getToken ? await getToken() : undefined;
  const res = await httpPOST(`${IDENTITY_PROVIDERS}/discover`, body, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}
