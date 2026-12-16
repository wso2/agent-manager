/**
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs licenses this file to you under the Apache License,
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

import type {
  AgentRegistryEntry,
  AgentRegistryEnvironment,
  ShadowConnectionResponse,
  ShadowProviderSpec,
} from "@agent-management-platform/types";
import {
  EMPTY_FILTERS,
  NONE,
  type ShadowFilterSources,
  buildFilterOptions,
  filterChips,
  filterManagedAgents,
  filtersFromSearchParams,
  filtersToSearchParams,
  isFiltered,
  isDeployedByAgentManager,
  lastDeployedAt,
  withManagement,
} from "./agentRegistryFilters";

const payments = { id: "payments-mcp", displayName: "Payments", tools: ["get_invoice"] };

function agent(overrides: Partial<AgentRegistryEntry>): AgentRegistryEntry {
  return {
    name: "a",
    displayName: "A",
    management: "managed",
    projectName: "p",
    projectDisplayName: "P",
    hosting: "platform",
    interface: "custom-api",
    createdBy: null,
    labels: {},
    environments: [],
    createdAt: "2026-01-01T00:00:00Z",
    ...overrides,
  };
}

function env(overrides: Partial<AgentRegistryEnvironment>): AgentRegistryEnvironment {
  return {
    name: "development",
    displayName: "Development",
    isProduction: false,
    deploymentStatus: "active",
    lastDeployedAt: null,
    llmProviders: [],
    mcpServers: [],
    ...overrides,
  };
}

// Payments in development only; suspended in production.
const devOnly = agent({
  name: "dev-only",
  interface: "a2a-agent",
  environments: [
    env({ mcpServers: [payments], lastDeployedAt: "2026-02-01T00:00:00Z" }),
    env({
      name: "production",
      displayName: "Production",
      isProduction: true,
      deploymentStatus: "suspended",
      lastDeployedAt: "2026-03-01T00:00:00Z",
    }),
  ],
});

const owned = agent({
  name: "owned",
  hosting: "external",
  createdBy: { id: "u1", displayName: "Owner One" },
  labels: { team: "hr" },
});

const shadow = agent({
  name: "shadow",
  management: "unmanaged",
  projectName: "",
  projectDisplayName: "",
  hosting: "external",
  interface: null,
  discovery: {
    findingId: "f1",
    provider: "openai",
    providerDisplayName: "OpenAI",
    scope: "proj_cs",
    ownerHint: { email: "dev@example.com" },
    firstSeenAt: "2026-01-01T00:00:00Z",
    lastSeenAt: "2026-01-02T00:00:00Z",
    present: true,
    onboarded: false,
    connectionName: "OpenAI prod",
    kind: "platform_agent",
    externalId: "agent_alpha",
    state: "active",
    foundBy: [{ findingId: "f1", connectionId: "c1", connectionName: "OpenAI prod", present: true }],
  },
});

const all = [devOnly, owned, shadow];

const provider = (id: string, displayName: string) =>
  ({ provider: id, displayName }) as ShadowProviderSpec;
const connection = (id: string, name: string, platform: string) =>
  ({ id, name, provider: platform }) as ShadowConnectionResponse;

// Two OpenAI connectors and one Bring your own inventory source; no Bedrock connector.
const sources: ShadowFilterSources = {
  providers: [
    provider("openai", "OpenAI"),
    provider("bedrock", "Amazon Bedrock"),
    provider("custom", "Bring your own inventory"),
  ],
  connections: [
    connection("c2", "OpenAI staging", "openai"),
    connection("c1", "OpenAI prod", "openai"),
    connection("c3", "Inventory", "custom"),
  ],
};
const noSources: ShadowFilterSources = { providers: [], connections: [] };
const names = (agents: AgentRegistryEntry[]) => agents.map((a) => a.name);

describe("management toggle", () => {
  it("lists only the managed agents: the server lists the unmanaged ones", () => {
    expect(names(filterManagedAgents(all, EMPTY_FILTERS))).toEqual(["dev-only", "owned"]);
  });

  it("drops the other management's filters when switching", () => {
    const filters = { ...EMPTY_FILTERS, mcpServer: payments.id, search: "x" };
    const switched = withManagement(filters, "unmanaged");
    expect(switched.mcpServer).toBe(EMPTY_FILTERS.mcpServer);
    expect(switched.search).toBe("x");
  });
});

describe("managed filters", () => {
  it("filters by hosting and by type", () => {
    expect(names(filterManagedAgents(all, { ...EMPTY_FILTERS, hosting: "external" }))).toEqual([
      "owned",
    ]);
    expect(names(filterManagedAgents(all, { ...EMPTY_FILTERS, interface: "a2a-agent" }))).toEqual([
      "dev-only",
    ]);
  });

  it("finds agents whose owner is unknown", () => {
    expect(names(filterManagedAgents(all, { ...EMPTY_FILTERS, owner: NONE }))).toEqual(["dev-only"]);
  });

  it("checks the status in the chosen environment, or in any", () => {
    const suspended = { ...EMPTY_FILTERS, status: "suspended" };
    expect(names(filterManagedAgents(all, suspended))).toEqual(["dev-only"]);
    expect(filterManagedAgents(all, { ...suspended, environment: "development" })).toEqual([]);
  });

  it("checks the MCP server only in the chosen environment", () => {
    const filters = { ...EMPTY_FILTERS, mcpServer: payments.id };
    expect(names(filterManagedAgents(all, filters))).toEqual(["dev-only"]);
    expect(filterManagedAgents(all, { ...filters, environment: "production" })).toEqual([]);
  });

  it("finds agents with no MCP server", () => {
    expect(names(filterManagedAgents(all, { ...EMPTY_FILTERS, mcpServer: NONE }))).toEqual(["owned"]);
  });

  it("searches tags as key:value", () => {
    expect(names(filterManagedAgents(all, { ...EMPTY_FILTERS, search: "team:hr" }))).toEqual(["owned"]);
  });
});

describe("unmanaged filter options", () => {
  it("offers the platforms that have a connector, by name, not the agents' platforms", () => {
    expect(buildFilterOptions(all, sources).foundOn).toEqual([
      { value: "custom", label: "Bring your own inventory" },
      { value: "openai", label: "OpenAI" },
    ]);
    expect(buildFilterOptions(all, noSources).foundOn).toEqual([]);
  });

  it("offers every connector, by its ID, named and sorted", () => {
    expect(buildFilterOptions(all, sources).connection).toEqual([
      { value: "c3", label: "Inventory" },
      { value: "c1", label: "OpenAI prod" },
      { value: "c2", label: "OpenAI staging" },
    ]);
  });

  it("names a connector's platform by its code when the catalog does not have it", () => {
    const unknown = { providers: [], connections: [connection("c9", "Old", "legacy")] };
    expect(buildFilterOptions([], unknown).foundOn).toEqual([{ value: "legacy", label: "legacy" }]);
  });
});

describe("options and chips", () => {
  it("offers Unknown first for owners, and None first for MCP servers", () => {
    const options = buildFilterOptions(all, sources);
    expect(options.owner.map((o) => o.label)).toEqual(["Unknown", "Owner One"]);
    expect(options.mcpServer[0]).toEqual({ value: NONE, label: "No MCP server" });
  });

  it("names only the current management's applied filters", () => {
    const options = buildFilterOptions(all, sources);
    const filters = { ...EMPTY_FILTERS, status: "suspended", foundOn: "openai" };
    expect(filterChips(filters, options)).toEqual([
      { key: "status", name: "Status", value: "Suspended" },
    ]);
    const unmanaged = { ...withManagement(EMPTY_FILTERS, "unmanaged"), connection: "c1" };
    expect(filterChips(unmanaged, options)).toEqual([
      { key: "connection", name: "Connector", value: "OpenAI prod" },
    ]);
  });

  it("is not filtered by the management toggle alone", () => {
    expect(isFiltered(withManagement(EMPTY_FILTERS, "unmanaged"))).toBe(false);
    expect(isFiltered({ ...EMPTY_FILTERS, hosting: "platform" })).toBe(true);
  });
});

describe("URL", () => {
  it("keeps only the filters that are set, and other parameters", () => {
    const params = filtersToSearchParams(
      { ...EMPTY_FILTERS, mcpServer: payments.id, environment: "production" },
      new URLSearchParams("view=tiles"),
    );
    expect(params.toString()).toBe("view=tiles&env=production&mcp=payments-mcp");
  });

  it("reads back what it wrote, and ignores an unknown view", () => {
    const filters = { ...EMPTY_FILTERS, search: "bot", owner: NONE, interface: "chat-api" };
    expect(filtersFromSearchParams(filtersToSearchParams(filters, new URLSearchParams()))).toEqual(
      filters,
    );
    const odd = new URLSearchParams("management=both");
    expect(filtersFromSearchParams(odd).management).toBe("managed");
  });

  it("opens the unmanaged view for a link from before the rename", () => {
    const old = new URLSearchParams("registration=unregistered");
    expect(filtersFromSearchParams(old).management).toBe("unmanaged");
    expect(filtersFromSearchParams(new URLSearchParams("management=unmanaged")).management).toBe(
      "unmanaged",
    );
  });
});

describe("lastDeployedAt", () => {
  it("is the latest deployment across environments, or null", () => {
    expect(lastDeployedAt(devOnly)).toBe("2026-03-01T00:00:00Z");
    expect(lastDeployedAt(owned)).toBeNull();
  });

  it("is null for an external agent, even with a time in an environment", () => {
    const external = { ...devOnly, hosting: "external" as const };
    expect(isDeployedByAgentManager(external)).toBe(false);
    expect(isDeployedByAgentManager(devOnly)).toBe(true);
    expect(lastDeployedAt(external)).toBeNull();
  });
});
