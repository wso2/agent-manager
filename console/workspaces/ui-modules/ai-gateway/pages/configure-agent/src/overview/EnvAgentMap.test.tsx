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

import { act, fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter, useLocation } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { ReactNode } from "react";

type Item = {
  uuid: string;
  name: string;
  type: string;
  envMappings?: Record<string, { configuration: Record<string, string> }>;
};

const state = vi.hoisted(() => ({
  canWrite: true,
  modelRead: true,
  agent: {} as Record<string, unknown>,
  card: { data: undefined as unknown, isLoading: false, isError: false },
  llmList: { data: undefined as unknown, isError: false },
  mcpList: { data: undefined as unknown, isError: false },
  fullListsPending: false,
  mapProps: undefined as undefined | Record<string, unknown>,
}));

vi.mock("@agent-management-platform/api-client", () => ({
  useGetAgent: () => ({ data: state.agent }),
  // Like the real hook, a disabled query (not an A2A agent) has no data.
  useGetAgentCard: (_params: unknown, options?: { enabled?: boolean }) =>
    options?.enabled === false ? { data: undefined, isLoading: false, isError: false } : state.card,
  // The setup state checks for any config with a one-item page; the map lists every page.
  useListAgentModelConfigs: () => state.llmList,
  useListAgentMCPConfigs: () => state.mcpList,
  // The map's full lists can still be loading after the setup state's one-item pages land.
  useListAllAgentModelConfigs: () =>
    state.fullListsPending ? { data: undefined, isError: false } : state.llmList,
  useListAllAgentMCPConfigs: () => state.mcpList,
  useListCatalogLLMProviders: () => ({
    data: { entries: [{ handle: "openai-prov", template: "openai" }] },
  }),
  useListLLMProviderTemplates: () => ({
    data: { templates: [{ id: "openai", name: "OpenAI", metadata: { logoUrl: "/openai.svg" } }] },
  }),
  // No per-config hooks (config details, MCP proxies): the map is built from the two
  // config lists, and calling anything else would fail here.
}));
vi.mock("@agent-management-platform/feature-management", () => ({
  useResourceAccess: () => ({ canWrite: state.canWrite }),
  useFeatureAccess: (key: string) => (key === "model_read" ? state.modelRead : true),
}));
// The map itself is tested in shared-component; here, what the panel hands it.
vi.mock("@agent-management-platform/shared-component", async (importOriginal) => ({
  ...(await importOriginal<object>()),
  AgentMap: (props: Record<string, unknown> & { actions?: ReactNode }) => {
    state.mapProps = props;
    return <div data-testid="agent-map">{props.actions}</div>;
  },
}));

import { EnvAgentMap } from "./EnvAgentMap";

const BASE = "/org/o/project/p/agents/a";
const EXTERNAL = {
  displayName: "Notes Agent",
  provisioning: { type: "external" },
  agentType: { type: "external-agent-api" },
};
const PLATFORM_CHAT = {
  displayName: "Chat Bot",
  provisioning: { type: "internal" },
  agentType: { type: "agent-api", subType: "chat-api" },
};

const list = (items: Item[]) => ({
  data: { configs: items, pagination: { count: items.length } },
  isError: false,
});
// Bindings as the real list converter writes them: under the org's one environment,
// "default", whatever environment the overview is showing.
const llm = (uuid: string, name: string, env = "default", providerName = "openai-prov"): Item => ({
  uuid,
  name,
  type: "llm",
  envMappings: { [env]: { configuration: { providerName } } },
});
const mcp = (
  uuid: string,
  name: string,
  configuration: Record<string, string>,
  env = "default",
): Item => ({
  uuid,
  name,
  type: "mcp",
  envMappings: { [env]: { configuration } },
});

const Where = () => {
  const location = useLocation();
  return <div data-testid="where">{`${location.pathname}${location.search}`}</div>;
};

const renderPanel = (external = true) =>
  render(
    <MemoryRouter initialEntries={[BASE]}>
      <EnvAgentMap orgId="o" projectId="p" agentId="a" envId="dev" external={external} />
      <Where />
    </MemoryRouter>,
  );

type MapNode = {
  name: string;
  subtitle?: string;
  avatarSrc?: string;
  avatarIcon?: unknown;
  onClick?: () => void;
};
const map = () => state.mapProps as Record<string, never> & {
  models: MapNode[];
  gatewayModels?: MapNode[];
  mcpServers: { name: string; subtitle?: string; onClick?: () => void }[];
};

beforeEach(() => {
  state.canWrite = true;
  state.modelRead = true;
  state.agent = EXTERNAL;
  state.card = {
    data: {
      card: {
        supportedInterfaces: [{ url: "http://localhost:9199/rpc", protocolBinding: "JSONRPC" }],
        skills: [{ name: "Summarize notes" }],
      },
    },
    isLoading: false,
    isError: false,
  };
  state.llmList = list([llm("l1", "chat")]);
  state.mcpList = list([]);
  state.mapProps = undefined;
  state.fullListsPending = false;
});

describe("EnvAgentMap", () => {
  it("draws the agent with its card's interfaces and skills", () => {
    renderPanel();
    expect(map().agent).toEqual({ name: "Notes Agent", subtitle: "External · A2A" });
    expect(map().interfaces).toEqual([
      { url: "http://localhost:9199/rpc", binding: "JSONRPC" },
    ]);
    expect(map().skills).toEqual([{ name: "Summarize notes" }]);
  });

  it("shows the bound LLM providers with their logos, and leaves out an unbound one", () => {
    state.llmList = list([llm("l1", "chat"), { uuid: "l3", name: "unbound", type: "llm" }]);
    renderPanel();
    expect(map().models.map((m) => [m.name, m.subtitle, m.avatarSrc])).toEqual([
      ["chat", "OpenAI", "/openai.svg"],
    ]);
  });

  it("opens an LLM provider from the map", () => {
    renderPanel();
    act(() => map().models[0].onClick?.());
    expect(screen.getByTestId("where")).toHaveTextContent(
      `${BASE}/configure/llm-providers/view/l1`,
    );
  });

  it("shows a Model binding in the Models group, opening the Model's page", () => {
    state.llmList = list([
      {
        uuid: "l9",
        name: "support-llm",
        type: "llm",
        envMappings: { default: { configuration: { modelName: "support-router", endpointName: "partners" } } },
      },
    ]);
    renderPanel();
    expect(map().models).toEqual([]);
    const node = map().gatewayModels![0];
    expect(node.name).toBe("support-llm");
    // The group says Model, so the node doesn't repeat it.
    expect(node.subtitle).toBe("support-router · partners");
    expect(node.avatarIcon).toBeTruthy();
    act(() => node.onClick?.());
    expect(screen.getByTestId("where")).toHaveTextContent("/org/o/models/view/support-router");
  });

  it("opens a Model binding's configuration without access to Models", () => {
    state.modelRead = false;
    state.llmList = list([
      {
        uuid: "l9",
        name: "support-llm",
        type: "llm",
        envMappings: { default: { configuration: { modelName: "support-router" } } },
      },
    ]);
    renderPanel();
    expect(map().gatewayModels![0].subtitle).toBe("support-router · openai");
    act(() => map().gatewayModels![0].onClick?.());
    expect(screen.getByTestId("where")).toHaveTextContent(
      `${BASE}/configure/llm-providers/view/l9`,
    );
  });

  it("names a provider that isn't in the catalog by its handle", () => {
    state.llmList = list([llm("l1", "chat", "default", "custom-prov")]);
    renderPanel();
    expect(map().models.map((m) => [m.name, m.subtitle, m.avatarSrc])).toEqual([
      ["chat", "custom-prov", undefined],
    ]);
  });

  it("shows every MCP server from the list, with the server it binds to", () => {
    state.mcpList = list([
      mcp("m1", "notes-mcp", { proxyName: "multi-agent-notes-mcp" }),
      mcp("m2", "github-mcp", { proxyId: "multi-agent-github-mcp" }),
      { uuid: "m3", name: "unbound", type: "mcp" },
    ]);
    renderPanel();
    expect(map().mcpServers.map((m) => [m.name, m.subtitle])).toEqual([
      ["notes-mcp", "multi-agent-notes-mcp"],
      ["github-mcp", "multi-agent-github-mcp"],
    ]);
    // MCP servers have no logo: a plain initial, no brand colour.
    expect(map().mcpServers[0]).not.toHaveProperty("avatarColor");
  });

  it("lists the bindings the real list converter produces, whatever the environment's name", async () => {
    // The real converter, not hand-built fixtures: it keys every binding by "default", while
    // the overview passes the environment it shows (here "dev", as renderPanel does).
    const { agentConfigListFromDocuments } = await vi.importActual<
      typeof import("@agent-management-platform/api-client")
    >("@agent-management-platform/api-client");
    const doc = (kind: "AgentModelConfig" | "AgentMcpConfig", name: string, spec: object) => ({
      apiVersion: "ai-control-plane.choreolabs.com/v1",
      kind,
      metadata: { name, uid: `uid-${name}` },
      spec,
    });
    state.llmList = {
      data: agentConfigListFromDocuments(
        { count: 1, list: [doc("AgentModelConfig", "chat", { providerName: "openai-prov" })], pagination: { count: 1, limit: 100, offset: 0 } } as never,
        "a",
      ),
      isError: false,
    };
    state.mcpList = {
      data: agentConfigListFromDocuments(
        { count: 1, list: [doc("AgentMcpConfig", "notes-mcp", { proxyName: "notes-proxy" })], pagination: { count: 1, limit: 100, offset: 0 } } as never,
        "a",
      ),
      isError: false,
    };
    renderPanel();
    expect(map().models.map((m) => [m.name, m.subtitle])).toEqual([["chat", "OpenAI"]]);
    expect(map().mcpServers.map((m) => [m.name, m.subtitle])).toEqual([
      ["notes-mcp", "notes-proxy"],
    ]);
  });

  it("opens an MCP server from the map", () => {
    state.mcpList = list([mcp("m1", "notes-mcp", { proxyName: "p" })]);
    renderPanel();
    act(() => map().mcpServers[0].onClick?.());
    expect(screen.getByTestId("where")).toHaveTextContent(`${BASE}/configure/mcp-proxies/view/m1`);
  });

  it("splits LLM providers and Models into their own groups", () => {
    state.llmList = list([
      llm("l1", "chat"),
      {
        uuid: "l9",
        name: "support-llm",
        type: "llm",
        envMappings: { default: { configuration: { modelName: "support-router" } } },
      },
    ]);
    renderPanel();
    expect(map().models.map((m) => m.name)).toEqual(["chat"]);
    expect(map().gatewayModels!.map((m) => m.name)).toEqual(["support-llm"]);
  });

  it("has no Models group or Add without access to Models and no Model bindings", () => {
    state.modelRead = false;
    renderPanel();
    expect(map().gatewayModels).toBeUndefined();
    expect(map().onAddGatewayModel).toBeUndefined();
  });

  it("adds LLM providers, Models and MCP servers from the map", () => {
    renderPanel();
    act(() => (map().onAddModel as () => void)());
    expect(screen.getByTestId("where")).toHaveTextContent(
      `${BASE}/configure/llm-providers/add?kind=provider`,
    );
    act(() => (map().onAddGatewayModel as () => void)());
    expect(screen.getByTestId("where")).toHaveTextContent(
      `${BASE}/configure/llm-providers/add?kind=model`,
    );
    act(() => (map().onAddMcpServer as () => void)());
    expect(screen.getByTestId("where")).toHaveTextContent(`${BASE}/configure?tab=tools`);
  });

  it("says when a config list fails, and offers no Add for it", () => {
    state.llmList = { data: undefined, isError: true };
    renderPanel();
    expect(screen.getByRole("alert")).toHaveTextContent(
      "Unable to load the agent's LLM configurations",
    );
    expect(map().onAddModel).toBeUndefined();
    expect(map().onAddGatewayModel).toBeUndefined();
    expect(map().onAddMcpServer).toBeDefined();
  });

  it("shows the map as loading, not empty, until the config lists arrive", () => {
    state.fullListsPending = true;
    renderPanel();
    expect(screen.getByLabelText("Loading the agent map")).toBeInTheDocument();
    expect(screen.queryByTestId("agent-map")).not.toBeInTheDocument();
  });

  it("says when the agent card fails, and offers no registration while it is unknown", () => {
    state.card = { data: undefined, isLoading: false, isError: true };
    renderPanel();
    expect(screen.getByRole("alert")).toHaveTextContent("Unable to load the agent's agent card");
    expect(map().onAddInterface).toBeUndefined();
  });

  it("offers nothing to add without write access", () => {
    state.canWrite = false;
    renderPanel();
    expect(map().onAddModel).toBeUndefined();
    expect(map().onAddMcpServer).toBeUndefined();
    expect(map().onAddInterface).toBeUndefined();
  });

  it("offers to register the agent card in the interfaces' place when there is none", () => {
    state.card = { data: null, isLoading: false, isError: false };
    renderPanel();
    expect(map().interfaces).toEqual([]);
    act(() => (map().onAddInterface as () => void)());
    expect(screen.getByTestId("where")).toHaveTextContent(`${BASE}/configure?tab=a2a&env=dev`);
  });

  it("offers to add an interface beside the card's existing ones", () => {
    renderPanel();
    expect(map().interfaces).toHaveLength(1);
    act(() => (map().onAddInterface as () => void)());
    expect(screen.getByTestId("where")).toHaveTextContent(`${BASE}/configure?tab=a2a&env=dev`);
  });

  it("draws a platform chat agent without A2A interfaces or skills", () => {
    state.agent = PLATFORM_CHAT;
    renderPanel(false);
    expect(map().agent).toEqual({ name: "Chat Bot", subtitle: "Platform · Chat" });
    expect(map().interfaces).toEqual([]);
    expect(map().onAddInterface).toBeUndefined();
  });

  it("puts View API key in the map's header for an external agent", () => {
    renderPanel();
    fireEvent.click(screen.getByRole("button", { name: "View API key" }));
    expect(screen.getByTestId("where")).toHaveTextContent(`${BASE}?setup=true`);
  });

  it("has no View API key for a platform-hosted agent", () => {
    state.agent = PLATFORM_CHAT;
    renderPanel(false);
    expect(screen.queryByRole("button", { name: "View API key" })).not.toBeInTheDocument();
  });

  it("leaves the page to the setup checklist while nothing is configured", () => {
    state.llmList = list([]);
    state.card = { data: null, isLoading: false, isError: false };
    renderPanel();
    expect(screen.queryByTestId("agent-map")).not.toBeInTheDocument();
  });
});
