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

import { afterEach, describe, expect, it, vi } from "vitest";

const modules = vi.hoisted(() => ({ installed: new Set<string>() }));
vi.mock("@agent-management-platform/views", () => ({
  useSnackBar: () => ({ pushSnackBar: vi.fn() }),
  useIsUIModuleInstalled: (id: string) => modules.installed.has(id),
}));
vi.mock("@agent-management-platform/auth", () => ({
  useAuthHooks: () => ({
    getToken: async () => "t", isAuthenticated: true, logout: vi.fn(), userInfo: { orgId: "org-1" },
  }),
}));
vi.mock("../../acp-core/hooks/telemetry", () => ({
  ConsoleAction: {}, markSessionExpired: vi.fn(), useTrack: () => ({ track: vi.fn() }),
}));
vi.mock("../apis/llm-providers", async (importOriginal) => ({
  // The document conversions stay real; only the requests are mocked.
  ...(await importOriginal<object>()),
  createLLMProvider: vi.fn(),
  deleteLLMProvider: vi.fn(),
  getLLMProvider: vi.fn(),
  releaseLLMProvider: vi.fn(),
  listLLMProviders: vi.fn(),
  updateLLMProvider: vi.fn(),
}));
vi.mock("../apis/llm-provider-templates", async (importOriginal) => ({
  ...(await importOriginal<object>()),
  createLLMProviderTemplate: vi.fn(),
  deleteLLMProviderTemplate: vi.fn(),
  getLLMProviderTemplate: vi.fn(),
  releaseLLMProviderTemplate: vi.fn(),
  listLLMProviderTemplates: vi.fn(),
  updateLLMProviderTemplate: vi.fn(),
}));

import * as api from "../apis/llm-providers";
import * as tapi from "../apis/llm-provider-templates";
import { describeMutationHooks, describeQueryHooks } from "../../test-utils/hook-cases";
import { cleanupHooks, runMutation } from "../../test-utils/query-hooks";
import {
  useCreateLLMProvider,
  useDeleteLLMProvider,
  useGetLLMProvider,
  useListLLMProviders,
  useReleaseLLMProvider,
  useUpdateLLMProvider,
} from "./llm-providers";
import {
  useCreateLLMProviderTemplate,
  useDeleteLLMProviderTemplate,
  useGetLLMProviderTemplate,
  useListLLMProviderTemplates,
  useReleaseLLMProviderTemplate,
  useUpdateLLMProviderTemplate,
} from "./llm-provider-templates";

// Providers and templates are core: their hooks run with no AI Gateway module installed.
const m = vi.mocked(api);
const t = vi.mocked(tapi);
const org = { orgName: "o" };
const prov = { orgName: "o", providerId: "openai" };
const tpl = { orgName: "o", templateId: "t1" };
const page = { limit: 10, offset: 0 };
const doc = {
  apiVersion: "ai-control-plane.choreolabs.com/v1",
  kind: "LlmProvider",
  metadata: { name: "openai", uid: "u-1", creationTimestamp: "2026-11-01T00:00:00Z" },
  spec: { displayName: "OpenAI", template: "openai", upstream: {} },
};
const flat = api.providerFromDocument(doc as never);
const tdoc = {
  apiVersion: "ai-control-plane.choreolabs.com/v1",
  kind: "LlmProviderTemplate",
  metadata: { name: "t1", uid: "u-2" },
  spec: { displayName: "T1" },
};
const tflat = tapi.templateFromDocument(tdoc as never);

describeQueryHooks("LLM provider queries (core)", [
  {
    name: "useListLLMProviderTemplates flattens the documents",
    use: () => useListLLMProviderTemplates(org, page),
    api: t.listLLMProviderTemplates, args: [org, page], key: ["llm-provider-templates", org, page],
    data: { list: [tdoc], pagination: { total: 4, limit: 10, offset: 0 } },
    expected: { templates: [tflat], total: 4, limit: 10, offset: 0 },
    idle: [() => useListLLMProviderTemplates({ orgName: "" })],
  },
  {
    name: "useGetLLMProviderTemplate flattens the document",
    use: () => useGetLLMProviderTemplate(tpl),
    api: t.getLLMProviderTemplate, args: [tpl], key: ["llm-provider-template", tpl], data: tdoc, expected: tflat,
    idle: [() => useGetLLMProviderTemplate({ ...tpl, templateId: "" })],
  },
  {
    name: "useListLLMProviders flattens the documents",
    use: () => useListLLMProviders(org, page),
    api: m.listLLMProviders, args: [org, page], key: ["llm-providers", org, page],
    data: { list: [doc], pagination: { total: 9, limit: 10, offset: 0 } },
    expected: { providers: [flat], total: 9, limit: 10, offset: 0 },
    idle: [() => useListLLMProviders({ orgName: "" })],
  },
  {
    name: "useGetLLMProvider flattens the document",
    use: () => useGetLLMProvider(prov),
    api: m.getLLMProvider, args: [prov], key: ["llm-provider", prov], data: doc, expected: flat,
    idle: [() => useGetLLMProvider({ ...prov, providerId: "" })],
  },
]);

const SEEDED = {
  templates: ["llm-provider-templates", org],
  template: ["llm-provider-template", tpl],
  providers: ["llm-providers", org],
  provider: ["llm-provider", prov],
  catalog: ["catalog", "llm-providers"],
  deployments: ["llm-deployments", prov],
} as const;

const createBody = { id: "openai", name: "OpenAI", template: "openai", upstream: {} };
const updateBody = { id: "openai", name: "OpenAI 2" };

describeMutationHooks("LLM provider mutations (core)", SEEDED, [
  {
    name: "useCreateLLMProviderTemplate posts a document", use: useCreateLLMProviderTemplate, api: t.createLLMProviderTemplate,
    variables: { params: org, body: { id: "t1", name: "T1" } },
    args: [org, tapi.templateDocumentFromRequest({ id: "t1", name: "T1" })],
    response: tdoc, expected: tflat, invalidates: ["templates"],
  },
  {
    name: "useUpdateLLMProviderTemplate puts a document", use: useUpdateLLMProviderTemplate, api: t.updateLLMProviderTemplate,
    variables: { params: tpl, body: { id: "t1", name: "T1" } },
    args: [tpl, tapi.templateDocumentFromRequest({ id: "t1", name: "T1" })],
    response: tdoc, expected: tflat, invalidates: ["templates", "template"],
  },
  {
    name: "useDeleteLLMProviderTemplate", use: useDeleteLLMProviderTemplate, api: t.deleteLLMProviderTemplate,
    variables: tpl, args: [tpl], invalidates: ["templates"],
  },
  {
    name: "useCreateLLMProvider posts a document and returns the flat provider",
    use: useCreateLLMProvider, api: m.createLLMProvider,
    variables: { params: org, body: createBody },
    args: [org, api.documentFromCreateRequest(createBody)],
    response: doc, expected: flat, invalidates: ["providers", "catalog"],
  },
  {
    name: "useUpdateLLMProvider puts a document named by the handle",
    use: useUpdateLLMProvider, api: m.updateLLMProvider,
    variables: { params: { ...prov, providerId: "u-1" }, body: updateBody },
    args: [{ ...prov, providerId: "u-1" }, api.documentFromUpdateRequest("openai", updateBody)],
    response: doc, expected: flat, invalidates: ["providers", "provider", "deployments"],
  },
  {
    name: "useDeleteLLMProvider", use: useDeleteLLMProvider, api: m.deleteLLMProvider,
    variables: prov, args: [prov], invalidates: ["providers"],
  },
  {
    name: "useReleaseLLMProvider", use: useReleaseLLMProvider, api: m.releaseLLMProvider,
    variables: prov, args: [prov], response: flat, expected: flat,
    invalidates: ["providers", "provider"],
  },
  {
    name: "useReleaseLLMProviderTemplate", use: useReleaseLLMProviderTemplate, api: t.releaseLLMProviderTemplate,
    variables: tpl, args: [tpl], response: tflat, expected: tflat, invalidates: ["templates", "template"],
  },
]);

describe("useUpdateLLMProvider without a handle", () => {
  afterEach(() => cleanupHooks());

  it("refuses before sending anything, since metadata.name must be the handle", async () => {
    m.updateLLMProvider.mockReset();
    const { error, invalidated } = await runMutation(
      useUpdateLLMProvider, { params: prov, body: { name: "No handle" } }, SEEDED,
    );
    expect((error as Error).message).toMatch(/handle is required/);
    expect(m.updateLLMProvider).not.toHaveBeenCalled();
    expect(invalidated).toEqual([]);
  });
});
