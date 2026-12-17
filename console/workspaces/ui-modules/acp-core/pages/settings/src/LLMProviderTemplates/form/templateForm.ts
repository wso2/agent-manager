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
import { managedLockReason } from "@agent-management-platform/shared-component";
import type {
  CreateLLMProviderTemplateRequest,
  LLMProviderTemplateResponse,
} from "@agent-management-platform/types";

// Limits match the API: the template document's handle, displayName and description.
export const TEMPLATE_HANDLE_MAX_LENGTH = 253;
export const TEMPLATE_NAME_MAX_LENGTH = 253;
export const TEMPLATE_DESCRIPTION_MAX_LENGTH = 1023;

/** The API serves built-in templates without a uid: they are not rows. */
export const isBuiltInTemplate = (template: LLMProviderTemplateResponse): boolean =>
  !template.uuid;

/** Why the template can't be changed, or undefined when it can. */
export const templateLockReason = (template: LLMProviderTemplateResponse): string | undefined => {
  if (isBuiltInTemplate(template)) {
    return "Built-in templates ship with every gateway and can't be changed. To change one, add a custom template.";
  }
  return template.managed ? managedLockReason(template.managed) : undefined;
};

export type AuthType = "api-key" | "none";

export interface TemplateFormValues {
  id: string;
  name: string;
  description: string;
  endpointUrl: string;
  authType: AuthType;
  authHeader: string;
  authValuePrefix: string;
  logoUrl: string;
  openapiSpecUrl: string;
  /** Spec text from an uploaded file; saved with the template, as in AI Workspace. */
  openapiSpec: string;
}

/** The largest specification file the API keeps with a template (10 MiB). */
export const TEMPLATE_SPEC_MAX_BYTES = 10 * 1024 * 1024;

export const isHttpUrl = (value: string): boolean => {
  try {
    const url = new URL(value.trim());
    return url.protocol === "http:" || url.protocol === "https:";
  } catch {
    return false;
  }
};

const optionalUrl = z
  .string()
  .trim()
  .refine((value) => value === "" || isHttpUrl(value), "Enter a valid http or https URL");

/** The spec's first server URL, if it is an absolute http(s) URL. */
export const specServerUrl = (spec: Record<string, unknown>): string | undefined => {
  const servers = spec.servers as { url?: unknown }[] | undefined;
  const url = Array.isArray(servers) ? servers[0]?.url : undefined;
  return typeof url === "string" && isHttpUrl(url) ? url.trim() : undefined;
};

export const isOpenApiSpec = (spec: Record<string, unknown> | undefined): boolean =>
  !!spec && ("openapi" in spec || "swagger" in spec || "paths" in spec);

export const templateFormSchema = z.object({
  id: z
    .string()
    .trim()
    .min(1, "Handle is required")
    .max(TEMPLATE_HANDLE_MAX_LENGTH, `Handle must be at most ${TEMPLATE_HANDLE_MAX_LENGTH} characters`)
    .regex(/^[A-Za-z0-9_-]+$/, "Use letters, numbers, hyphens and underscores only"),
  name: z
    .string()
    .trim()
    .min(1, "Name is required")
    .max(TEMPLATE_NAME_MAX_LENGTH, `Name must be at most ${TEMPLATE_NAME_MAX_LENGTH} characters`),
  description: z
    .string()
    .trim()
    .max(
      TEMPLATE_DESCRIPTION_MAX_LENGTH,
      `Description must be at most ${TEMPLATE_DESCRIPTION_MAX_LENGTH} characters`,
    ),
  endpointUrl: z
    .string()
    .trim()
    .min(1, "Endpoint URL is required")
    .refine((value) => isHttpUrl(value), "Enter a valid http or https URL"),
  authType: z.enum(["api-key", "none"]),
  authHeader: z.string().trim(),
  authValuePrefix: z.string(),
  logoUrl: optionalUrl,
  openapiSpecUrl: optionalUrl,
  openapiSpec: z.string(),
}) as unknown as z.ZodSchema<TemplateFormValues>;

/** A new template starts from OpenAI's authentication, the most common shape. */
export const emptyTemplateForm = (): TemplateFormValues => ({
  id: "",
  name: "",
  description: "",
  endpointUrl: "",
  authType: "api-key",
  authHeader: "Authorization",
  authValuePrefix: "Bearer ",
  logoUrl: "",
  openapiSpecUrl: "",
  openapiSpec: "",
});

export const templateToForm = (template: LLMProviderTemplateResponse): TemplateFormValues => {
  const auth = template.metadata?.auth;
  return {
    id: template.id,
    name: template.name,
    description: template.description ?? "",
    endpointUrl: template.metadata?.endpointUrl ?? "",
    authType: auth?.type ? "api-key" : "none",
    authHeader: auth?.header ?? "",
    authValuePrefix: auth?.valuePrefix ?? "",
    logoUrl: template.metadata?.logoUrl ?? "",
    openapiSpecUrl: template.metadata?.openapiSpecUrl ?? "",
    openapiSpec: template.metadata?.openapi ?? "",
  };
};

/** The whole template: a PUT replaces it, so every field is always sent. */
export const formToRequest = (form: TemplateFormValues): CreateLLMProviderTemplateRequest => ({
  id: form.id.trim(),
  name: form.name.trim(),
  description: form.description.trim() || undefined,
  metadata: {
    endpointUrl: form.endpointUrl.trim() || undefined,
    logoUrl: form.logoUrl.trim() || undefined,
    openapiSpecUrl: form.openapiSpecUrl.trim() || undefined,
    openapi: form.openapiSpec.trim() ? form.openapiSpec : undefined,
    auth:
      form.authType === "api-key"
        ? {
            type: "api-key",
            header: form.authHeader.trim() || undefined,
            valuePrefix: form.authValuePrefix || undefined,
          }
        : undefined,
  },
});
