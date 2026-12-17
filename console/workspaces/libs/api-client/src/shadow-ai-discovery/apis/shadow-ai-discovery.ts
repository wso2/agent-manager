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

import { httpDELETE, httpGET, httpPOST, httpPOSTRaw, httpPUT, SERVICE_BASE } from "../../shared/utils";
import type {
  ShadowAgentSummary,
  ShadowConnectionListResponse,
  ShadowConnectionRequest,
  ShadowConnectionResponse,
  ShadowConnectionTest,
  ShadowFindingClearResponse,
  ShadowFindingDetail,
  ShadowFindingListQuery,
  ShadowFindingListResponse,
  ShadowFindingSummary,
  ShadowInventoryFormat,
  ShadowInventoryUploadResponse,
  ShadowOnboardingRequest,
  ShadowProviderListResponse,
  ShadowRunnerScanRequest,
  ShadowRunnerScanResponse,
  ShadowScanClearResponse,
  ShadowScanListQuery,
  ShadowScanListResponse,
  ShadowScanRequest,
  ShadowScanResponse,
  ShadowScanResults,
  ShadowScanResultsUploadResponse,
} from "@agent-management-platform/types";

async function tokenOf(getToken?: () => Promise<string>) {
  return getToken ? await getToken() : undefined;
}

/**
 * The module's path. The organization is the caller's, from the sign-in
 * token, so it is not in the path.
 */
const SHADOW_BASE = `${SERVICE_BASE}/shadow-ai-discovery`;

export async function listShadowProviders(
  getToken?: () => Promise<string>,
): Promise<ShadowProviderListResponse> {
  const token = await tokenOf(getToken);
  const res = await httpGET(`${SHADOW_BASE}/providers`, { token });
  return res.json();
}

export async function getShadowSummary(
  getToken?: () => Promise<string>,
): Promise<ShadowAgentSummary> {
  const token = await tokenOf(getToken);
  const res = await httpGET(`${SHADOW_BASE}/summary`, { token });
  return res.json();
}

export async function listShadowConnections(
  getToken?: () => Promise<string>,
): Promise<ShadowConnectionListResponse> {
  const token = await tokenOf(getToken);
  const res = await httpGET(`${SHADOW_BASE}/connections`, { token });
  return res.json();
}

export async function getShadowConnection(
  connectionId: string,
  getToken?: () => Promise<string>,
): Promise<ShadowConnectionResponse> {
  const token = await tokenOf(getToken);
  const res = await httpGET(
    `${SHADOW_BASE}/connections/${encodeURIComponent(connectionId)}`,
    { token },
  );
  return res.json();
}

export async function createShadowConnection(
  body: ShadowConnectionRequest,
  getToken?: () => Promise<string>,
): Promise<ShadowConnectionResponse> {
  const token = await tokenOf(getToken);
  const res = await httpPOST(`${SHADOW_BASE}/connections`, body, { token });
  return res.json();
}

export async function updateShadowConnection(
  connectionId: string,
  body: ShadowConnectionRequest,
  getToken?: () => Promise<string>,
): Promise<ShadowConnectionResponse> {
  const token = await tokenOf(getToken);
  const res = await httpPUT(
    `${SHADOW_BASE}/connections/${encodeURIComponent(connectionId)}`,
    body,
    { token },
  );
  return res.json();
}

export async function deleteShadowConnection(
  connectionId: string,
  getToken?: () => Promise<string>,
): Promise<void> {
  const token = await tokenOf(getToken);
  await httpDELETE(`${SHADOW_BASE}/connections/${encodeURIComponent(connectionId)}`, {
    token,
  });
}

export async function testShadowConnection(
  connectionId: string,
  getToken?: () => Promise<string>,
): Promise<ShadowConnectionTest> {
  const token = await tokenOf(getToken);
  const res = await httpPOST(
    `${SHADOW_BASE}/connections/${encodeURIComponent(connectionId)}/test`,
    {},
    { token },
  );
  return res.json();
}

/** One page of scans, newest first; without a limit, the server's default page. */
export async function listShadowScans(
  getToken?: () => Promise<string>,
  query: ShadowScanListQuery = {},
): Promise<ShadowScanListResponse> {
  const token = await tokenOf(getToken);
  const searchParams: Record<string, string> = {};
  if (query.limit !== undefined) searchParams.limit = String(query.limit);
  if (query.offset !== undefined) searchParams.offset = String(query.offset);
  const res = await httpGET(`${SHADOW_BASE}/scans`, { searchParams, token });
  return res.json();
}

export async function getShadowScan(
  scanId: string,
  getToken?: () => Promise<string>,
): Promise<ShadowScanResponse> {
  const token = await tokenOf(getToken);
  const res = await httpGET(`${SHADOW_BASE}/scans/${encodeURIComponent(scanId)}`, {
    token,
  });
  return res.json();
}

export async function createShadowScan(
  body: ShadowScanRequest,
  getToken?: () => Promise<string>,
): Promise<ShadowScanResponse> {
  const token = await tokenOf(getToken);
  const res = await httpPOST(`${SHADOW_BASE}/scans`, body, { token });
  return res.json();
}

/** Creates a pending source code scan and returns the parts of the command that runs it. */
export async function createShadowRunnerScan(
  connectionId: string,
  body: ShadowRunnerScanRequest,
  getToken?: () => Promise<string>,
): Promise<ShadowRunnerScanResponse> {
  const token = await tokenOf(getToken);
  const res = await httpPOST(
    `${SHADOW_BASE}/connections/${encodeURIComponent(connectionId)}/runner-scans`,
    body,
    { token },
  );
  return res.json();
}

/** Uploads the results of a source code scan that is waiting for them. */
export async function uploadShadowScanResults(
  scanId: string,
  body: ShadowScanResults,
  getToken?: () => Promise<string>,
): Promise<ShadowScanResultsUploadResponse> {
  const token = await tokenOf(getToken);
  const res = await httpPOST(
    `${SHADOW_BASE}/scans/${encodeURIComponent(scanId)}/results`,
    body,
    { token },
  );
  return res.json();
}

/**
 * Cancels a scan that is waiting for results, queued or running; it becomes
 * Failed. Connections already finished keep their results; the others fail
 * with the message "cancelled". A finished scan gives 409.
 */
export async function cancelShadowScan(
  scanId: string,
  getToken?: () => Promise<string>,
): Promise<void> {
  const token = await tokenOf(getToken);
  await httpPOST(`${SHADOW_BASE}/scans/${encodeURIComponent(scanId)}/cancel`, {}, {
    token,
  });
}

/**
 * Deletes one finished scan, with its call results and its list of agents; the
 * agents found and their evidence are kept. A scan waiting for results, queued
 * or running gives 409.
 */
export async function deleteShadowScan(
  scanId: string,
  getToken?: () => Promise<string>,
): Promise<void> {
  const token = await tokenOf(getToken);
  await httpDELETE(`${SHADOW_BASE}/scans/${encodeURIComponent(scanId)}`, { token });
}

/** Deletes the finished scans; a queued or running scan and all findings are kept. */
export async function clearShadowScans(
  getToken?: () => Promise<string>,
): Promise<ShadowScanClearResponse> {
  const token = await tokenOf(getToken);
  const res = await httpDELETE(`${SHADOW_BASE}/scans`, { token });
  return res.json();
}

export async function listShadowFindings(
  query: ShadowFindingListQuery,
  getToken?: () => Promise<string>,
): Promise<ShadowFindingListResponse> {
  const token = await tokenOf(getToken);
  const searchParams: Record<string, string> = {};
  for (const [k, v] of Object.entries(query)) {
    if (v !== undefined && v !== "") searchParams[k] = String(v);
  }
  const res = await httpGET(`${SHADOW_BASE}/findings`, { searchParams, token });
  return res.json();
}

/** The most agents the findings list returns in one page. */
export const SHADOW_FINDINGS_PAGE_SIZE = 200;

/**
 * Every unmanaged agent: the agents found that are not onboarded, page by page. Without a
 * scan ID the list holds only the agents their platforms still list.
 */
export async function listUnmanagedShadowFindings(
  getToken?: () => Promise<string>,
): Promise<ShadowFindingSummary[]> {
  const findings: ShadowFindingSummary[] = [];
  for (let offset = 0; ; offset += SHADOW_FINDINGS_PAGE_SIZE) {
    const page = await listShadowFindings(
      { onboarded: "false", limit: SHADOW_FINDINGS_PAGE_SIZE, offset },
      getToken,
    );
    findings.push(...page.findings);
    if (page.findings.length === 0 || findings.length >= page.total) return findings;
  }
}

export async function getShadowFinding(
  findingId: string,
  getToken?: () => Promise<string>,
): Promise<ShadowFindingDetail> {
  const token = await tokenOf(getToken);
  const res = await httpGET(`${SHADOW_BASE}/findings/${encodeURIComponent(findingId)}`, {
    token,
  });
  return res.json();
}

/** Deletes an agent, on every connection that found it. */
export async function deleteShadowFinding(
  findingId: string,
  getToken?: () => Promise<string>,
): Promise<void> {
  const token = await tokenOf(getToken);
  await httpDELETE(`${SHADOW_BASE}/findings/${encodeURIComponent(findingId)}`, { token });
}

/** Deletes every agent of the organization; platforms and scans are kept. */
export async function deleteShadowFindings(
  getToken?: () => Promise<string>,
): Promise<ShadowFindingClearResponse> {
  const token = await tokenOf(getToken);
  const res = await httpDELETE(`${SHADOW_BASE}/findings`, { token });
  return res.json();
}

/** Links the agent to the external agent registered for it (on every connection). */
export async function onboardShadowFinding(
  findingId: string,
  body: ShadowOnboardingRequest,
  getToken?: () => Promise<string>,
): Promise<ShadowFindingDetail> {
  const token = await tokenOf(getToken);
  const res = await httpPOST(
    `${SHADOW_BASE}/findings/${encodeURIComponent(findingId)}/onboarding`,
    body,
    { token },
  );
  return res.json();
}

/** The default file name of each inventory template. */
const INVENTORY_TEMPLATE_FILES: Record<ShadowInventoryFormat, string> = {
  json: "agent-inventory-template.json",
  csv: "agent-inventory-template.csv",
  xlsx: "agent-inventory-template.xlsx",
};

/** The file name in a Content-Disposition header, if it gives one. */
export function contentDispositionFileName(header: string | null): string | undefined {
  if (!header) return undefined;
  const star = /filename\*\s*=\s*(?:UTF-8'[^']*')?([^;]+)/i.exec(header);
  if (star) {
    try {
      return decodeURIComponent(star[1].trim().replace(/^"|"$/g, ""));
    } catch {
      // Fall back to the plain filename.
    }
  }
  const plain = /filename\s*=\s*("([^"]*)"|[^;]+)/i.exec(header);
  const name = (plain?.[2] ?? plain?.[1])?.trim();
  return name || undefined;
}

/** Fetches the inventory template in a format: the file and its name. */
export async function fetchShadowInventoryTemplate(
  format: ShadowInventoryFormat,
  getToken?: () => Promise<string>,
): Promise<{ blob: Blob; fileName: string }> {
  const token = await tokenOf(getToken);
  const res = await httpGET(`${SHADOW_BASE}/inventory/template`, {
    searchParams: { format },
    token,
  });
  const fileName =
    contentDispositionFileName(res.headers.get("Content-Disposition")) ??
    INVENTORY_TEMPLATE_FILES[format];
  return { blob: await res.blob(), fileName };
}

/** Saves a file in the browser's downloads. */
export function saveBlob(blob: Blob, fileName: string): void {
  const url = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = url;
  a.download = fileName;
  document.body.appendChild(a);
  a.click();
  a.remove();
  URL.revokeObjectURL(url);
}

/** Downloads the inventory template in a format (it needs the auth token, so it is fetched). */
export async function downloadShadowInventoryTemplate(
  format: ShadowInventoryFormat,
  getToken?: () => Promise<string>,
): Promise<void> {
  const { blob, fileName } = await fetchShadowInventoryTemplate(format, getToken);
  saveBlob(blob, fileName);
}

/**
 * Uploads an inventory file (JSON, CSV or Excel) to a Bring your own inventory
 * connection. Its agents replace the connection's; agents not in the file are
 * marked gone.
 */
export async function uploadShadowInventory(
  connectionId: string,
  file: File,
  getToken?: () => Promise<string>,
): Promise<ShadowInventoryUploadResponse> {
  const token = await tokenOf(getToken);
  const form = new FormData();
  form.append("file", file, file.name);
  const res = await httpPOSTRaw(
    `${SHADOW_BASE}/connections/${encodeURIComponent(connectionId)}/inventory`,
    form,
    { token },
  );
  return res.json();
}
