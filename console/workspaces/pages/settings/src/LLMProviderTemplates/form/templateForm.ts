/**
 * Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
 *
 * WSO2 LLC. licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License. You may obtain a copy of the License at
 *
 * http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied. See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

import { z } from "zod";
import type {
  CreateLLMProviderTemplateRequest,
  ExtractionIdentifier,
  ExtractionIdentifierLocation,
  LLMProviderTemplateResponse,
  UpdateLLMProviderTemplateRequest,
} from "@agent-management-platform/types";

// Limits match the AMS API (CreateLLMProviderTemplateRequest).
export const TEMPLATE_HANDLE_MAX_LENGTH = 253;
export const TEMPLATE_NAME_MAX_LENGTH = 253;
export const TEMPLATE_DESCRIPTION_MAX_LENGTH = 1023;

// AMS keeps built-in templates in memory, not in the database, so they carry no UUID.
const BUILT_IN_TEMPLATE_UUID = "00000000-0000-0000-0000-000000000000";

export const isBuiltInTemplate = (template: LLMProviderTemplateResponse): boolean =>
  !template.uuid || template.uuid === BUILT_IN_TEMPLATE_UUID;

// The defaults are OpenAI's mappings, the same ones AI Workspace starts a new template from.
export const EXTRACTION_FIELDS = [
  {
    key: "promptTokens",
    label: "Prompt tokens",
    defaultValue: { location: "payload", identifier: "$.usage.prompt_tokens" },
  },
  {
    key: "completionTokens",
    label: "Completion tokens",
    defaultValue: { location: "payload", identifier: "$.usage.completion_tokens" },
  },
  {
    key: "totalTokens",
    label: "Total tokens",
    defaultValue: { location: "payload", identifier: "$.usage.total_tokens" },
  },
  {
    key: "remainingTokens",
    label: "Remaining tokens",
    defaultValue: { location: "header", identifier: "x-ratelimit-remaining-tokens" },
  },
  {
    key: "requestModel",
    label: "Request model",
    defaultValue: { location: "payload", identifier: "$.model" },
  },
  {
    key: "responseModel",
    label: "Response model",
    defaultValue: { location: "payload", identifier: "$.model" },
  },
] as const satisfies readonly {
  key: string;
  label: string;
  defaultValue: { location: ExtractionIdentifierLocation; identifier: string };
}[];

export type ExtractionKey = (typeof EXTRACTION_FIELDS)[number]["key"];

export const EXTRACTION_LOCATIONS: { value: ExtractionIdentifierLocation; label: string }[] = [
  { value: "payload", label: "Payload" },
  { value: "header", label: "Header" },
  { value: "queryParam", label: "Query parameter" },
  { value: "pathParam", label: "Path parameter" },
];

export type AuthType = "api-key" | "none";

export interface ExtractionValue {
  location: ExtractionIdentifierLocation;
  identifier: string;
}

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
  extraction: Record<ExtractionKey, ExtractionValue>;
}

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
  extraction: z.record(
    z.string(),
    z.object({ location: z.string(), identifier: z.string() }),
  ),
}) as unknown as z.ZodSchema<TemplateFormValues>;

const emptyExtraction = (): Record<ExtractionKey, ExtractionValue> =>
  Object.fromEntries(
    EXTRACTION_FIELDS.map(({ key }) => [key, { location: "payload", identifier: "" }]),
  ) as Record<ExtractionKey, ExtractionValue>;

const defaultExtraction = (): Record<ExtractionKey, ExtractionValue> =>
  Object.fromEntries(
    EXTRACTION_FIELDS.map(({ key, defaultValue }) => [key, { ...defaultValue }]),
  ) as Record<ExtractionKey, ExtractionValue>;

/** A new template starts from OpenAI's auth and token mappings, as in AI Workspace. */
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
  extraction: defaultExtraction(),
});

export const templateToForm = (template: LLMProviderTemplateResponse): TemplateFormValues => {
  const extraction = emptyExtraction();
  for (const { key } of EXTRACTION_FIELDS) {
    const value = template[key];
    if (value) {
      extraction[key] = { location: value.location, identifier: value.identifier };
    }
  }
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
    openapiSpec: template.openapi ?? "",
    extraction,
  };
};

const toExtraction = (value: ExtractionValue): ExtractionIdentifier | undefined => {
  const identifier = value.identifier.trim();
  return identifier ? { location: value.location, identifier } : undefined;
};

// An update replaces the whole template, so every field is always sent.
export const formToUpdateRequest = (form: TemplateFormValues): UpdateLLMProviderTemplateRequest => {
  const metadata = {
    endpointUrl: form.endpointUrl.trim() || undefined,
    logoUrl: form.logoUrl.trim() || undefined,
    openapiSpecUrl: form.openapiSpecUrl.trim() || undefined,
    auth:
      form.authType === "api-key"
        ? {
            type: "api-key",
            header: form.authHeader.trim() || undefined,
            valuePrefix: form.authValuePrefix || undefined,
          }
        : undefined,
  };
  const request: UpdateLLMProviderTemplateRequest = {
    name: form.name.trim(),
    description: form.description.trim() || undefined,
    metadata,
    openapi: form.openapiSpec.trim() ? form.openapiSpec : undefined,
  };
  for (const { key } of EXTRACTION_FIELDS) {
    request[key] = toExtraction(form.extraction[key]);
  }
  return request;
};

export const formToCreateRequest = (
  form: TemplateFormValues,
): CreateLLMProviderTemplateRequest => ({
  ...formToUpdateRequest(form),
  id: form.id.trim(),
  name: form.name.trim(),
});
