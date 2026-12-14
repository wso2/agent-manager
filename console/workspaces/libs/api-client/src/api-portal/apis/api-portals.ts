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
  PortalWebhookSecretParams,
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
  SERVICE_BASE,
} from "../../shared/utils";

const API_VERSION = "ai-control-plane.choreolabs.com/v1";

/** The page asked for when the caller names none: the largest the API serves. */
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
    status: doc.status?.state ?? "pending",
    createdBy: doc.status?.createdBy ?? "",
    createdAt: metadata.creationTimestamp ?? "",
    updatedAt: doc.status?.updateTimestamp ?? "",
  };
}

export function portalListFromDocuments(list: APIPortalDocumentList): APIPortalListResponse {
  return {
    portals: list.list.map(portalFromDocument),
    count: list.count,
    total: list.pagination?.total ?? list.count,
  };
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
  params: ListAPIPortalsPathParams,
  getToken?: () => Promise<string>,
): Promise<APIPortalDocumentList> {
  const token = getToken ? await getToken() : undefined;
  const query = params.query?.trim();
  const res = await httpGET(`${SERVICE_BASE}/api-portals`, {
    searchParams: {
      limit: String(params.limit ?? PORTAL_PAGE_LIMIT),
      ...(params.offset ? { offset: String(params.offset) } : {}),
      ...(query ? { query } : {}),
      ...(params.sortBy ? { sortBy: params.sortBy } : {}),
      ...(params.sortOrder ? { sortOrder: params.sortOrder } : {}),
    },
    token,
  });
  if (!res.ok) throw await res.json();
  return res.json();
}

function portalPath(params: APIPortalPathParams): string {
  const portal = encodeRequired(params.portalHandle, "portalHandle");
  return `${SERVICE_BASE}/api-portals/${portal}`;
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
  const res = await httpPOST(`${SERVICE_BASE}/api-portals`, body, { token });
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

function webhookSecretPath(params: WebhookSecretPathParams): string {
  return `${SERVICE_BASE}/webhook-secrets/${encodeRequired(params.secretId, "secretId")}`;
}

/**
 * An API portal's webhook secret (versions masked): the one created with the portal's
 * id as its referenceId, or null when there is none. A secret made for anything else
 * isn't the portal's, even when its id is the portal's handle. Should there be more
 * than one, the newest is the portal's.
 */
export async function getPortalWebhookSecret(
  params: PortalWebhookSecretParams,
  getToken?: () => Promise<string>,
): Promise<WebhookSecret | null> {
  if (!params.portalId) throw new Error("Missing required parameter: portalId");
  const token = getToken ? await getToken() : undefined;
  const res = await httpGET(`${SERVICE_BASE}/webhook-secrets`, {
    searchParams: { referenceId: params.portalId },
    token,
  });
  if (!res.ok) throw await res.json();
  const { list = [] } = (await res.json()) as { list?: WebhookSecret[] };
  // Compared as instants: the server trims trailing zeros from the fraction, so the
  // strings differ in length and don't sort as text.
  return list.reduce<WebhookSecret | null>(
    (newest, s) =>
      (!newest || Date.parse(s.createdAt) > Date.parse(newest.createdAt) ? s : newest),
    null,
  );
}

/** Creates a webhook secret; the reply carries its value, once (`secret`). */
export async function createWebhookSecret(
  body: WebhookSecretCreateRequest,
  getToken?: () => Promise<string>,
): Promise<WebhookSecret> {
  const token = getToken ? await getToken() : undefined;
  const res = await httpPOST(`${SERVICE_BASE}/webhook-secrets`, body, { token });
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

/** What the console says for the portal errors the server names by code: the API calls
 * them API portals, the console AI Hubs. Undefined for any other error. */
const PORTAL_ERROR_MESSAGES: Record<string, string> = {
  API_PORTAL_NOT_FOUND: "This AI Hub doesn't exist. It may have been removed.",
  API_PORTAL_EXISTS: "An AI Hub with this handle already exists. Choose another handle.",
  API_PORTAL_URL_TAKEN: "This portal is already added as an AI Hub in this organization.",
  API_PORTAL_NOT_ACTIVE: "This AI Hub isn't active yet.",
  API_PORTAL_UNAVAILABLE:
    "The AI Hub couldn't be reached, or it refused the Portal Access Key. Check the URL and the key.",
  CONFLICT: "This AI Hub was changed at the same time. Reload the page and try again.",
};

export function apiPortalErrorMessage(error: unknown): string | undefined {
  const e = error as { code?: unknown; body?: { code?: unknown } } | null;
  const code = e?.body?.code ?? e?.code;
  return typeof code === "string" ? PORTAL_ERROR_MESSAGES[code] : undefined;
}
