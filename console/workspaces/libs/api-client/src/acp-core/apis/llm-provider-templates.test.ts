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

import { beforeEach, describe, expect, it, vi } from "vitest";
import { httpDELETE, httpGET, httpPOST, httpPUT } from "../../shared/utils";
import { describeHttpCases, type HttpMocks } from "../../test-utils/http-cases";
import {
  createLLMProviderTemplate,
  deleteLLMProviderTemplate,
  getLLMProviderTemplate,
  listLLMProviderTemplates,
  templateDocumentFromRequest,
  releaseLLMProviderTemplate,
  templateFromDocument,
  templateListFromDocuments,
  updateLLMProviderTemplate,
} from "./llm-provider-templates";

vi.mock("../../shared/utils", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../shared/utils")>()),
  httpGET: vi.fn(),
  httpPOST: vi.fn(),
  httpPUT: vi.fn(),
  httpDELETE: vi.fn(),
}));

const getToken = async () => "jwt";
const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });
const httpMocks = {
  GET: vi.mocked(httpGET),
  POST: vi.mocked(httpPOST),
  PUT: vi.mocked(httpPUT),
  DELETE: vi.mocked(httpDELETE),
} as unknown as HttpMocks;

beforeEach(() => {
  vi.mocked(httpGET).mockReset().mockImplementation(async () => json({}));
  vi.mocked(httpPOST).mockReset().mockImplementation(async () => json({}, 201));
  vi.mocked(httpPUT).mockReset().mockImplementation(async () => json({}));
  const noContent = () => new Response(null, { status: 204 });
  vi.mocked(httpDELETE).mockReset().mockImplementation(async () => noContent());
});

const TEMPLATES = "/api/v1/llm-provider-templates";
const org = { orgName: "acme corp" };

describe("template document conversion", () => {
  const tdoc = {
    apiVersion: "ai-control-plane.choreolabs.com/v1" as const,
    kind: "LlmProviderTemplate" as const,
    metadata: {
      name: "openai",
      uid: "3f2c1a9e-0000-4000-8000-000000000002",
      creationTimestamp: "2026-11-01T10:00:00Z",
    },
    status: { updateTimestamp: "2026-11-02T10:00:00Z", createdBy: "admin" },
    spec: {
      displayName: "OpenAI",
      description: "Default OpenAI template",
      metadata: { endpointUrl: "https://api.openai.com", logoUrl: "https://cdn/openai.svg" },
    },
  };

  it("maps the handle and label onto the flat template", () => {
    expect(templateFromDocument(tdoc)).toEqual({
      uuid: "3f2c1a9e-0000-4000-8000-000000000002",
      id: "openai",
      name: "OpenAI",
      description: "Default OpenAI template",
      createdBy: "admin",
      metadata: tdoc.spec.metadata,
      createdAt: "2026-11-01T10:00:00Z",
      updatedAt: "2026-11-02T10:00:00Z",
    });
  });

  it("falls back to empty server fields when the document leaves them out", () => {
    const bare = templateFromDocument({ ...tdoc, metadata: { name: "t" }, status: undefined });
    expect(bare).toMatchObject({ uuid: "", id: "t", createdAt: "", updatedAt: "" });
  });

  it("reads list pagination, falling back to the page when the server omits it", () => {
    const paged = templateListFromDocuments({
      list: [tdoc],
      pagination: { total: 7, limit: 1, offset: 3 },
    });
    expect(paged).toMatchObject({ total: 7, limit: 1, offset: 3 });
    expect(paged.templates[0].id).toBe("openai");
    const unpaged = templateListFromDocuments({ list: [tdoc] });
    expect(unpaged).toMatchObject({ total: 1, limit: 1, offset: 0 });
  });

  it("builds a document with the handle as metadata.name", () => {
    const d = templateDocumentFromRequest({ id: "custom", name: "Custom", description: "d" });
    expect(d).toEqual({
      apiVersion: "ai-control-plane.choreolabs.com/v1",
      kind: "LlmProviderTemplate",
      metadata: { name: "custom" },
      spec: { displayName: "Custom", description: "d" },
    });
  });
});

const MANAGED = {
    manager: "ai-gateway",
    managerDisplayName: "AI Gateway",
    managerActive: true,
    sourceLabel: "prod-eu",
    editableFields: ["description"],
  };
const releasedTemplate = {
  apiVersion: "ai-control-plane.choreolabs.com/v1" as const,
  kind: "LlmProviderTemplate" as const,
  metadata: { name: "t" },
  status: { managed: MANAGED },
  spec: { displayName: "T" },
};

describeHttpCases("LLM provider template API", httpMocks, [
  {
    name: "releaseLLMProviderTemplate posts to the release route and returns the template",
    call: () => releaseLLMProviderTemplate({ ...org, templateId: "t/1" }, getToken),
    method: "POST", url: `${TEMPLATES}/t%2F1/release`,
    response: releasedTemplate, expected: templateFromDocument(releasedTemplate),
  },
  {
    name: "listLLMProviderTemplates with paging",
    call: () => listLLMProviderTemplates(org, { limit: 5, offset: 10 }, getToken),
    method: "GET", url: `${TEMPLATES}`, searchParams: { limit: "5", offset: "10" },
  },
  {
    name: "listLLMProviderTemplates without paging",
    call: () => listLLMProviderTemplates(org, undefined, getToken),
    method: "GET", url: `${TEMPLATES}`,
  },
  {
    name: "createLLMProviderTemplate",
    call: () => createLLMProviderTemplate(org, { id: "t" } as never, getToken),
    method: "POST", url: `${TEMPLATES}`, body: { id: "t" },
  },
  {
    name: "getLLMProviderTemplate",
    call: () => getLLMProviderTemplate({ ...org, templateId: "t/1" }, getToken),
    method: "GET", url: `${TEMPLATES}/t%2F1`,
  },
  {
    name: "updateLLMProviderTemplate",
    call: () => updateLLMProviderTemplate({ ...org, templateId: "t/1" }, { name: "T" } as never, getToken),
    method: "PUT", url: `${TEMPLATES}/t%2F1`, body: { name: "T" },
  },
  {
    name: "deleteLLMProviderTemplate",
    call: () => deleteLLMProviderTemplate({ ...org, templateId: "t/1" }, getToken),
    method: "DELETE", url: `${TEMPLATES}/t%2F1`, returnsBody: false,
  },
]);

describe("managed templates", () => {
  it("carries status.managed onto the flat template", () => {
    expect(templateFromDocument(releasedTemplate).managed).toEqual(MANAGED);
    expect(templateFromDocument({ ...releasedTemplate, status: undefined }).managed)
      .toBeUndefined();
  });
});
