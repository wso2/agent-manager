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
  ConnectObservabilityPlaneRequest,
  ObservabilityPlane,
  ObservabilityPlaneCredential,
  ObservabilityPlaneDocument,
  ObservabilityPlaneJoinCode,
} from "@agent-management-platform/types";
import { httpDELETE, httpGET, httpPOST, SERVICE_BASE } from "../../shared/utils";

const PLANE_PATH = `${SERVICE_BASE}/observability/plane`;

/** A plane and its credential as the API answers them. */
interface PlaneCredentialDocument {
  plane: ObservabilityPlaneDocument;
  credential: string;
}

/** The plane a document holds, as the console shows it. */
export function planeFromDocument(doc: ObservabilityPlaneDocument): ObservabilityPlane {
  const { metadata, spec, status } = doc;
  return {
    ...spec,
    id: metadata?.uid ?? metadata?.name ?? "",
    connectedAt: metadata?.creationTimestamp ?? "",
    owner: status?.owner ?? false,
    serving: status?.serving ?? false,
    connected: status?.connected ?? false,
    credentialId: status?.credentialId,
    connectedBy: status?.connectedBy,
    firstOpenedAt: status?.firstOpenedAt,
    lastSeenAt: status?.lastSeenAt,
    report: status?.report,
    organizations: status?.organizations,
  };
}

/** A plane and its credential, as the console shows them. */
function credentialFromDocument(doc: PlaneCredentialDocument): ObservabilityPlaneCredential {
  return { plane: planeFromDocument(doc.plane), credential: doc.credential };
}

/** The plane the caller's organization connected or joined; a 404 means it has none. */
export async function getObservabilityPlane(
  getToken?: () => Promise<string>,
): Promise<ObservabilityPlane> {
  const token = getToken ? await getToken() : undefined;
  const res = await httpGET(PLANE_PATH, { token });
  return planeFromDocument(await res.json());
}

/** Connects the organization's own plane; the answer holds its credential, shown once. */
export async function connectObservabilityPlane(
  body: ConnectObservabilityPlaneRequest,
  getToken?: () => Promise<string>,
): Promise<ObservabilityPlaneCredential> {
  const token = getToken ? await getToken() : undefined;
  const doc: ObservabilityPlaneDocument = {
    apiVersion: "ai-control-plane.choreolabs.com/v1",
    kind: "ObservabilityPlane",
    spec: body,
  };
  const res = await httpPOST(PLANE_PATH, doc, { token });
  return credentialFromDocument(await res.json());
}

/** Makes a new credential for the plane, shown once; the old one stops working at once. */
export async function newObservabilityPlaneCredential(
  getToken?: () => Promise<string>,
): Promise<ObservabilityPlaneCredential> {
  const token = getToken ? await getToken() : undefined;
  const res = await httpPOST(`${PLANE_PATH}/credential`, {}, { token });
  return credentialFromDocument(await res.json());
}

/** Makes a join code another organization joins the plane with, shown once. */
export async function createObservabilityPlaneJoinCode(
  getToken?: () => Promise<string>,
): Promise<ObservabilityPlaneJoinCode> {
  const token = getToken ? await getToken() : undefined;
  const res = await httpPOST(`${PLANE_PATH}/join-codes`, {}, { token });
  return res.json();
}

/** Joins the plane another organization runs, with its join code. */
export async function joinObservabilityPlane(
  code: string,
  getToken?: () => Promise<string>,
): Promise<ObservabilityPlane> {
  const token = getToken ? await getToken() : undefined;
  const res = await httpPOST(`${PLANE_PATH}/join`, { code }, { token });
  return planeFromDocument(await res.json());
}

/** Removes an organization from the caller's plane. */
export async function removeObservabilityPlaneOrganization(
  orgId: string,
  getToken?: () => Promise<string>,
): Promise<void> {
  const token = getToken ? await getToken() : undefined;
  await httpDELETE(`${PLANE_PATH}/organizations/${encodeURIComponent(orgId)}`, { token });
}

/** Leaves the plane the organization joined, or disconnects the one it connected. */
export async function disconnectObservabilityPlane(
  getToken?: () => Promise<string>,
): Promise<void> {
  const token = getToken ? await getToken() : undefined;
  await httpDELETE(PLANE_PATH, { token });
}
