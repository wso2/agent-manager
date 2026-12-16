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
  CreateLLMProviderRequest,
  LLMProviderGatewayConfig,
  LLMProviderTemplateResponse,
  UpstreamAuthType,
} from "@agent-management-platform/types";
import type {
  AddLLMProviderFormValues,
  GuardrailSelection,
  TemplateCard,
} from "./AddLLMProviderForm";

export const toProviderId = (name: string): string =>
  name
    .toLowerCase()
    .trim()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "");

export function mapLLMProviderTemplatesToCards(
  templates: LLMProviderTemplateResponse[] | undefined,
): TemplateCard[] {
  return (
    templates?.map((t) => ({
      id: t.id,
      handle: t.id,
      name: t.name,
      description: t.description,
      image: t.metadata?.logoUrl,
      hasTemplateUrl: Boolean(t.metadata?.endpointUrl),
      endpointUrl: t.metadata?.endpointUrl,
      hasTemplateAuthType: Boolean(t.metadata?.auth?.type),
      hasTemplateAuthHeader: Boolean(t.metadata?.auth?.header),
      authType: t.metadata?.auth?.type,
      authHeader: t.metadata?.auth?.header,
      authValuePrefix: t.metadata?.auth?.valuePrefix,
    })) ?? []
  );
}

/** The core provider: its name, template and connection. */
export function buildCreateLLMProviderRequest(
  values: AddLLMProviderFormValues,
  templates: TemplateCard[],
): CreateLLMProviderRequest {
  const normalizedDisplayName = values.displayName?.trim() || "";
  const providerId = toProviderId(normalizedDisplayName) || "llm-provider";
  const selectedTemplate = templates.find((tpl) => tpl.id === values.templateId);
  const templateHandle =
    selectedTemplate?.handle || selectedTemplate?.name || values.templateId;

  const authType: UpstreamAuthType =
    (selectedTemplate?.authType as UpstreamAuthType) ?? "api-key";
  const authHeader = selectedTemplate?.authHeader ?? "Authorization";
  const apiKey = values.apiKey?.trim() ?? "";
  const authValue = apiKey
    ? selectedTemplate?.authValuePrefix
      ? `${selectedTemplate.authValuePrefix}${apiKey}`
      : apiKey
    : "";

  const apiVersion = values.apiVersion?.trim() || undefined;

  return {
    id: providerId,
    name: normalizedDisplayName || providerId,
    template: templateHandle,
    upstream: {
      main: {
        url: values.upstreamUrl?.trim(),
        ...(apiVersion ? { apiVersion } : {}),
        auth: values.apiKey
          ? {
              type: authType,
              header: authHeader,
              value: authValue,
            }
          : undefined,
      },
    },
    description: values.description?.trim() || undefined,
  };
}

/**
 * The AI Gateway's settings the form chose, for PUT /llm-providers/{id}/gateway-config.
 * Undefined when no gateway was chosen: the provider is then left undeployed, as amctl
 * does without --gateways. The PUT replaces the whole config, so this is the full config.
 *
 * A Models-only provider (exposure "none") has no route: no context, security, access
 * control, guardrails or placement. Its config is still saved, since a Model can only be
 * deployed with a Models-only provider that has one; it goes to a gateway with each Model.
 */
export function buildLLMProviderGatewayConfig(
  values: AddLLMProviderFormValues,
  guardrails: GuardrailSelection[],
): LLMProviderGatewayConfig | undefined {
  const timeout = values.resilienceTimeout?.trim();
  const idleTimeout = values.resilienceIdleTimeout?.trim();
  const resilience =
    timeout || idleTimeout
      ? { timeout: timeout || undefined, idleTimeout: idleTimeout || undefined }
      : undefined;

  if (values.exposure === "none") return { exposure: "none", resilience };
  if (!values.gatewayIds || values.gatewayIds.length === 0) return undefined;

  const policies =
    guardrails.length > 0
      ? guardrails.map((g) => ({
          name: g.name,
          version: g.version,
          paths: [
            {
              path: "/*",
              methods: ["*"],
              params: g.settings ?? {},
            },
          ],
        }))
      : undefined;

  return {
    context: values.context?.trim() || undefined,
    resilience,
    security: values.apiKey
      ? {
          enabled: true,
          // No key: the backend resolves the ingress header itself (providerProxyAPIKeySecurity),
          // defaulting to the same header a legacy proxy uses so an agent doesn't need a
          // different header name per environment.
          apiKey: {
            enabled: true,
            in: "header",
          },
        }
      : undefined,
    policies,
    accessControl: {
      exceptions: [],
      mode: "allow_all",
    },
    gateways: values.gatewayIds,
    ...(values.exposure ? { exposure: values.exposure } : {}),
  };
}
