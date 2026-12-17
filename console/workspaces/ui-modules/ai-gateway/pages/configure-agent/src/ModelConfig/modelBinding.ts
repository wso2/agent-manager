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

/* eslint-disable max-len -- commented-out code, kept as it was */
// [agent-model-binding] Agents calling Models is held for the next cut: uncomment to restore.
// Carried from the earlier Models UI, which bound a Model in the agent's model configuration
// (Model, endpoint and Model key). Its entry points were the Add/View model configuration pages
// (a Provider | Model choice), the configurations table's Type column and the agent map's Models arm.
//
// import { generatePath } from "react-router-dom";
// import { modelErrorFromError } from "@agent-management-platform/api-client";
// import { getErrorMessage } from "@agent-management-platform/shared-component";
// import {
//   absoluteRouteMap,
//   RESERVED_MODEL_ENDPOINT,
//   type AgentModelConfigListItem,
//   type AgentModelConfigResponse,
//   type ModelDocument,
//   type ModelEndpointDocument,
// } from "@agent-management-platform/types";
//
// /** The Model a model configuration binds, when it binds one instead of a provider. */
// export interface ModelBinding {
//   modelName: string;
//   /** The model endpoint the agent calls; the API defaults it to openai. */
//   endpointName: string;
// }
//
// type ConfigLike = Pick<AgentModelConfigListItem | AgentModelConfigResponse, "envMappings">;
//
// /**
//  * The Model a configuration binds, read from its (single) environment mapping.
//  * Undefined for a provider binding.
//  */
// export function modelBindingOf(config: ConfigLike | undefined | null): ModelBinding | undefined {
//   const mapping = Object.values(config?.envMappings ?? {})[0];
//   const modelName = mapping?.configuration?.modelName;
//   if (!modelName) return undefined;
//   return {
//     modelName,
//     endpointName: mapping?.configuration?.endpointName || RESERVED_MODEL_ENDPOINT,
//   };
// }
//
// /** The endpoints a Model is served on; the API defaults them to openai. */
// export function endpointsOf(model: ModelDocument | undefined): string[] {
//   const endpoints = model?.spec.endpoints;
//   return endpoints && endpoints.length > 0 ? endpoints : [RESERVED_MODEL_ENDPOINT];
// }
//
// /** "Display name · modelName", as the Model picker lists a Model. */
// export function modelOptionLabel(model: ModelDocument): string {
//   const display = model.spec.displayName || model.metadata.name;
//   return `${display} · ${model.spec.modelName}`;
// }
//
// /**
//  * Where the agent calls the endpoint: its base URL on a gateway the Model is
//  * deployed on, else on any gateway it has. Undefined while unknown.
//  */
// export function endpointUrlFor(
//   endpoint: ModelEndpointDocument | undefined,
//   model: ModelDocument | undefined,
// ): string | undefined {
//   const urls = endpoint?.status?.baseUrls ?? [];
//   if (urls.length === 0) return undefined;
//   const deployedOn = new Set(
//     (model?.status?.gateways ?? [])
//       .filter((g) => g.status === "DEPLOYED")
//       .map((g) => g.gatewayId),
//   );
//   return (urls.find((u) => deployedOn.has(u.gatewayId)) ?? urls[0]).url;
// }
//
// /** The Model's page in the Models area. */
// export function modelViewHref(orgId: string, modelName: string): string {
//   return generatePath(absoluteRouteMap.children.org.children.models.children.view.path, {
//     orgId,
//     modelId: modelName,
//   });
// }
//
// /**
//  * A readable message for a failed save of a model configuration, for the
//  * refusals Models add; other errors keep their own message.
//  */
// export function describeConfigSaveError(error: unknown): string {
//   const refused = modelErrorFromError(error);
//   const message = getErrorMessage(error);
//   switch (refused?.code) {
//     case "MODEL_NOT_FOUND":
//       return "That model no longer exists. Pick another model.";
//     case "MODEL_NOT_AVAILABLE":
//       return "That model isn't deployed on a gateway this agent can reach. Deploy it, or pick another model.";
//     case "PROVIDER_MODELS_ONLY":
//       return "This LLM service provider is Models only: it has no route an agent can call. Use a model that targets it instead.";
//     default:
//       break;
//   }
//   if (/spec\.configuration/.test(message)) {
//     return "A model configuration takes no guardrails or resilience settings: the model's own policies apply.";
//   }
//   return message;
// }
