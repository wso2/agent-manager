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

// Maps the Model and endpoint APIs' refusals (409 {message, code, additionalData})
// to what a page shows: a list of bound agents, a list of Models, or a message.

import { modelErrorFromError } from "@agent-management-platform/api-client";
import type { AffectedBinding, EndpointModelIssue } from "@agent-management-platform/types";

export type Refusal =
  | { kind: "bindings"; code: string; message: string; bindings: AffectedBinding[] }
  | { kind: "models"; code: string; message: string; models: EndpointModelIssue[] }
  | { kind: "message"; code: string; message: string };

const FALLBACK_MESSAGE = "The request failed. Try again.";

function messageOf(error: unknown): string {
  if (typeof error === "string") return error;
  if (error && typeof error === "object") {
    const body = (error as { body?: unknown }).body;
    for (const candidate of [body, error]) {
      const message = (candidate as { message?: unknown } | undefined)?.message;
      if (typeof message === "string" && message) return message;
    }
  }
  return FALLBACK_MESSAGE;
}

/** Reads any error a Model or endpoint call threw. */
export function refusalFromError(error: unknown): Refusal {
  const body = modelErrorFromError(error);
  const message = body?.message || messageOf(error);
  const code = body?.code ?? "";
  const bindings = body?.additionalData?.affectedBindings;
  if (Array.isArray(bindings) && bindings.length) {
    return { kind: "bindings", code, message, bindings };
  }
  const models = body?.additionalData?.models;
  if (Array.isArray(models) && models.length) {
    return { kind: "models", code, message, models };
  }
  return { kind: "message", code, message };
}

const names = (value: unknown): string[] =>
  Array.isArray(value) ? value.filter((v): v is string => typeof v === "string" && v !== "") : [];

/**
 * What to deploy where when a gateway lacks a Model's providers or endpoint
 * (PREREQUISITE_NOT_DEPLOYED with its additionalData), as a sentence; undefined for any other
 * error, or one without those details.
 */
export function prerequisiteAction(error: unknown): string | undefined {
  const body = modelErrorFromError(error);
  if (body?.code !== "PREREQUISITE_NOT_DEPLOYED") return undefined;
  const gateway = body.additionalData?.gateway;
  if (typeof gateway !== "string" || !gateway) return undefined;
  const providers = names(body.additionalData?.providers);
  if (providers.length) {
    const noun = providers.length === 1 ? "LLM provider" : "LLM providers";
    return `Deploy the ${noun} (${providers.join(", ")}) to the ${gateway} gateway and try again.`;
  }
  const endpoints = names(body.additionalData?.endpoints);
  if (endpoints.length) {
    const noun = endpoints.length === 1 ? "model endpoint" : "model endpoints";
    return `Deploy the ${noun} (${endpoints.join(", ")}) to the ${gateway} gateway and try again.`;
  }
  return undefined;
}

/** Codes an edit may override with ?force=true when they come with bound agents. */
const FORCEABLE_CODES = ["MODEL_IN_USE", "MODEL_ENDPOINT_IN_USE"];

export function isForceableEdit(refusal: Refusal): boolean {
  return refusal.kind === "bindings" && FORCEABLE_CODES.includes(refusal.code);
}

/** Codes that point at the name fields of a create form. */
export const NAME_TAKEN_CODES = ["MODEL_NAME_IN_USE", "MODEL_EXISTS", "MODEL_ENDPOINT_EXISTS"];

/** A title for an alert that shows the server's message as its body. */
export function refusalTitle(code: string, fallback: string): string {
  switch (code) {
    case "MODEL_NAME_IN_USE":
      return "That model name is already used";
    case "MODEL_EXISTS":
      return "A model with this identifier already exists";
    case "MODEL_ENDPOINT_EXISTS":
      return "An endpoint with this identifier already exists";
    case "PROVIDER_ROUTE_CLOSED":
      return "An LLM provider's route lets nothing through";
    case "PREREQUISITE_NOT_DEPLOYED":
      return "Something this needs isn't on that gateway yet";
    case "GATEWAY_PLACEMENT":
      return "That gateway can't be used";
    case "FORBIDDEN":
      return "You don't have permission to do this";
    case "AGENT_MANAGED_KEY":
      return "This key is managed from an agent";
    case "ENDPOINT_KEY_UNCHECKABLE":
      return "This endpoint doesn't check API keys";
    case "PROVIDER_USED_BY_MODELS":
    case "LLM_PROVIDER_USED_BY_MODELS":
      return "Models use this LLM provider";
    case "PROVIDER_MODELS_ONLY":
      return "That LLM provider serves Models only";
    case "RESERVED_CONTEXT":
      return "That base path is reserved";
    case "CONTEXT_IN_USE":
    case "MODEL_ENDPOINT_CONTEXT_TAKEN":
      return "That base path is already used on the gateway";
    case "MODEL_ENDPOINT_UNSERVABLE":
      return "The endpoint would stop serving its models";
    default:
      return fallback;
  }
}

/** "1 agent" / "3 agents". */
export function plural(count: number, noun: string, pluralNoun = `${noun}s`): string {
  return `${count} ${count === 1 ? noun : pluralNoun}`;
}
