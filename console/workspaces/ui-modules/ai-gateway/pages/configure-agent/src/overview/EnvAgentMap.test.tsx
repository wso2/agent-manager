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

import { act, render, screen, within } from "@testing-library/react";
import { MemoryRouter, useLocation } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { ReactNode } from "react";

type Item = {
  uuid: string;
  name: string;
  type: string;
  envMappings?: Record<string, { configuration: Record<string, unknown> }>;
};

const state = vi.hoisted(() => ({
  canWrite: true,
  agent: {} as Record<string, unknown>,
  card: { data: undefined as unknown, isLoading: false, isError: false },
  llmList: { data: undefined as unknown, isError: false },
  mcpList: { data: undefined as unknown, isError: false },
  fullListsPending: false,
  // Whether reading every catalog page fails (a later page did), leaving the first page alone.
  wholeCatalogFails: false,
  identityProviders: { data: { list: [{ issuer: "https://login.example.com", displayName: "Contoso Entra ID" }] } },
  mapProps: undefined as undefined | Record<string, unknown>,
  // Whether an active module contributes an overview action.
  hasActions: true,
  actionProps: undefined as undefined | Record<string, unknown>,
}));

vi.mock("@agent-management-platform/api-client", () => ({
  useGetAgent: () => ({ data: state.agent }),
  useListIdentityProviders: () => state.identityProviders,
  // Like the real hook, a disabled query (not an A2A agent) has no data.
  useGetAgentCard: (_params: unknown, options?: { enabled?: boolean }) =>
    options?.enabled === false ? { data: undefined, isLoading: false, isError: false } : state.card,
  useListAllAgentModelConfigs: () =>
    state.fullListsPending ? { data: undefined, isError: false } : state.llmList,
  useListAllAgentMCPConfigs: () => state.mcpList,
  useListAllCatalogLLMProviders: () =>
    state.wholeCatalogFails
      ? { data: undefined, isError: true }
      : { data: { entries: [{ handle: "openai-prov", template: "openai" }] } },
  // The first page: only the main provider, named.
  useListCatalogLLMProviders: () => ({
    data: { entries: [{ handle: "openai-prov", name: "OpenAI first page", template: "openai" }] },
  }),
  useListLLMProviderTemplates: () => ({
    data: { templates: [{ id: "openai", name: "OpenAI", metadata: { logoUrl: "/openai.svg" } }] },
  }),
  // No per-config hooks (config details, MCP proxies): the map is built from the two
  // config lists, and calling anything else would fail here.
}));
vi.mock("@agent-management-platform/feature-management", () => ({
  useResourceAccess: () => ({ canWrite: state.canWrite }),
}));
// The map itself is tested in shared-component; here, what the panel hands it.
vi.mock("@agent-management-platform/shared-component", async (importOriginal) => ({
  ...(await importOriginal<object>()),
  AgentMap: (props: Record<string, unknown> & { actions?: ReactNode }) => {
    state.mapProps = props;
    return <div data-testid="agent-map">{props.actions}</div>;
  },
  // Contributed actions are tested in shared-component and their modules; here, what
  // the panel asks for and where it puts them.
  useAgentOverviewActions: (props: Record<string, unknown>) => {
    state.actionProps = props;
    return state.hasActions ? <button type="button">Module action</button> : null;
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

const map = () => state.mapProps as Record<string, never> & {
  models: {
    name: string;
    subtitle?: string;
    avatarSrc?: string;
    avatars?: { name: string; avatarSrc?: string }[];
    onClick?: () => void;
  }[];
  mcpServers: { name: string; subtitle?: string; onClick?: () => void }[];
};

beforeEach(() => {
  state.canWrite = true;
  state.hasActions = true;
  state.actionProps = undefined;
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
  state.wholeCatalogFails = false;
  state.identityProviders = { data: { list: [{ issuer: "https://login.example.com", displayName: "Contoso Entra ID" }] } };
});

describe("EnvAgentMap", () => {
  it("shows the configured identity provider name on the agent", () => {
    state.agent = { ...EXTERNAL, identity: { issuer: "https://login.example.com" } };
    renderPanel();
    expect(map().agent).toMatchObject({ identityProviderName: "Contoso Entra ID" });
  });

  it("keeps the issuer visible if its provider is no longer listed", () => {
    state.agent = { ...EXTERNAL, identity: { issuer: "https://old.example.com" } };
    renderPanel();
    expect(map().agent).toMatchObject({ identityProviderName: "https://old.example.com" });
  });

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

  it("shows a routed LLM config with every provider it routes to", () => {
    state.llmList = list([
      {
        uuid: "l1",
        name: "chat",
        type: "llm",
        envMappings: {
          default: {
            configuration: {
              providerName: "openai-prov",
              routing: {
                strategy: "roundRobin",
                targets: [
                  { providerName: "openai-prov", model: "gpt-4o-mini" },
                  { providerName: "backup-prov", model: "gpt-4o-mini" },
                ],
              },
            },
          },
        },
      },
    ]);
    renderPanel();
    expect(map().models.map((m) => [m.subtitle, m.avatars?.map((a) => a.name)])).toEqual([
      ["openai-prov, backup-prov", ["openai-prov", "backup-prov"]],
    ]);
    expect(map().models[0].avatars?.[0].avatarSrc).toBe("/openai.svg");
  });

  it("keeps the first catalog page's names and logos when a later page fails", () => {
    state.wholeCatalogFails = true;
    state.llmList = list([llm("l1", "chat", "default", "openai-prov")]);
    renderPanel();
    expect(map().models[0].avatarSrc).toBe("/openai.svg");
  });

  it("opens an LLM provider from the map", () => {
    renderPanel();
    act(() => map().models[0].onClick?.());
    expect(screen.getByTestId("where")).toHaveTextContent(
      `${BASE}/configure/llm-providers/view/l1`,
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

  it("adds LLM providers and MCP servers from the map", () => {
    renderPanel();
    act(() => (map().onAddModel as () => void)());
    expect(screen.getByTestId("where")).toHaveTextContent(`${BASE}/configure?tab=llm&add=llm`);
    act(() => (map().onAddMcpServer as () => void)());
    expect(screen.getByTestId("where")).toHaveTextContent(`${BASE}/configure?tab=tools`);
  });

  it("says when a config list fails, and offers no Add for it", () => {
    state.llmList = { data: undefined, isError: true };
    renderPanel();
    expect(screen.getByRole("alert")).toHaveTextContent("Unable to load the agent's LLM providers");
    expect(map().onAddModel).toBeUndefined();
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

  it("puts the modules' overview actions in the map's header, outlined", () => {
    renderPanel();
    expect(
      within(screen.getByTestId("agent-map")).getByRole("button", { name: "Module action" }),
    ).toBeInTheDocument();
    expect(state.actionProps).toEqual({
      orgId: "o", projectId: "p", agentId: "a", envId: "dev", external: true, variant: "outlined",
    });
  });

  it("leaves the map's header actions out when no module contributes one", () => {
    state.hasActions = false;
    renderPanel();
    expect(map().actions).toBeUndefined();
  });

  it("is there for an agent with nothing configured, offering to add each part", () => {
    state.llmList = list([]);
    state.card = { data: null, isLoading: false, isError: false };
    renderPanel();
    expect(screen.getByTestId("agent-map")).toBeInTheDocument();
    expect(map()).toMatchObject({ models: [], mcpServers: [], interfaces: [], skills: [] });
    expect(map().onAddModel).toBeDefined();
    expect(map().onAddMcpServer).toBeDefined();
    expect(map().onAddInterface).toBeDefined();
  });
});
