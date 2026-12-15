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
  ObservabilityPlane,
  ObservabilityPlaneAddresses,
  ObservabilityPlaneCredential,
} from "@agent-management-platform/types";
import { httpDELETE, httpGET, httpPOST, SERVICE_BASE } from "../../shared/utils";

const PLANE_PATH = `${SERVICE_BASE}/observability/plane`;

/** The organization's own observability plane; a 404 means it uses the shared plane. */
export async function getObservabilityPlane(
  getToken?: () => Promise<string>,
): Promise<ObservabilityPlane> {
  const token = getToken ? await getToken() : undefined;
  const res = await httpGET(PLANE_PATH, { token });
  return res.json();
}

/** Connects the organization's own plane; the answer holds its credential, shown once. */
export async function connectObservabilityPlane(
  body: ObservabilityPlaneAddresses,
  getToken?: () => Promise<string>,
): Promise<ObservabilityPlaneCredential> {
  const token = getToken ? await getToken() : undefined;
  const res = await httpPOST(PLANE_PATH, body, { token });
  return res.json();
}

/** Makes a new credential for the plane, shown once; the old one stops working at once. */
export async function rotateObservabilityPlaneCredential(
  getToken?: () => Promise<string>,
): Promise<ObservabilityPlaneCredential> {
  const token = getToken ? await getToken() : undefined;
  const res = await httpPOST(`${PLANE_PATH}/rotate-credential`, {}, { token });
  return res.json();
}

/** Disconnects the plane: the organization goes back to the shared plane. */
export async function disconnectObservabilityPlane(
  getToken?: () => Promise<string>,
): Promise<void> {
  const token = getToken ? await getToken() : undefined;
  await httpDELETE(PLANE_PATH, { token });
}
