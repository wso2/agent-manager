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

// Refusals of the Model, model endpoint and model gateway config calls, which the core and the
// AI Gateway both answer.
import type { ModelErrorResponse } from "@agent-management-platform/types";

/**
 * The refusal body ({message, code, additionalData}) of a failed Model, endpoint or gateway
 * config call. The write helpers throw an Error carrying it as `.body`; a parsed body thrown
 * as-is is accepted too. Undefined when there is none.
 */
export function modelErrorFromError(error: unknown): ModelErrorResponse | undefined {
  if (!error || typeof error !== "object") return undefined;
  const body = (error as { body?: unknown }).body;
  const candidate = body && typeof body === "object" ? body : error;
  const code = (candidate as { code?: unknown }).code;
  if (typeof code !== "string") return undefined;
  return candidate as ModelErrorResponse;
}

/**
 * Refusals a Model or endpoint page shows in its own dialog (the bound agents, or the Models
 * an endpoint change affects) rather than as a snackbar.
 */
export const MODEL_DIALOG_REFUSAL_CODES: readonly string[] = [
  "MODEL_IN_USE",
  "MODEL_ENDPOINT_IN_USE",
  "MODEL_ENDPOINT_UNSERVABLE",
];

/** Options of the Model, endpoint and gateway config mutation hooks. */
export interface ModelMutationOptions {
  /** False turns off the error snackbar for every failure. */
  showError?: boolean;
  /**
   * Refusal codes (the 409 body's `code`) the caller renders itself, e.g.
   * MODEL_DIALOG_REFUSAL_CODES; those skip the snackbar, others still show. Read the body
   * with modelErrorFromError(error).
   */
  quietCodes?: readonly string[];
}

/** The useApiMutation error options for ModelMutationOptions. */
export function modelErrorOptions(options: ModelMutationOptions = {}) {
  const { showError = true, quietCodes } = options;
  return {
    showError,
    shouldShowError: (error: unknown) => {
      const code = modelErrorFromError(error)?.code;
      return !(code && quietCodes?.includes(code));
    },
  };
}
