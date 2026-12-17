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
// [model-endpoint-pages] Held with useTransformerPoliciesCatalog. Uncomment to restore.

import { it } from "vitest";

it.skip("useTransformerPoliciesCatalog: held for the next cut", () => {});

// import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
//
// const modules = vi.hoisted(() => ({ installed: new Set(["ai-gateway"]) }));
// vi.mock("@agent-management-platform/views", () => ({
//   useSnackBar: () => ({ pushSnackBar: vi.fn() }),
//   useIsUIModuleInstalled: (id: string) => modules.installed.has(id),
// }));
// vi.mock("@agent-management-platform/auth", () => ({
//   useAuthHooks: () => ({ getToken: async () => "t", isAuthenticated: true, logout: vi.fn() }),
// }));
// vi.mock("../../acp-core/hooks/telemetry", () => ({
//   ConsoleAction: {}, markSessionExpired: vi.fn(), useTrack: () => ({ track: vi.fn() }),
// }));
//
// import { globalConfig } from "@agent-management-platform/types";
// import { cleanupHooks, flush, renderHook } from "../../test-utils/query-hooks";
// import type { GuardrailsCatalogResponse } from "./guardrails";
// import {
//   getTransformerPoliciesCatalogUrl,
//   useTransformerPoliciesCatalog,
// } from "./transformer-policies";
//
// const HUB = "https://hub.example/policies?categories=Guardrails,AI&limit=100";
// const fetchMock = vi.fn();
// const ok = (body: unknown) => new Response(JSON.stringify(body), { status: 200 });
// const policy = (name: string, categories: string[]) => ({
//   name, version: "0.10", displayName: name, description: "", provider: "WSO2", categories, isLatest: true,
// });
//
// beforeEach(() => {
//   vi.stubGlobal("fetch", fetchMock);
//   fetchMock.mockReset();
//   globalConfig.guardrailsCatalogUrl = HUB;
// });
//
// afterEach(() => {
//   cleanupHooks();
//   vi.unstubAllGlobals();
//   globalConfig.guardrailsCatalogUrl = "";
// });
//
// async function settle() {
//   const { qc } = await renderHook(() => useTransformerPoliciesCatalog());
//   await flush();
//   return qc.getQueryData<GuardrailsCatalogResponse>([
//     "LLM transformer policies catalog",
//     getTransformerPoliciesCatalogUrl(),
//   ]);
// }
//
// describe("useTransformerPoliciesCatalog", () => {
//   it("asks the hub for the LLM Transformation category only", () => {
//     const url = new URL(getTransformerPoliciesCatalogUrl());
//     expect(url.searchParams.get("categories")).toBe("LLM Transformation");
//     expect(url.searchParams.get("limit")).toBe("100");
//   });
//
//   it("keeps only the hub's transformers, each with an empty inline schema", async () => {
//     fetchMock.mockResolvedValue(ok({
//       count: 2,
//       data: [
//         policy("openai-to-gemini-transformer", ["AI", "LLM Transformation"]),
//         policy("set-headers", ["Transformation"]),
//       ],
//     }));
//     const data = await settle();
//     expect(fetchMock).toHaveBeenCalledWith(getTransformerPoliciesCatalogUrl(), {
//       headers: { Authorization: "Bearer t" },
//     });
//     expect(data?.data.map((p) => p.name)).toEqual(["openai-to-gemini-transformer"]);
//     expect(data?.data[0].parameters).toEqual({});
//   });
//
//   it("doesn't call anything when no hub is configured", async () => {
//     globalConfig.guardrailsCatalogUrl = "";
//     expect(getTransformerPoliciesCatalogUrl()).toBe("");
//     await settle();
//     expect(fetchMock).not.toHaveBeenCalled();
//   });
// });
