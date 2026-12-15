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

import type { AgentPathParams, TokenRequest, TokenResponse } from "@agent-management-platform/types";
import { httpPOST, SERVICE_BASE } from "../../shared/utils";

/**
 * Gets a span key for one agent from the observability module, which has its data plane sign it.
 * The key is shown once; a 503 means the data plane didn't answer in time.
 */
export async function createSpanKey(
  params: AgentPathParams,
  body?: TokenRequest,
  getToken?: () => Promise<string>,
): Promise<TokenResponse> {
  if (!params.agentName || !params.projName) {
    throw new Error("agentName and projName are required");
  }
  const token = getToken ? await getToken() : undefined;
  const res = await httpPOST(
    `${SERVICE_BASE}/observability/agents/${encodeURIComponent(params.agentName)}/span-key`,
    body ?? {},
    { searchParams: { project: params.projName }, token },
  );
  return res.json();
}

/** Whether createSpanKey failed because the observability data plane didn't answer. */
export function isSpanKeyNoAnswer(error: unknown): boolean {
  return (error as { status?: number } | null)?.status === 503;
}
