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

import { z } from "zod";

// Exported so the add/edit forms cap their inputs at exactly what this schema
// accepts, instead of a generic limit that would reject valid values or let the
// user type past validation.
export const LLM_PROVIDER_NAME_MAX_LENGTH = 120;
export const LLM_PROVIDER_DESCRIPTION_MAX_LENGTH = 512;


const VERSION_PATTERN = /^v\d+\.\d+$/;
const DURATION_PATTERN = /^\d+(\.\d+)?(ms|s|m|h)$/;

export const addLLMProviderSchema = z.object({
  templateId: z
    .string()
    .trim()
    .min(1, "Select a provider template"),
  displayName: z
    .string()
    .trim()
    .min(1, "Display name is required")
    .min(2, "Display name must be at least 2 characters")
    .max(LLM_PROVIDER_NAME_MAX_LENGTH, `Display name must be at most ${LLM_PROVIDER_NAME_MAX_LENGTH} characters`),
  version: z
    .string()
    .trim()
    .min(1, "Version is required")
    .regex(VERSION_PATTERN, "Version must match v<major>.<minor> (e.g., v1.0)"),
  description: z
    .string()
    .trim()
    .max(LLM_PROVIDER_DESCRIPTION_MAX_LENGTH, `Description cannot exceed ${LLM_PROVIDER_DESCRIPTION_MAX_LENGTH} characters`)
    .optional()
    .or(z.literal("")),
  context: z
    .string()
    .trim()
    .refine(
      (v) =>
        !v || (v !== "/" && /^\/([a-zA-Z0-9_\-/]*[^/])?$/.test(v)),
      "Context must start with / and have no trailing slash; root path (/) is invalid (e.g., /my-provider)"
    )
    .optional()
    .or(z.literal("")),
  upstreamUrl: z
    .string()
    .trim()
    .refine(
      (v) => !v || z.string().url().safeParse(v).success,
      "Enter a valid URL"
    ),
  apiKey: z
    .string()
    .trim()
    .optional()
    .or(z.literal("")),
  resilienceTimeout: z
    .string()
    .trim()
    .refine((v) => !v || DURATION_PATTERN.test(v), "Enter a duration like 5s, 500ms, or 1m")
    .optional()
    .or(z.literal("")),
  resilienceIdleTimeout: z
    .string()
    .trim()
    .refine((v) => !v || DURATION_PATTERN.test(v), "Enter a duration like 5s, 500ms, or 1m")
    .optional()
    .or(z.literal("")),
  // Gateway handles (metadata.name), sent as spec.gateways.
  gatewayIds: z.array(z.string()).optional(),
});

export type AddLLMProviderFormValues = z.infer<typeof addLLMProviderSchema>;

export const editLLMProviderSchema = z.object({
  name: z
    .string()
    .trim()
    .min(1, "Name is required")
    .min(2, "Name must be at least 2 characters")
    .max(LLM_PROVIDER_NAME_MAX_LENGTH, `Name must be at most ${LLM_PROVIDER_NAME_MAX_LENGTH} characters`),
  description: z
    .string()
    .trim()
    .max(LLM_PROVIDER_DESCRIPTION_MAX_LENGTH, `Description cannot exceed ${LLM_PROVIDER_DESCRIPTION_MAX_LENGTH} characters`)
    .optional()
    .or(z.literal("")),
});

export type EditLLMProviderFormValues = z.infer<typeof editLLMProviderSchema>;
