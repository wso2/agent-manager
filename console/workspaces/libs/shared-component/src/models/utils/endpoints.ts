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

// How a model endpoint's client format and transformer templates read.

import type { ModelEndpointInboundFormat } from "@agent-management-platform/types";

/** Display names of the provider templates the default transformers name. */
export const TEMPLATE_LABELS: Record<string, string> = {
  openai: "OpenAI",
  "azure-openai": "Azure OpenAI",
  anthropic: "Anthropic",
  gemini: "Gemini",
  awsbedrock: "AWS Bedrock",
  mistralai: "Mistral",
};

export const templateLabel = (template: string) => TEMPLATE_LABELS[template] ?? template;

export interface ClientFormat {
  value: ModelEndpointInboundFormat;
  label: string;
  description: string;
  /** The chat call and the model list, relative to the base URL. */
  paths: string[];
}

export const CLIENT_FORMATS: ReadonlyArray<ClientFormat> = [
  {
    value: "openai",
    label: "OpenAI",
    description: "OpenAI SDKs and any OpenAI-compatible client.",
    paths: ["POST /chat/completions", "GET /models"],
  },
  {
    value: "anthropic",
    label: "Anthropic",
    description: "Anthropic SDKs and Claude Code.",
    paths: ["POST /v1/messages", "GET /v1/models"],
  },
  {
    value: "gemini",
    label: "Gemini",
    description: "Google GenAI SDK.",
    paths: ["POST /v1beta/models/{model}:generateContent", "GET /v1beta/models"],
  },
];

export const clientFormat = (value: ModelEndpointInboundFormat | undefined): ClientFormat =>
  CLIENT_FORMATS.find((f) => f.value === (value ?? "openai")) ?? CLIENT_FORMATS[0];
