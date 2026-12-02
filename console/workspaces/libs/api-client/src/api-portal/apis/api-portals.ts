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
  APIPortal,
  APIPortalConnectionCheck,
  APIPortalCreateRequest,
  APIPortalDocument,
  APIPortalDocumentList,
  APIPortalListResponse,
  APIPortalPathParams,
  APIPortalUpdateRequest,
  ListAPIPortalsPathParams,
  WebhookSecret,
  WebhookSecretCreateRequest,
  WebhookSecretPathParams,
  WebhookSecretVersionPathParams,
} from "@agent-management-platform/types";
import {
  encodeRequired,
  httpDELETE,
  httpGET,
  httpPOST,
  httpPUT,
  PORTAL_BASE,
} from "../../shared/utils";

const API_VERSION = "ai-control-plane.choreolabs.com/v1";

/** An organization has at most 20 portals; one page of this size holds them all. */
const PORTAL_PAGE_LIMIT = 100;

/** Turns an ApiPortal document into the flat shape the console works with. */
export function portalFromDocument(doc: APIPortalDocument): APIPortal {
  const { metadata, spec } = doc;
  return {
    id: metadata.uid ?? "",
    handle: metadata.name,
    name: spec.displayName ?? "",
    description: spec.description ?? "",
    url: spec.url ?? "",
    publicUrl: spec.publicUrl,
    orgHandle: spec.orgHandle ?? "",
    status: doc.status?.state ?? "pending",
    createdBy: metadata.createdBy ?? "",
    createdAt: metadata.creationTimestamp ?? "",
    updatedAt: metadata.updateTimestamp ?? "",
  };
}

export function portalListFromDocuments(list: APIPortalDocumentList): APIPortalListResponse {
  return { portals: list.list.map(portalFromDocument), count: list.count };
}

/** The document that registers a portal; metadata.name is its handle. */
export function documentFromPortalCreate(body: APIPortalCreateRequest): APIPortalDocument {
  const { handle, name, ...rest } = body;
  return {
    apiVersion: API_VERSION,
    kind: "ApiPortal",
    metadata: { name: handle },
    spec: { displayName: name, ...rest },
  };
}

/** The document that changes a portal; spec fields left out keep their stored values. */
export function documentFromPortalUpdate(
  portalHandle: string,
  body: APIPortalUpdateRequest,
): APIPortalDocument {
  const { name, ...rest } = body;
  return {
    apiVersion: API_VERSION,
    kind: "ApiPortal",
    metadata: { name: portalHandle },
    spec: { ...(name !== undefined ? { displayName: name } : {}), ...rest },
  };
}

export async function listAPIPortals(
  _params: ListAPIPortalsPathParams,
  getToken?: () => Promise<string>,
): Promise<APIPortalDocumentList> {
  const token = getToken ? await getToken() : undefined;
  const res = await httpGET(`${PORTAL_BASE}/api-portals`, {
    searchParams: { limit: String(PORTAL_PAGE_LIMIT) },
    token,
  });
  if (!res.ok) throw await res.json();
  return res.json();
}

function portalPath(params: APIPortalPathParams): string {
  const portal = encodeRequired(params.portalHandle, "portalHandle");
  return `${PORTAL_BASE}/api-portals/${portal}`;
}

export async function getAPIPortal(
  params: APIPortalPathParams,
  getToken?: () => Promise<string>,
): Promise<APIPortalDocument> {
  const token = getToken ? await getToken() : undefined;
  const res = await httpGET(portalPath(params), { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

export async function createAPIPortal(
  _params: ListAPIPortalsPathParams,
  body: APIPortalDocument,
  getToken?: () => Promise<string>,
): Promise<APIPortalDocument> {
  const token = getToken ? await getToken() : undefined;
  const res = await httpPOST(`${PORTAL_BASE}/api-portals`, body, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

export async function updateAPIPortal(
  params: APIPortalPathParams,
  body: APIPortalDocument,
  getToken?: () => Promise<string>,
): Promise<APIPortalDocument> {
  const token = getToken ? await getToken() : undefined;
  const res = await httpPUT(portalPath(params), body, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

/** Removes a portal registration; nothing changes on the portal. */
export async function deleteAPIPortal(
  params: APIPortalPathParams,
  getToken?: () => Promise<string>,
): Promise<void> {
  const token = getToken ? await getToken() : undefined;
  const res = await httpDELETE(portalPath(params), { token });
  if (!res.ok) throw await res.json();
}

/** Calls the portal once with its credential; nothing changes on the portal. */
export async function checkAPIPortalConnection(
  params: APIPortalPathParams,
  getToken?: () => Promise<string>,
): Promise<APIPortalConnectionCheck> {
  const token = getToken ? await getToken() : undefined;
  const res = await httpPOST(`${portalPath(params)}/check-connection`, {}, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}


/**
 * Runs a GET whose 404 means "there is none". httpGET throws on any non-OK
 * status before the body can be read, so the 404 is caught here.
 */
async function noneOn404<T>(get: () => Promise<T>): Promise<T | null> {
  try {
    return await get();
  } catch (err) {
    if ((err as { status?: unknown } | null)?.status === 404) return null;
    throw err;
  }
}

function webhookSecretPath(params: WebhookSecretPathParams): string {
  return `${PORTAL_BASE}/webhook-secrets/${encodeRequired(params.secretId, "secretId")}`;
}

/** A webhook secret (versions masked), or null when there is none by that id. */
export async function getWebhookSecret(
  params: WebhookSecretPathParams,
  getToken?: () => Promise<string>,
): Promise<WebhookSecret | null> {
  const token = getToken ? await getToken() : undefined;
  return noneOn404(async () => {
    const res = await httpGET(webhookSecretPath(params), { token });
    return res.json();
  });
}

/** Creates a webhook secret; the reply carries its value, once (`secret`). */
export async function createWebhookSecret(
  body: WebhookSecretCreateRequest,
  getToken?: () => Promise<string>,
): Promise<WebhookSecret> {
  const token = getToken ? await getToken() : undefined;
  const res = await httpPOST(`${PORTAL_BASE}/webhook-secrets`, body, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

/**
 * Adds a version to a webhook secret; older versions keep working. The reply
 * carries the new value, once.
 */
export async function rotateWebhookSecret(
  params: WebhookSecretPathParams,
  getToken?: () => Promise<string>,
): Promise<WebhookSecret> {
  const token = getToken ? await getToken() : undefined;
  const res = await httpPOST(`${webhookSecretPath(params)}/rotate`, {}, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

/** Deletes a webhook secret with all its versions; deliveries signed with it are refused after. */
export async function deleteWebhookSecret(
  params: WebhookSecretPathParams,
  getToken?: () => Promise<string>,
): Promise<void> {
  const token = getToken ? await getToken() : undefined;
  const res = await httpDELETE(webhookSecretPath(params), { token });
  if (!res.ok) throw await res.json();
}

/** Deletes one version of a webhook secret; the last one can't be deleted (409). */
export async function deleteWebhookSecretVersion(
  params: WebhookSecretVersionPathParams,
  getToken?: () => Promise<string>,
): Promise<void> {
  const token = getToken ? await getToken() : undefined;
  const res = await httpDELETE(`${webhookSecretPath(params)}/versions/${params.version}`, { token });
  if (!res.ok) throw await res.json();
}
