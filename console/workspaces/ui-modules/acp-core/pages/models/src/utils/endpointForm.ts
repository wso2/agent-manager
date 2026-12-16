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

/* eslint-disable max-len */
// [model-endpoint-pages] Creating and editing model endpoints is held for the next cut: the
// gateways provision the default endpoint, and these pages are not routed. Written for the merged
// Model document (security, transformers and placement in the spec); on restore, save the core
// fields with useCreateModelEndpoint/useUpdateModelEndpoint and the rest with
// useUpdateModelEndpointGatewayConfig. Uncomment to restore.

export {};

// // The model endpoint create/edit form's values, validation and spec.
//
// import type { PolicySelection } from "@agent-management-platform/shared-component";
// import {
//   RESERVED_MODEL_ENDPOINT,
//   type ModelEndpointDocument,
//   type ModelEndpointInboundFormat,
//   type ModelEndpointSpec,
//   type ModelEndpointTransformer,
// } from "@agent-management-platform/types";
// import {
//   DESCRIPTION_MAX,
//   DISPLAY_NAME_MAX,
//   DISPLAY_NAME_PATTERN,
//   IDENTIFIER_MAX,
//   IDENTIFIER_PATTERN,
//   VERSION_PATTERN,
// } from "./modelForm";
// import { policyFromSelection, selectionFromPolicy } from "./policies";
//
// export { DESCRIPTION_MAX, DISPLAY_NAME_MAX, IDENTIFIER_MAX };
//
// /** The gateway's limit on an API's base path. */
// export const CONTEXT_MAX = 200;
// export const RESERVED_CONTEXT = "/openai/v1";
// const CONTEXT_PATTERN = /^\/([a-zA-Z0-9_\-/]*[^/])?$/;
//
// /** The transformer version the gateway ships for the openai-to-* set. */
// export const DEFAULT_TRANSFORMER_VERSION = "v0";
//
// /** What an OpenAI-format endpoint gets when it names no transformers (the gateway's seed set). */
// export const DEFAULT_OPENAI_TRANSFORMERS: ReadonlyArray<ModelEndpointTransformer> = [
//   {
//     template: "azure-openai",
//     type: "openai-to-azure-openai-transformer",
//     version: DEFAULT_TRANSFORMER_VERSION,
//     params: { apiVersion: "{apiVersion}", pathSuffix: "/chat/completions" },
//   },
//   {
//     template: "anthropic",
//     type: "openai-to-anthropic-transformer",
//     version: DEFAULT_TRANSFORMER_VERSION,
//     params: { anthropicVersion: "{apiVersion:2023-06-01}" },
//   },
//   {
//     template: "gemini",
//     type: "openai-to-gemini-transformer",
//     version: DEFAULT_TRANSFORMER_VERSION,
//     params: { apiVersion: "{apiVersion:v1beta}" },
//   },
//   {
//     template: "awsbedrock",
//     type: "openai-to-bedrock-transformer",
//     version: DEFAULT_TRANSFORMER_VERSION,
//   },
//   {
//     template: "mistralai",
//     type: "openai-to-mistral-transformer",
//     version: DEFAULT_TRANSFORMER_VERSION,
//   },
// ];
//
// /**
//  * The endpoint entry for a transformer picked by policy name: the template it converts for and
//  * its preset settings, at the picked major version. Undefined for a transformer AMP can't place.
//  */
// export function transformerEntryFor(
//   policyName: string,
//   majorVersion: string,
// ): ModelEndpointTransformer | undefined {
//   const known = DEFAULT_OPENAI_TRANSFORMERS.find((t) => t.type === policyName);
//   return known ? { ...known, version: majorVersion } : undefined;
// }
//
// export const defaultTransformers = (format: ModelEndpointInboundFormat) =>
//   format === "openai" ? DEFAULT_OPENAI_TRANSFORMERS.map((t) => ({ ...t })) : [];
//
// /** Display names of the provider templates the default transformers name. */
// export const TEMPLATE_LABELS: Record<string, string> = {
//   openai: "OpenAI",
//   "azure-openai": "Azure OpenAI",
//   anthropic: "Anthropic",
//   gemini: "Gemini",
//   awsbedrock: "AWS Bedrock",
//   mistralai: "Mistral",
// };
//
// export const templateLabel = (template: string) => TEMPLATE_LABELS[template] ?? template;
//
// export interface ClientFormat {
//   value: ModelEndpointInboundFormat;
//   label: string;
//   description: string;
//   /** The chat call and the model list, relative to the base URL. */
//   paths: string[];
// }
//
// export const CLIENT_FORMATS: ReadonlyArray<ClientFormat> = [
//   {
//     value: "openai",
//     label: "OpenAI",
//     description: "OpenAI SDKs and any OpenAI-compatible client.",
//     paths: ["POST /chat/completions", "GET /models"],
//   },
//   {
//     value: "anthropic",
//     label: "Anthropic",
//     description: "Anthropic SDKs and Claude Code.",
//     paths: ["POST /v1/messages", "GET /v1/models"],
//   },
//   {
//     value: "gemini",
//     label: "Gemini",
//     description: "Google GenAI SDK.",
//     paths: ["POST /v1beta/models/{model}:generateContent", "GET /v1beta/models"],
//   },
// ];
//
// export const clientFormat = (value: ModelEndpointInboundFormat | undefined): ClientFormat =>
//   CLIENT_FORMATS.find((f) => f.value === (value ?? "openai")) ?? CLIENT_FORMATS[0];
//
// export interface EndpointFormValues {
//   displayName: string;
//   identifier: string;
//   context: string;
//   version: string;
//   description: string;
//   inboundFormat: ModelEndpointInboundFormat;
//   securityEnabled: boolean;
//   policies: PolicySelection[];
//   transformers: ModelEndpointTransformer[];
// }
//
// export type EndpointFormErrors = Partial<Record<string, string>>;
//
// export function emptyEndpointForm(): EndpointFormValues {
//   return {
//     displayName: "",
//     identifier: "",
//     context: "",
//     version: "v1.0",
//     description: "",
//     inboundFormat: "openai",
//     securityEnabled: true,
//     policies: [],
//     transformers: defaultTransformers("openai"),
//   };
// }
//
// export function endpointFormFromDocument(doc: ModelEndpointDocument): EndpointFormValues {
//   const { spec } = doc;
//   const format = spec.inboundFormat ?? "openai";
//   return {
//     displayName: spec.displayName,
//     identifier: doc.metadata.name,
//     context: spec.context,
//     version: spec.version,
//     description: spec.description ?? "",
//     inboundFormat: format,
//     securityEnabled: spec.security?.enabled !== false,
//     policies: (spec.policies ?? []).map(selectionFromPolicy),
//     transformers: spec.transformers
//       ? spec.transformers.map((t) => ({ ...t }))
//       : defaultTransformers(format),
//   };
// }
//
// /**
//  * True once every required field has a value: name, identifier (on create), context path,
//  * version, and a provider or template on each transformer. Format checks stay with
//  * validateEndpointForm.
//  */
// export function hasRequiredEndpointFields(
//   values: EndpointFormValues,
//   { isEdit = false }: { isEdit?: boolean } = {},
// ): boolean {
//   return (
//     Boolean(values.displayName.trim()) &&
//     (isEdit || Boolean(values.identifier.trim())) &&
//     Boolean(values.context.trim()) &&
//     Boolean(values.version.trim()) &&
//     values.transformers.every((t) => Boolean(t.provider || t.template))
//   );
// }
//
// export function validateEndpointForm(
//   values: EndpointFormValues,
//   { isEdit = false }: { isEdit?: boolean } = {},
// ): EndpointFormErrors {
//   const errors: EndpointFormErrors = {};
//   const displayName = values.displayName.trim();
//   if (!displayName) errors.displayName = "Enter a display name.";
//   else if (!DISPLAY_NAME_PATTERN.test(displayName)) {
//     errors.displayName = "Use letters, numbers, spaces, hyphens, underscores and dots.";
//   }
//   if (!isEdit) {
//     const id = values.identifier.trim();
//     if (!id) errors.identifier = "Enter an identifier.";
//     else if (id === RESERVED_MODEL_ENDPOINT) errors.identifier = "'openai' is reserved.";
//     else if (!IDENTIFIER_PATTERN.test(id)) {
//       errors.identifier = "Use lowercase letters, numbers and hyphens; start and end with a letter or number.";
//     }
//   }
//   const context = values.context.trim();
//   if (!context) errors.context = "Enter a context path, e.g. /partners/v1.";
//   else if (context.length > CONTEXT_MAX) errors.context = `Use at most ${CONTEXT_MAX} characters.`;
//   else if (context === RESERVED_CONTEXT) errors.context = `${RESERVED_CONTEXT} is reserved.`;
//   else if (!CONTEXT_PATTERN.test(context)) {
//     errors.context = "Start with /, use letters, numbers, -, _ and /, and don't end with /.";
//   }
//   if (!VERSION_PATTERN.test(values.version.trim())) errors.version = "Use the form v1.0.";
//   values.transformers.forEach((t, i) => {
//     if (!t.provider && !t.template) errors[`transformers.${i}`] = "Name a provider or a template.";
//   });
//   return errors;
// }
//
// export function endpointSpecFromForm(
//   values: EndpointFormValues,
//   gateways?: string[],
// ): ModelEndpointSpec {
//   const description = values.description.trim();
//   return {
//     displayName: values.displayName.trim(),
//     ...(description ? { description } : {}),
//     version: values.version.trim(),
//     context: values.context.trim(),
//     inboundFormat: values.inboundFormat,
//     security: { enabled: values.securityEnabled },
//     transformers: values.transformers.map((t) => ({ ...t })),
//     ...(values.policies.length ? { policies: values.policies.map(policyFromSelection) } : {}),
//     ...(gateways ? { gateways } : {}),
//   };
// }
//
// /** True when the list is the default set for the format, in any order. */
// export function isDefaultTransformerSet(
//   format: ModelEndpointInboundFormat,
//   transformers: ModelEndpointTransformer[],
// ): boolean {
//   const key = (t: ModelEndpointTransformer) =>
//     `${t.provider ?? ""}|${t.template ?? ""}|${t.type}|${t.version ?? ""}`;
//   const a = defaultTransformers(format).map(key).sort();
//   const b = transformers.map(key).sort();
//   return a.length === b.length && a.every((k, i) => k === b[i]);
// }
//
// /** The gateway's host part of a base URL, given the endpoint context it ends with. */
// export function gatewayOrigin(url: string, context: string): string {
//   return url.endsWith(context) ? url.slice(0, url.length - context.length) : url;
// }
