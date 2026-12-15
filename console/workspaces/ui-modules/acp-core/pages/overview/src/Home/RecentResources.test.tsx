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

import { render, screen, within } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";

const access = vi.hoisted(() => ({ proxyRead: true }));

vi.mock("@agent-management-platform/feature-management", () => ({
  useResourceAccess: () => ({ canRead: access.proxyRead, canWrite: false }),
}));

vi.mock("@agent-management-platform/api-client", () => ({
  useListOrgAgents: vi.fn(),
  useListAllLLMProviders: vi.fn(),
  useListAllMCPServers: vi.fn(),
  useListAllMCPProxies: vi.fn(),
}));

import {
  useListAllLLMProviders,
  useListAllMCPProxies,
  useListAllMCPServers,
  useListOrgAgents,
} from "@agent-management-platform/api-client";
import { RecentResources, latest, type RecentItem } from "./RecentResources";

const hoursAgo = (h: number) => new Date(Date.now() - h * 3_600_000).toISOString();
const query = (data: unknown, isLoading = false) => ({ data, isLoading }) as never;

function mockLists() {
  vi.mocked(useListOrgAgents).mockReturnValue(
    query({
      agents: [
        {
          name: "support",
          displayName: "Support Agent",
          projectName: "shop",
          projectDisplayName: "Shop",
          updatedAt: hoursAgo(1),
          provisioningType: "external",
        },
        { name: "old", displayName: "Old Agent", projectName: "shop", projectDisplayName: "Shop", createdAt: hoursAgo(90) },
      ],
    }),
  );
  vi.mocked(useListAllLLMProviders).mockReturnValue(
    query({ providers: [{ id: "openai", name: "OpenAI", template: "openai", uuid: "u", createdAt: hoursAgo(2) }] }),
  );
  vi.mocked(useListAllMCPServers).mockReturnValue(
    query({ servers: [{ id: "github", name: "GitHub MCP", tools: [{}, {}], createdAt: hoursAgo(3) }], total: 1 }),
  );
  vi.mocked(useListAllMCPProxies).mockReturnValue(
    query({
      list: [
        { id: "pay", name: "Payments Proxy", mcpServer: "github", updatedAt: hoursAgo(4) },
        { id: "proj", name: "Project Proxy", projectName: "shop", updatedAt: hoursAgo(0.5) },
        { id: "older", name: "Older Proxy", updatedAt: hoursAgo(50) },
      ],
    }),
  );
}

describe("latest", () => {
  it("keeps the newest five, undated items last", () => {
    const item = (key: string, time?: string): RecentItem => ({
      key, name: key, kind: "agent", details: [], time, to: "/", actionLabel: "View",
    });
    const picked = latest([
      item("none"), item("a", hoursAgo(5)), item("b", hoursAgo(1)), item("c", hoursAgo(3)),
      item("d", hoursAgo(2)), item("e", hoursAgo(4)), item("f", hoursAgo(6)),
    ]);
    expect(picked.map((i) => i.key)).toEqual(["b", "d", "c", "e", "a"]);
  });
});

describe("RecentResources", () => {
  it("lists the five newest resources across kinds, linking to each", () => {
    mockLists();
    render(
      <MemoryRouter>
        <RecentResources orgId="acme" mcp llm />
      </MemoryRouter>,
    );
    const rows = screen.getAllByRole("link");
    expect(rows.map((r) => r.textContent)).toEqual([
      "View agent", "View provider", "View server", "View proxy", "View proxy",
    ]);
    expect(screen.queryByText("Project Proxy")).not.toBeInTheDocument();
    expect(screen.queryByText("Old Agent")).not.toBeInTheDocument();
    expect(screen.getByText(/Externally hosted · Shop · 1 hour ago/)).toBeInTheDocument();
    expect(screen.getByText(/2 tools/)).toBeInTheDocument();
    expect(within(screen.getByText("Support Agent").closest("div")!.parentElement!).getByRole("link"))
      .toHaveAttribute("href", "/org/acme/project/shop/agents/support");
  });

  it("leaves out kinds whose module is off", () => {
    mockLists();
    render(
      <MemoryRouter>
        <RecentResources orgId="acme" mcp={false} llm={false} />
      </MemoryRouter>,
    );
    expect(screen.queryByText("OpenAI")).not.toBeInTheDocument();
    expect(screen.queryByText("GitHub MCP")).not.toBeInTheDocument();
    expect(vi.mocked(useListAllMCPServers)).toHaveBeenLastCalledWith({ orgName: "" });
  });

  it("skips the proxy list for members who cannot read proxies", () => {
    mockLists();
    access.proxyRead = false;
    try {
      render(
        <MemoryRouter>
          <RecentResources orgId="acme" mcp llm />
        </MemoryRouter>,
      );
      expect(vi.mocked(useListAllMCPProxies)).toHaveBeenLastCalledWith({ orgName: "" });
    } finally {
      access.proxyRead = true;
    }
  });

  it("stays hidden until every list has loaded", () => {
    mockLists();
    vi.mocked(useListAllMCPProxies).mockReturnValue(query(undefined, true));
    const { container } = render(
      <MemoryRouter>
        <RecentResources orgId="acme" mcp llm />
      </MemoryRouter>,
    );
    expect(container).toBeEmptyDOMElement();
  });

  it("shows nothing for an organization with no resources", () => {
    vi.mocked(useListOrgAgents).mockReturnValue(query({ agents: [] }));
    vi.mocked(useListAllLLMProviders).mockReturnValue(query({ providers: [] }));
    vi.mocked(useListAllMCPServers).mockReturnValue(query({ servers: [], total: 0 }));
    vi.mocked(useListAllMCPProxies).mockReturnValue(query({ list: [] }));
    const { container } = render(
      <MemoryRouter>
        <RecentResources orgId="acme" mcp llm />
      </MemoryRouter>,
    );
    expect(container).toBeEmptyDOMElement();
  });
});
