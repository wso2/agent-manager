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

import { describe, expect, it, vi } from "vitest";
import type { AgentConfigDocumentList } from "@agent-management-platform/types";
import {
  agentConfigDocumentFromCreateRequest,
  agentConfigDocumentFromUpdateRequest,
  agentConfigFromDocument,
  agentConfigListFromDocuments,
  listAllConfigDocuments,
} from "./agent-config-documents";

const policies = [{ name: "retry", version: "v1", paths: [] }];
const modelDoc = {
  apiVersion: "ai-control-plane.choreolabs.com/v1",
  kind: "AgentModelConfig" as const,
  metadata: { name: "chat", annotations: { "ai-control-plane.choreolabs.com/project-id": "p1" }, uid: "u1", creationTimestamp: "2026-01-01T00:00:00Z" },
  spec: { description: "d", providerName: "openai", configuration: { policies }, environmentVariables: [{ key: "url", name: "URL" }] },
  status: {
    url: "https://gw/x", proxyUuid: "px", proxyName: "chat-proxy", providerUuid: "pv",
    authInfo: { type: "api-key", in: "header", name: "X-Key" },
  },
};

describe("agentConfigDocumentFromCreateRequest", () => {
  it("binds the default environment's provider", () => {
    const doc = agentConfigDocumentFromCreateRequest("AgentModelConfig", "p1", "bot", {
      name: "chat", type: "llm", description: "d",
      envMappings: { dev: { providerName: "other", configuration: {} }, default: { providerName: "openai", configuration: { policies } } },
    } as never);
    expect(doc).toEqual({
      apiVersion: "ai-control-plane.choreolabs.com/v1",
      kind: "AgentModelConfig",
      metadata: { name: "chat", annotations: { "ai-control-plane.choreolabs.com/project-id": "p1", "ai-control-plane.choreolabs.com/agent": "bot" } },
      spec: { description: "d", providerName: "openai", configuration: { policies }, environmentVariables: undefined },
    });
  });

  it.each([
    [{ proxyName: "a" }], [{ proxyId: "a" }], [{ mcpProxyName: "a" }], [{ mcpProxyId: "a" }], [{ providerName: "a" }],
  ])("names an MCP config's proxy from %j", (mapping) => {
    const doc = agentConfigDocumentFromCreateRequest("AgentMcpConfig", "p1", "bot", {
      name: "tools", type: "mcp", envMappings: { only: { ...mapping, configuration: {} } },
    } as never);
    expect(doc.spec.proxyName).toBe("a");
    expect(doc.spec.providerName).toBeUndefined();
  });
});

describe("agentConfigDocumentFromUpdateRequest", () => {
  it("keeps what the update omits", () => {
    const doc = agentConfigDocumentFromUpdateRequest("AgentModelConfig", "p1", "bot", { description: "new" }, modelDoc);
    expect(doc.metadata).toEqual({ name: "chat", annotations: { "ai-control-plane.choreolabs.com/project-id": "p1", "ai-control-plane.choreolabs.com/agent": "bot" } });
    expect(doc.spec).toEqual({ ...modelDoc.spec, description: "new" });
    expect(doc).not.toHaveProperty("status");
  });

  it("renames and re-points the provider", () => {
    const doc = agentConfigDocumentFromUpdateRequest("AgentModelConfig", "p1", "bot", {
      name: "chat2", envMappings: { default: { providerName: "anthropic", configuration: {} } },
    } as never, modelDoc);
    expect(doc.metadata.name).toBe("chat2");
    expect(doc.spec.providerName).toBe("anthropic");
    expect(doc.spec.configuration).toEqual({});
  });
});

describe("agentConfigFromDocument", () => {
  it("maps the document to the default environment", () => {
    const c = agentConfigFromDocument(modelDoc, "bot");
    expect(c).toMatchObject({ uuid: "u1", name: "chat", agentId: "bot", type: "llm", projectName: "p1", description: "d" });
    expect(c.envMappings.default.configuration).toMatchObject({
      providerName: "openai", providerUuid: "pv", proxyUuid: "px", proxyName: "chat-proxy", url: "https://gw/x",
      authInfo: { type: "api-key", in: "header", name: "X-Key" }, policies,
    });
  });

  it("names an MCP config's proxy under every key the pages read", () => {
    const c = agentConfigFromDocument({ ...modelDoc, kind: "AgentMcpConfig", spec: { proxyName: "tools" } }, "bot");
    expect(c.type).toBe("mcp");
    expect(c.envMappings.default.configuration).toMatchObject({
      providerName: "tools", proxyName: "tools", proxyId: "tools", mcpProxyName: "tools", mcpProxyId: "tools",
    });
  });

  it("has no mapping when status carries only an update timestamp", () => {
    const unbound = { ...modelDoc, spec: { ...modelDoc.spec, providerName: "" }, status: { updateTimestamp: "2026-01-01T00:00:00Z" } };
    const c = agentConfigFromDocument(unbound, "bot");
    expect(c.envMappings).toEqual({});
    expect(c.updatedAt).toBe("2026-01-01T00:00:00Z");
  });

  it("renders a page as list items", () => {
    const page = agentConfigListFromDocuments({ count: 1, list: [modelDoc], pagination: { count: 1, offset: 0, limit: 20 } }, "bot");
    expect(page.pagination).toEqual({ count: 1, offset: 0, limit: 20 });
    expect(page.configs).toEqual([expect.objectContaining({ uuid: "u1", name: "chat", type: "llm", agentId: "bot" })]);
  });
});

describe("listAllConfigDocuments", () => {
  const doc = (i: number) => ({
    apiVersion: "v1",
    kind: "AgentModelConfig" as const,
    metadata: { name: `c${i}`, uid: `u${i}` },
    spec: {},
  });
  // A server holding `total` configs that answers pages of up to `limit`.
  const server = (total: number) =>
    vi.fn(async (_params: unknown, { limit, offset }: { limit: number; offset: number }) => {
      const list = Array.from({ length: Math.max(0, Math.min(limit, total - offset)) }, (_, i) =>
        doc(offset + i),
      );
      return {
        count: list.length,
        list,
        pagination: { count: list.length, limit, offset },
      } as AgentConfigDocumentList;
    });

  it("reads pages of 100 until a short one, so nothing past the first page is lost", async () => {
    const listPage = server(250);
    const all = await listAllConfigDocuments(listPage, {});
    expect(all.list).toHaveLength(250);
    expect(all.list[249].metadata.name).toBe("c249");
    expect(listPage.mock.calls.map(([, q]) => q.offset)).toEqual([0, 100, 200]);
  });

  it("makes one request when everything fits", async () => {
    const listPage = server(7);
    expect((await listAllConfigDocuments(listPage, {})).list).toHaveLength(7);
    expect(listPage).toHaveBeenCalledTimes(1);
  });

  it("stops at an empty page after an exact multiple of the page size", async () => {
    const listPage = server(200);
    expect((await listAllConfigDocuments(listPage, {})).list).toHaveLength(200);
    expect(listPage).toHaveBeenCalledTimes(3);
  });
});

describe("Model bindings", () => {
  const modelBound = {
    ...modelDoc,
    spec: { description: "d", modelName: "chat-standard", endpointName: "partners", environmentVariables: [] },
  };

  it("creates a Model binding with no per-agent configuration", () => {
    const doc = agentConfigDocumentFromCreateRequest("AgentModelConfig", "p1", "bot", {
      name: "chat", type: "llm", description: "d",
      envMappings: { default: { modelName: "chat-standard", endpointName: "partners", configuration: { policies } } },
    } as never);
    expect(doc.spec).toEqual({
      description: "d", modelName: "chat-standard", endpointName: "partners", environmentVariables: undefined,
    });
  });

  it("switches the endpoint of a Model binding on update, keeping it a Model binding", () => {
    const doc = agentConfigDocumentFromUpdateRequest("AgentModelConfig", "p1", "bot", {
      envMappings: { default: { modelName: "chat-standard", endpointName: "openai" } },
    } as never, modelBound as never);
    expect(doc.spec).toMatchObject({ modelName: "chat-standard", endpointName: "openai" });
    expect(doc.spec.providerName).toBeUndefined();
    expect(doc.spec.configuration).toBeUndefined();
  });

  it("keeps the bound Model when an update names no target", () => {
    const doc = agentConfigDocumentFromUpdateRequest("AgentModelConfig", "p1", "bot", {
      description: "new", envMappings: { default: { configuration: { policies } } },
    } as never, modelBound as never);
    expect(doc.spec).toEqual({
      description: "new", modelName: "chat-standard", endpointName: "partners", environmentVariables: [],
    });
  });

  it("reads the Model and endpoint back into the default mapping", () => {
    const config = agentConfigFromDocument({ ...modelBound, status: undefined } as never, "bot");
    expect(config.envMappings.default.configuration).toMatchObject({
      modelName: "chat-standard", endpointName: "partners",
    });
    expect(config.type).toBe("llm");
  });

  it("leaves provider bindings without Model fields", () => {
    const config = agentConfigFromDocument(modelDoc as never, "bot");
    expect(config.envMappings.default.configuration?.modelName).toBeUndefined();
  });
});
