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
import { buildAgentMapLayout, summarizeAgentMap } from "./layout";
import type { AgentMapData } from "./types";

const data: AgentMapData = {
  agent: { name: "Notes Agent", subtitle: "External · A2A" },
  interfaces: [
    { binding: "JSON-RPC", url: "http://localhost:9199/rpc" },
    { binding: "HTTP+JSON", url: "http://localhost:9199/rest" },
  ],
  skills: [{ name: "Summarize notes" }, { name: "Extract action items" }, { name: "Assign owners" }],
  models: [{ id: "m1", name: "openai-gpt4o", subtitle: "OpenAI" }],
  mcpServers: [
    { id: "t1", name: "notes-mcp", subtitle: "4 tools" },
    { id: "t2", name: "github-mcp", subtitle: "12 tools" },
  ],
};

const byType = (nodes: ReturnType<typeof buildAgentMapLayout>["nodes"], type: string) =>
  nodes.filter((node) => node.type === type);

describe("buildAgentMapLayout", () => {
  it("draws one node per item, plus the agent and a label per group", () => {
    const { nodes } = buildAgentMapLayout(data);
    expect(byType(nodes, "agent")).toHaveLength(1);
    expect(byType(nodes, "interface")).toHaveLength(2);
    expect(byType(nodes, "skill")).toHaveLength(3);
    expect(byType(nodes, "resource")).toHaveLength(3);
    expect(byType(nodes, "groupLabel").map((node) => node.data)).toEqual([
      { group: "models", count: 1 },
      { group: "tools", count: 2 },
    ]);
  });

  it("puts interfaces left of the agent, skills right of it and resources below it", () => {
    const { nodes } = buildAgentMapLayout(data);
    const agent = byType(nodes, "agent")[0];
    for (const node of byType(nodes, "interface")) expect(node.position.x).toBeLessThan(agent.position.x);
    for (const node of byType(nodes, "skill")) expect(node.position.x).toBeGreaterThan(agent.position.x);
    for (const node of byType(nodes, "resource")) expect(node.position.y).toBeGreaterThan(agent.position.y);
  });

  it("centres the columns on the agent", () => {
    const { nodes } = buildAgentMapLayout(data);
    const agent = byType(nodes, "agent")[0];
    const skills = byType(nodes, "skill");
    const agentMid = agent.position.y + 124 / 2;
    const skillsMid = (skills[0].position.y + skills[2].position.y + 48) / 2;
    expect(skillsMid).toBeCloseTo(agentMid);
  });

  it("wires interfaces into the agent, the agent to skills, and resources to Models and Tools", () => {
    const { edges } = buildAgentMapLayout(data);
    expect(edges.filter((edge) => edge.targetHandle === "in")).toHaveLength(2);
    expect(edges.filter((edge) => edge.sourceHandle === "out")).toHaveLength(3);
    expect(edges.filter((edge) => edge.sourceHandle === "models").map((edge) => edge.target))
      .toEqual(["models:m1:0"]);
    expect(edges.filter((edge) => edge.sourceHandle === "tools").map((edge) => edge.target))
      .toEqual(["tools:t1:0", "tools:t2:1"]);
  });

  it("titles the interface and skill columns with their counts, above the first row", () => {
    const { nodes } = buildAgentMapLayout(data);
    const interfacesTitle = nodes.find((node) => node.id === "title:interfaces");
    const skillsTitle = nodes.find((node) => node.id === "title:skills");
    expect(interfacesTitle?.data).toEqual({ label: "Interfaces", count: 2 });
    expect(skillsTitle?.data).toEqual({ label: "Skills", count: 3 });
    const firstInterface = byType(nodes, "interface")[0];
    expect(interfacesTitle!.position.y).toBeLessThan(firstInterface.position.y);
    expect(interfacesTitle!.position.x).toBe(firstInterface.position.x);
  });

  it("leaves out the title of an empty column", () => {
    const { nodes } = buildAgentMapLayout({ ...data, interfaces: [], skills: [] });
    expect(byType(nodes, "columnTitle")).toEqual([]);
  });

  it("runs each group's wires along one bus line between its title and its items", () => {
    const { nodes, edges } = buildAgentMapLayout(data, { onAddModel: vi.fn() });
    const label = nodes.find((node) => node.id === "label:models")!;
    const item = nodes.find((node) => node.id === "models:m1:0")!;
    const groupEdges = edges.filter((edge) => edge.sourceHandle === "models");
    expect(groupEdges).toHaveLength(2);
    for (const edge of groupEdges) {
      expect(edge.type).toBe("bus");
      const { busY } = edge.data as { busY: number };
      // Below the title text (about 20px tall), above the items.
      expect(busY).toBeGreaterThan(label.position.y + 20);
      expect(busY).toBeLessThan(item.position.y);
    }
  });

  it("starts the MCP servers title right of the wire coming down from Tools", () => {
    const { nodes } = buildAgentMapLayout(data, { onAddModel: vi.fn(), onAddMcpServer: vi.fn() });
    const agent = byType(nodes, "agent")[0];
    const toolsWireX = agent.position.x + 340 * 0.75;
    const label = nodes.find((node) => node.id === "label:tools")!;
    expect(label.position.x).toBeGreaterThan(toolsWireX);
  });

  it("keeps every node clickable although the map is read-only", () => {
    // React Flow sets pointer-events: none on nodes that are neither selectable nor
    // draggable; the copy, open and add buttons inside them still need clicks.
    const { nodes } = buildAgentMapLayout(data, { onAddModel: vi.fn(), onAddInterface: vi.fn() });
    for (const node of nodes) expect(node.style).toEqual({ pointerEvents: "all" });
  });

  it("adds an Add node to a group only when it can add to it", () => {
    const onAddModel = vi.fn();
    const { nodes } = buildAgentMapLayout(data, { onAddModel });
    const adds = byType(nodes, "add");
    expect(adds.map((node) => node.id)).toEqual(["models:add"]);
    (adds[0].data as { onClick: () => void }).onClick();
    expect(onAddModel).toHaveBeenCalled();
  });

  it("offers to register interfaces in their place when there are none", () => {
    const onAddInterface = vi.fn();
    const { nodes, edges } = buildAgentMapLayout(
      { ...data, interfaces: [] },
      { onAddInterface, addInterfaceLabel: "Register card" },
    );
    const register = nodes.find((node) => node.id === "interface:register");
    expect(register?.data).toMatchObject({ label: "Register card", variant: "row" });
    expect(edges.some((edge) => edge.source === "interface:register")).toBe(true);
  });

  it("offers to add an interface below the existing ones", () => {
    const onAddInterface = vi.fn();
    const { nodes, edges } = buildAgentMapLayout(
      { agent: { name: "Bot" }, interfaces: [{ url: "http://a" }, { url: "http://b" }] },
      { onAddInterface },
    );
    expect(nodes.some((node) => node.id === "interface:register")).toBe(false);
    const add = nodes.find((node) => node.id === "interface:add");
    expect(add?.data).toMatchObject({ label: "Add interface", variant: "row", onClick: onAddInterface });
    const rows = nodes.filter((node) => node.type === "interface");
    expect(add!.position.y).toBeGreaterThan(Math.max(...rows.map((row) => row.position.y)));
    expect(add!.position.x).toBe(rows[0].position.x);
    expect(edges.some((edge) => edge.source === "interface:add" && edge.target === "agent")).toBe(true);
  });

  it("keeps resource ids unique when items share or lack an id", () => {
    const { nodes, edges } = buildAgentMapLayout({
      agent: { name: "Bot" },
      models: [{ id: "", name: "a" }, { id: "", name: "b" }],
    });
    const ids = nodes.filter((node) => node.type === "resource").map((node) => node.id);
    expect(new Set(ids).size).toBe(2);
    expect(new Set(edges.map((edge) => edge.id)).size).toBe(edges.length);
  });

  it("offers no interface add row without the action", () => {
    const { nodes } = buildAgentMapLayout({ agent: { name: "Bot" }, interfaces: [{ url: "http://a" }] });
    expect(nodes.some((node) => node.id.startsWith("interface:add"))).toBe(false);
  });

  it("draws just the agent when there is nothing else", () => {
    const { nodes, edges } = buildAgentMapLayout({ agent: { name: "Lonely" } });
    expect(nodes.map((node) => node.type)).toEqual(["agent"]);
    expect(edges).toEqual([]);
    expect(nodes[0].data).toMatchObject({ hasModelsOrTools: false });
  });

  it("gives every node and edge a unique id, even for repeated names", () => {
    const { nodes, edges } = buildAgentMapLayout({
      ...data,
      skills: [{ name: "Same" }, { name: "Same" }],
    });
    expect(new Set(nodes.map((node) => node.id)).size).toBe(nodes.length);
    expect(new Set(edges.map((edge) => edge.id)).size).toBe(edges.length);
  });
});

describe("buildAgentMapLayout: long lists", () => {
  const named = (prefix: string, count: number) =>
    Array.from({ length: count }, (_, i) => ({ id: `${prefix}${i}`, name: `${prefix}-${i}` }));

  it("draws five skills and folds the sixth into a +1 node that opens the full list", () => {
    const onShowAll = vi.fn();
    const { nodes, edges } = buildAgentMapLayout(
      { ...data, skills: named("skill", 6) },
      {},
      { onShowAll },
    );
    expect(byType(nodes, "skill")).toHaveLength(5);
    const more = nodes.find((node) => node.id === "skills:more")!;
    expect(more.data).toMatchObject({ kind: "skills", hidden: 1, variant: "row" });
    expect(edges.some((edge) => edge.target === "skills:more")).toBe(true);
    // The title still counts every skill.
    expect(nodes.find((node) => node.id === "title:skills")?.data).toEqual({
      label: "Skills",
      count: 6,
    });
    (more.data as { onClick: () => void }).onClick();
    expect(onShowAll).toHaveBeenCalledWith("skills");
  });

  it("shows exactly five without a +N node", () => {
    const { nodes } = buildAgentMapLayout(
      { ...data, interfaces: named("i", 5).map((x) => ({ url: x.name })) },
      {},
      { onShowAll: vi.fn() },
    );
    expect(byType(nodes, "interface")).toHaveLength(5);
    expect(byType(nodes, "more")).toEqual([]);
  });

  it("folds LLM providers into a +N circle placed before the Add node", () => {
    const { nodes } = buildAgentMapLayout(
      { ...data, models: named("m", 7) },
      { onAddModel: vi.fn() },
      { onShowAll: vi.fn() },
    );
    expect(byType(nodes, "resource").filter((n) => n.id.startsWith("models:"))).toHaveLength(5);
    const more = nodes.find((node) => node.id === "models:more")!;
    const add = nodes.find((node) => node.id === "models:add")!;
    expect(more.data).toMatchObject({ kind: "models", hidden: 2, variant: "circle" });
    expect(more.position.x).toBeLessThan(add.position.x);
    expect(nodes.find((node) => node.id === "label:models")?.data).toMatchObject({ count: 7 });
  });

  it("honours a different limit", () => {
    const { nodes } = buildAgentMapLayout(
      { ...data, skills: named("s", 4) },
      {},
      { onShowAll: vi.fn(), maxVisible: 2 },
    );
    expect(byType(nodes, "skill")).toHaveLength(2);
    expect(nodes.find((node) => node.id === "skills:more")?.data).toMatchObject({ hidden: 2 });
  });

  it("draws every item when nothing can show the full list", () => {
    const { nodes } = buildAgentMapLayout({ ...data, skills: named("s", 8) });
    expect(byType(nodes, "skill")).toHaveLength(8);
    expect(byType(nodes, "more")).toEqual([]);
  });
});

describe("buildAgentMapLayout: LLM providers and MCP servers stay apart", () => {
  // 5 LLM providers + Add, and an MCP group with only its Add node: the case where the wide
  // LLM group used to reach under Tools and the two bus lines ran together.
  const many = Array.from({ length: 5 }, (_, i) => ({ id: `m${i}`, name: `m-${i}` }));
  const layout = buildAgentMapLayout(
    { ...data, models: many, mcpServers: [] },
    { onAddModel: vi.fn(), onAddMcpServer: vi.fn() },
    { onShowAll: vi.fn() },
  );
  const agent = layout.nodes.find((node) => node.type === "agent")!;
  const centre = agent.position.x + 340 / 2;
  const modelsHandleX = agent.position.x + 340 * 0.25;
  const toolsHandleX = agent.position.x + 340 * 0.75;
  const centres = (prefix: string) =>
    layout.nodes.filter((node) => node.id.startsWith(prefix) && node.type !== undefined)
      .filter((node) => !node.id.startsWith("label:"))
      .map((node) => node.position.x + 128 / 2);

  it("puts every LLM provider left of the agent's centre and every MCP node right of it", () => {
    for (const x of centres("models:")) expect(x).toBeLessThan(centre);
    for (const x of centres("tools:")) expect(x).toBeGreaterThan(centre);
  });

  it("keeps the two bus lines from sharing any stretch", () => {
    // Each bus spans from its handle to its farthest item.
    const modelsBusRight = Math.max(modelsHandleX, ...centres("models:"));
    const toolsBusLeft = Math.min(toolsHandleX, ...centres("tools:"));
    expect(modelsBusRight).toBeLessThan(toolsBusLeft);
  });

  it("still shows the MCP servers group, with its Add node", () => {
    expect(layout.nodes.find((node) => node.id === "label:tools")?.data).toEqual({
      group: "tools",
      count: 0,
    });
    expect(layout.nodes.some((node) => node.id === "tools:add")).toBe(true);
  });
});

describe("buildAgentMapLayout · Models on a row under the LLM providers", () => {
  const withModels: AgentMapData = {
    ...data,
    gatewayModels: [
      { id: "g1", name: "chat" },
      { id: "g2", name: "support" },
    ],
  };
  const at = (nodes: ReturnType<typeof buildAgentMapLayout>["nodes"], id: string) =>
    nodes.find((node) => node.id === id)!.position;
  const x = (nodes: ReturnType<typeof buildAgentMapLayout>["nodes"], id: string) => at(nodes, id).x;

  it("titles the Models as their own group", () => {
    const { nodes } = buildAgentMapLayout(withModels);
    expect(byType(nodes, "groupLabel").map((node) => node.data)).toEqual([
      { group: "models", count: 1 },
      { group: "gatewayModels", count: 2 },
      { group: "tools", count: 2 },
    ]);
  });

  it("wires both rows from the LLMs connector, each along its own parallel bus line", () => {
    const { nodes, edges } = buildAgentMapLayout(withModels, {
      onAddModel: () => {},
      onAddGatewayModel: () => {},
    });
    const llmEdges = edges.filter((edge) => edge.sourceHandle === "models");
    expect(llmEdges.map((edge) => edge.target))
      .toEqual(["models:m1:0", "models:add", "gatewayModels:g1:0", "gatewayModels:g2:1", "gatewayModels:add"]);
    const busY = (target: string) =>
      (llmEdges.find((edge) => edge.target === target)!.data as { busY: number }).busY;
    // The Models row, its title and its bus all sit below the providers'.
    expect(at(nodes, "label:gatewayModels").y).toBeGreaterThan(at(nodes, "models:add").y);
    expect(busY("gatewayModels:g1:0")).toBeGreaterThan(at(nodes, "models:add").y);
    expect(busY("gatewayModels:g1:0")).toBeLessThan(at(nodes, "gatewayModels:g1:0").y);
    expect(busY("gatewayModels:g1:0")).toBe(busY("gatewayModels:add"));
    // Both rows end at the same x, left of the LLMs connector.
    const agent = nodes.find((node) => node.type === "agent")!;
    const llmsX = agent.position.x + 340 * 0.25;
    expect(x(nodes, "gatewayModels:add") + 128).toBe(x(nodes, "models:add") + 128);
    expect(x(nodes, "models:add") + 128).toBeLessThan(llmsX);
    expect(x(nodes, "label:gatewayModels")).toBe(x(nodes, "gatewayModels:g1:0"));
    // The MCP servers stay on the first row.
    expect(at(nodes, "tools:t1:0").y).toBe(at(nodes, "models:m1:0").y);
  });

  it("keeps the providers where they were when there are no Models", () => {
    const before = buildAgentMapLayout(data).nodes;
    const after = buildAgentMapLayout({ ...data, gatewayModels: [] }).nodes;
    expect(x(after, "models:m1:0")).toBe(x(before, "models:m1:0"));
    expect(after.some((node) => node.id === "label:gatewayModels")).toBe(false);
  });

  it("draws a Models group with only its Add node when it has none", () => {
    const { nodes } = buildAgentMapLayout(data, { onAddGatewayModel: () => {} });
    expect(nodes.find((node) => node.id === "label:gatewayModels")?.data).toEqual({
      group: "gatewayModels",
      count: 0,
    });
    expect(nodes.some((node) => node.id === "gatewayModels:add")).toBe(true);
  });
});

describe("summarizeAgentMap", () => {
  it("counts each kind, with singulars", () => {
    expect(summarizeAgentMap(data)).toBe(
      "2 interfaces · 3 skills · 1 LLM provider · 2 MCP servers",
    );
    expect(summarizeAgentMap({ ...data, gatewayModels: [{ id: "g1", name: "chat" }] })).toBe(
      "2 interfaces · 3 skills · 1 LLM provider · 1 model · 2 MCP servers",
    );
  });

  it("leaves out empty card fields but always counts LLM providers and MCP servers", () => {
    expect(summarizeAgentMap({ agent: { name: "x" } })).toBe("0 LLM providers · 0 MCP servers");
    expect(summarizeAgentMap({ agent: { name: "x" }, gatewayModels: [] })).toBe(
      "0 LLM providers · 0 models · 0 MCP servers",
    );
  });
});
