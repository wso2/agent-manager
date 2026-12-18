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

import type { ModelEndpointInboundFormat } from "@agent-management-platform/types";

export interface CallSnippetInput {
  baseUrl: string;
  format: ModelEndpointInboundFormat | undefined;
  modelName: string;
  /** False when the endpoint checks no API keys: the call sends no key. */
  requiresKey: boolean;
}

const trimSlash = (url: string) => url.replace(/\/+$/, "");

/** A curl command that calls the Model on one endpoint, in the endpoint's client format. */
export function buildCallSnippet({
  baseUrl,
  format = "openai",
  modelName,
  requiresKey,
}: CallSnippetInput): string {
  const base = trimSlash(baseUrl);
  const auth = requiresKey ? [`  -H "Authorization: Bearer $MODEL_API_KEY"`] : [];
  const json = `  -H "Content-Type: application/json"`;
  let url: string;
  let body: unknown;
  switch (format) {
    case "anthropic":
      url = `${base}/v1/messages`;
      body = { model: modelName, max_tokens: 1024, messages: [{ role: "user", content: "Hello" }] };
      break;
    case "gemini":
      url = `${base}/v1beta/models/${modelName}:generateContent`;
      body = { contents: [{ role: "user", parts: [{ text: "Hello" }] }] };
      break;
    default:
      url = `${base}/chat/completions`;
      body = { model: modelName, messages: [{ role: "user", content: "Hello" }] };
  }
  const data = `  -d '${JSON.stringify(body).replace(/'/g, "'\\''")}'`;
  return [`curl ${url}`, ...auth, json, data].join(" \\\n");
}

/** The path that lists the endpoint's models, relative to the base URL. */
export function modelsListPath(format: ModelEndpointInboundFormat | undefined): string {
  switch (format) {
    case "anthropic":
      return "/v1/models";
    case "gemini":
      return "/v1beta/models";
    default:
      return "/models";
  }
}
