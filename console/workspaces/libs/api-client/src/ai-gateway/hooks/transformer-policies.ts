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
// [model-endpoint-pages] Held with the model endpoint form, its only caller. It fetched the policy
// hub from the browser, and the console no longer calls the hub (amp-2.x serves the merged policy
// catalog from the service): on restore, list the "LLM Transformation" policies through the service's
// catalog instead of globalConfig.guardrailsCatalogUrl. Uncomment to restore.

export {};

// import { useAuthHooks } from "@agent-management-platform/auth";
// import { globalConfig } from "@agent-management-platform/types";
// import { useApiQuery } from "../../shared/react-query-notifications";
// import { useUIModulePresent } from "../../shared/useUIModulePresent";
// import type { GuardrailDefinition, GuardrailsCatalogResponse } from "./guardrails";
//
// /** The policy hub category the model endpoint transformers are published under. */
// export const LLM_TRANSFORMATION_CATEGORY = "LLM Transformation";
//
// /** The hub catalog URL, narrowed to the transformer category; "" when no hub is configured. */
// export function getTransformerPoliciesCatalogUrl(): string {
//   const url = globalConfig.guardrailsCatalogUrl;
//   if (!url) return "";
//   try {
//     const transformersUrl = new URL(url);
//     transformersUrl.searchParams.set("categories", LLM_TRANSFORMATION_CATEGORY);
//     transformersUrl.searchParams.set("limit", "100");
//     return transformersUrl.toString();
//   } catch {
//     return "";
//   }
// }
//
// /**
//  * The model endpoint transformers the policy hub lists under "LLM Transformation". Each comes
//  * with an empty inline schema: a transformer has no settings to fill in when it's picked, so
//  * the picker never fetches its definition.
//  */
// export function useTransformerPoliciesCatalog(enabled = true) {
//   const gatewayPresent = useUIModulePresent("ai-gateway");
//   const url = getTransformerPoliciesCatalogUrl();
//   const { getToken } = useAuthHooks();
//
//   return useApiQuery<GuardrailsCatalogResponse>({
//     queryKey: ["LLM transformer policies catalog", url],
//     enabled: gatewayPresent && enabled && Boolean(url),
//     queryFn: async () => {
//       const token = await getToken();
//       const res = await fetch(url, {
//         headers: token ? { Authorization: `Bearer ${token}` } : undefined,
//       });
//       if (!res.ok) {
//         throw new Error(`Failed to load transformers from the policy hub (${res.status}).`);
//       }
//       const catalog = (await res.json()) as GuardrailsCatalogResponse;
//       const data: GuardrailDefinition[] = (catalog.data ?? [])
//         // The hub filters by category; checking again guards against a hub that ignores it.
//         .filter((p) => p.categories?.includes(LLM_TRANSFORMATION_CATEGORY))
//         .map((p) => ({ ...p, parameters: {}, systemParameters: {} }));
//       return { count: data.length, data };
//     },
//   });
// }
