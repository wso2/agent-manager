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
  JudgeConnectionDocument,
  JudgeConnectionRequest,
  JudgeConnectionResponse,
} from "@agent-management-platform/types";
import { httpGET, httpPUT, nullIfNotFound, SERVICE_BASE } from "../../shared/utils";

/** The organization's LLM judge connection; the organization comes from the token. */
const JUDGE_CONNECTION = `${SERVICE_BASE}/observability/judge-connection`;

/** The judge connection a document holds, as the console shows it. */
function judgeFromDocument(doc: JudgeConnectionDocument): JudgeConnectionResponse {
  return {
    baseUrl: doc.spec.baseUrl,
    model: doc.spec.model,
    apiKeyHeader: doc.spec.apiKeyHeader ?? "api-key",
    hasApiKey: doc.status?.hasApiKey ?? false,
    updatedBy: doc.status?.updatedBy ?? "",
    updatedAt: doc.status?.updateTimestamp ?? "",
  };
}

/** The judge connection, or null when none is set. */
export async function getJudgeConnection(
  getToken?: () => Promise<string>
): Promise<JudgeConnectionResponse | null> {
  const token = getToken ? await getToken() : undefined;
  const res = await nullIfNotFound(httpGET(JUDGE_CONNECTION, { token }));
  return res ? judgeFromDocument(await res.json()) : null;
}

/** Sets the judge connection; a missing apiKey keeps the stored key. */
export async function setJudgeConnection(
  body: JudgeConnectionRequest,
  getToken?: () => Promise<string>
): Promise<JudgeConnectionResponse> {
  const token = getToken ? await getToken() : undefined;
  const doc: JudgeConnectionDocument = {
    apiVersion: "ai-control-plane.choreolabs.com/v1",
    kind: "JudgeConnection",
    spec: body,
  };
  const res = await httpPUT(JUDGE_CONNECTION, doc, { token });
  return judgeFromDocument(await res.json());
}
