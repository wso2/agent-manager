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

import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";

// These pages render real MUI forms, which can be slow on a busy CI runner.
vi.setConfig({ testTimeout: 30000 });

const hoisted = vi.hoisted(() => ({
  canWrite: true,
  refetch: vi.fn(),
  proxy: {
    data: undefined as unknown,
    isLoading: false,
    error: null as unknown,
  },
  environments: { data: [] as unknown[] },
  gateways: { data: { gateways: [] as unknown[] } },
  update: { mutateAsync: vi.fn(), isPending: false },
  pushSnackBar: vi.fn(),
  securityProps: [] as Record<string, unknown>[],
  aihub: false,
}));

vi.mock("@agent-management-platform/api-client", async (orig) => ({
  ...(await orig<Record<string, unknown>>()),
  useGetMCPProxy: () => ({ ...hoisted.proxy, refetch: hoisted.refetch }),
  useListEnvironments: () => hoisted.environments,
  useListGateways: () => hoisted.gateways,
  useUpdateMCPProxy: () => hoisted.update,
}));
vi.mock("@agent-management-platform/feature-management", () => ({
  useResourceAccess: () => ({ canRead: true, canWrite: hoisted.canWrite }),
}));
vi.mock("@agent-management-platform/views", async (orig) => ({
  ...(await orig<Record<string, unknown>>()),
  useSnackBar: () => ({ pushSnackBar: hoisted.pushSnackBar }),
  useIsUIModuleInstalled: (name: string) =>
    name === "ai-hub" ? hoisted.aihub : false,
}));

type TabProps = {
  config?: { id?: string; name?: string };
  envChips?: { label: string; status?: string; url?: string }[];
  onUpdate?: (fields: unknown) => Promise<unknown>;
  onDirtyChange?: (dirty: boolean) => void;
  isOnSelfHostedGateway?: boolean;
  otherEndpointTools?: readonly string[];
  environments?: { name: string }[];
  managed?: unknown;
};
const lock = (props: TabProps) => (props.managed ? " locked" : "");

vi.mock("./MCPProxyOverviewTab", () => ({
  MCPProxyOverviewTab: ({ config, envChips }: TabProps) => (
    <div>
      overview of {config?.id}:{" "}
      {envChips?.map((chip) => [chip.label, chip.status, chip.url].filter(Boolean).join(" ")).join(", ")}
    </div>
  ),
}));
vi.mock("./MCPProxyConnectionTab", () => ({
  MCPProxyConnectionTab: (props: TabProps) => (
    <button onClick={() => void props.onUpdate?.({ resilience: { timeout: "5s" } })}>
      save connection{lock(props)}
    </button>
  ),
}));
vi.mock("./MCPProxyDeploymentTab", () => ({
  MCPProxyDeploymentTab: (props: TabProps) => (
    <button onClick={() => void props.onUpdate?.((on: string[]) => [...on, "added"])}>
      save deployment{lock(props)}
    </button>
  ),
}));
vi.mock("./MCPProxyManageToolsTab", () => ({
  MCPProxyManageToolsTab: (props: TabProps) => (
    <div>manage tools tab{lock(props)}</div>
  ),
}));
vi.mock("./MCPProxySecurityTab", () => ({
  MCPProxySecurityTab: (props: TabProps) => {
    hoisted.securityProps.push(props as Record<string, unknown>);
    return (
      <button onClick={() => props.onDirtyChange?.(true)}>edit security{lock(props)}</button>
    );
  },
}));
vi.mock("./MCPProxyRewriteTab", () => ({
  MCPProxyRewriteTab: (props: TabProps) => <div>rewrite tab{lock(props)}</div>,
}));
vi.mock("./MCPProxySubscriptionPlansTab", () => ({
  MCPProxySubscriptionPlansTab: ({
    onSave,
    proxy,
  }: {
    onSave: (plans: string[], endpoints?: unknown[]) => Promise<unknown>;
    proxy: { managed?: unknown };
  }) => (
    <div>
      plans tab{proxy.managed ? " locked" : ""}
      <button onClick={() => void onSave(["gold"])}>save plans</button>
      <button
        onClick={() => void onSave(["gold"], [{ id: "primary", policies: [] }])}
      >
        save plans and policies
      </button>
    </div>
  ),
}));
vi.mock("./MCPProxyPoliciesTab", () => ({
  MCPProxyPoliciesTab: (props: TabProps) => <div>policies tab{lock(props)}</div>,
}));

import { PageTabsProvider, type PageTabOption } from "@agent-management-platform/views";
import { ViewMCPProxy } from "./ViewMCPProxy";

const Location = () => {
  const location = useLocation();
  return (
    <div data-testid="location">{location.pathname + location.search}</div>
  );
};

const renderPage = (search = "", tabs: PageTabOption[] = []) =>
  render(
    <PageTabsProvider value={tabs}>
      <MemoryRouter
        initialEntries={[`/org/acme/mcp-proxies/view/github${search}`]}
        future={{ v7_startTransition: true, v7_relativeSplatPath: true }}
      >
        <Routes>
          <Route
            path="/org/:orgId/mcp-proxies/view/:proxyId"
            element={
              <>
                <ViewMCPProxy />
                <Location />
              </>
            }
          />
          <Route path="*" element={<Location />} />
        </Routes>
      </MemoryRouter>
    </PageTabsProvider>,
  );

const proxy = {
  id: "github",
  name: "GitHub",
  version: "1.0.0",
  context: "/default/github",
  description: "Repository tools",
  mcpServer: "github",
  endpoints: [
    {
      id: "primary",
      name: "Primary",
      mcpSpecVersions: ["2025-06-18"],
      capabilities: { tools: [{ name: "search" }] },
      gateways: ["self", "new"],
      placements: [
        {
          gatewayId: "gw-self",
          gatewayName: "self",
          status: "DEPLOYED",
          endpoint: "primary",
        },
        {
          gatewayId: "gw-new",
          gatewayName: "new",
          status: "FAILED",
          endpoint: "primary",
        },
      ],
    },
    {
      id: "secondary",
      name: "Secondary",
      capabilities: { tools: [{ name: "create_issue" }] },
      gateways: [],
      placements: [],
    },
  ],
};

beforeEach(() => {
  hoisted.refetch.mockReset().mockImplementation(async () => ({
    data: hoisted.proxy.data,
    error: null,
  }));
  hoisted.aihub = false;
  hoisted.canWrite = true;
  hoisted.proxy = { data: proxy, isLoading: false, error: null };
  hoisted.environments = {
    data: [{ id: "env-dev", name: "dev", displayName: "Development" }],
  };
  hoisted.gateways = {
    data: {
      gateways: [
        {
          uuid: "gw-self",
          name: "self",
          displayName: "Self-hosted GW",
          vhost: "gw.example.com",
          hosting: "SELF_HOSTED",
          environments: [],
        },
      ],
    },
  };
  hoisted.update = {
    mutateAsync: vi.fn().mockResolvedValue({}),
    isPending: false,
  };
  hoisted.pushSnackBar.mockReset();
  hoisted.securityProps = [];
});

describe("ViewMCPProxy", () => {
  it("shows the load error", () => {
    hoisted.proxy = {
      data: undefined,
      isLoading: false,
      error: new Error("not allowed"),
    };
    renderPage();

    expect(screen.getByText("not allowed")).toBeInTheDocument();
    expect(screen.queryByRole("tab")).not.toBeInTheDocument();
  });

  it("shows nothing but the skeleton while loading", () => {
    hoisted.proxy = { data: undefined, isLoading: true, error: null };
    renderPage();

    expect(screen.queryByRole("tab")).not.toBeInTheDocument();
  });

  it("says so when the proxy has no endpoints", () => {
    hoisted.proxy = {
      data: { ...proxy, endpoints: [], context: undefined },
      isLoading: false,
      error: null,
    };
    renderPage();

    expect(
      screen.getByText(/This MCP proxy has no endpoints configured/),
    ).toBeInTheDocument();
  });

  it("shows the proxy details and the first endpoint's overview", async () => {
    renderPage();

    expect(screen.getByText("GitHub")).toBeInTheDocument();
    expect(screen.getByText("Repository tools")).toBeInTheDocument();
    expect(await screen.findByText("MCP 2025-06-18")).toBeInTheDocument();
    expect(screen.getByText("Primary")).toBeInTheDocument();
    expect(
      screen.getByText(
        "overview of primary: Self-hosted GW Deployed " +
          "https://gw.example.com/default/github/mcp, new Failed",
      ),
    ).toBeInTheDocument();
    expect(screen.getByTestId("location")).toHaveTextContent(
      "endpoint=primary",
    );
  });

  it("switches endpoints from the endpoint selector", async () => {
    renderPage();

    fireEvent.mouseDown(await screen.findByRole("combobox"));
    fireEvent.click(within(screen.getByRole("listbox")).getByText("Secondary"));

    expect(
      await screen.findByText(/overview of secondary/),
    ).toBeInTheDocument();
    expect(screen.getByTestId("location")).toHaveTextContent(
      "endpoint=secondary",
    );
  });

  it("opens the tab named in the URL and switches tabs", async () => {
    renderPage("?tab=policies");

    expect(await screen.findByText("policies tab")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("tab", { name: "Manage Tools" }));
    expect(screen.getByText("manage tools tab")).toBeInTheDocument();
    expect(screen.getByTestId("location")).toHaveTextContent(
      "tab=manage-tools",
    );

    fireEvent.click(screen.getByRole("tab", { name: "Rewrite" }));
    expect(screen.getByText("rewrite tab")).toBeInTheDocument();
  });

  it("falls back to the overview for an unknown tab", async () => {
    renderPage("?tab=unknown");

    expect(await screen.findByText(/overview of primary/)).toBeInTheDocument();
  });

  it("saves a tab's change into the selected endpoint of the whole proxy", async () => {
    renderPage("?tab=connection");

    fireEvent.click(
      await screen.findByRole("button", { name: "save connection" }),
    );

    await waitFor(() =>
      expect(hoisted.update.mutateAsync).toHaveBeenCalledTimes(1),
    );
    const call = hoisted.update.mutateAsync.mock.calls[0][0];
    expect(call.params).toEqual({ orgName: "acme", proxyId: "github" });
    expect(call.body.endpoints[0]).toEqual({
      ...proxy.endpoints[0],
      resilience: { timeout: "5s" },
    });
    expect(call.body.endpoints[1]).toEqual(proxy.endpoints[1]);
  });

  it("deploys by saving the whole proxy with the endpoint's new gateways", async () => {
    renderPage("?tab=deployment");

    fireEvent.click(await screen.findByRole("button", { name: "save deployment" }));

    await waitFor(() => expect(hoisted.update.mutateAsync).toHaveBeenCalledTimes(1));
    const { body } = hoisted.update.mutateAsync.mock.calls[0][0];
    expect(body).toMatchObject({ id: "github", mcpServer: "github", version: "1.0.0" });
    expect(body.endpoints[0]).toEqual({ ...proxy.endpoints[0], gateways: [...(proxy.endpoints[0].gateways ?? []), "added"] });
    expect(body.endpoints[1]).toEqual(proxy.endpoints[1]);
  });

  it("gives the security tab the other endpoints' tools and the gateway hosting", async () => {
    renderPage("?tab=security");

    await screen.findByRole("button", { name: "edit security" });
    const props = hoisted.securityProps[hoisted.securityProps.length - 1];
    expect(props.otherEndpointTools).toEqual(["create_issue"]);
    expect(props.isOnSelfHostedGateway).toBe(true);
    expect(props.environments).toEqual([
      { id: "env-dev", name: "dev", displayName: "Development" },
    ]);
  });

  it("asks before leaving the security tab with unsaved changes", async () => {
    renderPage("?tab=security");

    fireEvent.click(
      await screen.findByRole("button", { name: "edit security" }),
    );
    fireEvent.click(screen.getByRole("tab", { name: "Overview" }));

    expect(
      await screen.findByText("You have unsaved changes"),
    ).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Stay" }));
    await waitFor(() =>
      expect(
        screen.queryByText("You have unsaved changes"),
      ).not.toBeInTheDocument(),
    );
    expect(
      screen.getByRole("button", { name: "edit security" }),
    ).toBeInTheDocument();

    fireEvent.click(screen.getByRole("tab", { name: "Overview" }));
    fireEvent.click(await screen.findByRole("button", { name: "Leave" }));

    expect(await screen.findByText(/overview of primary/)).toBeInTheDocument();
  });

  it("opens the edit page", () => {
    renderPage();

    fireEvent.click(screen.getByRole("button", { name: "Edit MCP proxy" }));

    expect(screen.getByTestId("location")).toHaveTextContent(
      "/org/acme/mcp-proxies/view/github/edit",
    );
  });

  it("offers no edit action without write access", () => {
    hoisted.canWrite = false;
    renderPage();

    expect(
      screen.queryByRole("button", { name: "Edit MCP proxy" }),
    ).not.toBeInTheDocument();
  });

  it("has the Subscription Plans tab without the AI Hub: plans are the core's", () => {
    renderPage("?tab=subscription-plans");
    expect(screen.getByRole("tab", { name: "Subscription Plans" })).toBeInTheDocument();
  });

  it("saves the offered plans, and the endpoints when their policies changed", async () => {
    hoisted.aihub = true;
    hoisted.update.mutateAsync.mockResolvedValue(undefined);
    renderPage("?tab=subscription-plans");
    fireEvent.click(await screen.findByRole("button", { name: "save plans" }));
    await waitFor(() => expect(hoisted.update.mutateAsync).toHaveBeenCalled());
    const first = hoisted.update.mutateAsync.mock.lastCall?.[0];
    expect(first.params).toEqual({ orgName: "acme", proxyId: "github" });
    expect(first.body.subscriptionPlans).toEqual(["gold"]);
    expect(first.body.endpoints).toEqual(proxy.endpoints);

    fireEvent.click(
      screen.getByRole("button", { name: "save plans and policies" }),
    );
    await waitFor(() =>
      expect(
        hoisted.update.mutateAsync.mock.lastCall?.[0].body.endpoints,
      ).toEqual([{ id: "primary", policies: [] }]),
    );
  });
  it("preserves newer settings on other endpoints when saving security", async () => {
    renderPage("?tab=security");
    await screen.findByRole("button", { name: "edit security" });
    const fresh = structuredClone(proxy) as { endpoints: Record<string, unknown>[] };
    fresh.endpoints[1] = {
      ...fresh.endpoints[1],
      policies: [{ name: "new-policy", version: "v1", parameters: {} }],
    };
    hoisted.refetch.mockResolvedValue({ data: fresh, error: null });
    const onUpdate = hoisted.securityProps.slice(-1)[0].onUpdate as (
      fields: unknown,
    ) => Promise<unknown>;
    await onUpdate({ security: { enabled: true } });
    expect(
      hoisted.update.mutateAsync.mock.lastCall?.[0].body.endpoints[1],
    ).toEqual(fresh.endpoints[1]);
  });
  it("refuses a stale selected endpoint or failed refresh without writing", async () => {
    renderPage("?tab=security");
    await screen.findByRole("button", { name: "edit security" });
    const onUpdate = hoisted.securityProps.slice(-1)[0].onUpdate as (
      fields: unknown,
    ) => Promise<unknown>;
    const fresh = structuredClone(proxy) as { endpoints: Record<string, unknown>[] };
    fresh.endpoints[0] = {
      ...fresh.endpoints[0],
      security: { enabled: false },
    };
    hoisted.refetch.mockResolvedValue({ data: fresh, error: null });
    await expect(onUpdate({ security: { enabled: true } })).rejects.toThrow(
      "changed on the server",
    );
    hoisted.refetch.mockResolvedValue({ error: new Error("offline") });
    await expect(onUpdate({ security: { enabled: true } })).rejects.toThrow(
      "Could not refresh",
    );
    expect(hoisted.update.mutateAsync).not.toHaveBeenCalled();
  });
  it("refuses to save another proxy, open by the time a change is confirmed, over this one", async () => {
    renderPage("?tab=security");
    await screen.findByRole("button", { name: "edit security" });
    const onUpdate = hoisted.securityProps.slice(-1)[0].onUpdate as (
      fields: unknown,
    ) => Promise<unknown>;
    // The same endpoint settings, so only the id tells them apart.
    hoisted.refetch.mockResolvedValue({ data: { ...proxy, id: "jira" }, error: null });
    await expect(onUpdate({ gateways: [] })).rejects.toThrow("Another MCP proxy is open now");
    expect(hoisted.update.mutateAsync).not.toHaveBeenCalled();
  });

  it("keeps the dirty draft baseline across background refreshes", async () => {
    renderPage("?tab=security");
    fireEvent.click(
      await screen.findByRole("button", { name: "edit security" }),
    );
    const fresh = structuredClone(proxy) as { endpoints: Record<string, unknown>[] };
    fresh.endpoints[0] = {
      ...fresh.endpoints[0],
      security: { enabled: false },
    };
    hoisted.proxy.data = fresh;
    hoisted.refetch.mockResolvedValue({ data: fresh, error: null });
    fireEvent.click(screen.getByRole("tab", { name: "Connection" }));
    const onUpdate = hoisted.securityProps.slice(-1)[0].onUpdate as (
      fields: unknown,
    ) => Promise<unknown>;
    await expect(onUpdate({ security: { enabled: true } })).rejects.toThrow(
      "changed on the server",
    );
    expect(hoisted.update.mutateAsync).not.toHaveBeenCalled();
  });

  describe("tabs of other modules", () => {
    const publish: PageTabOption = {
      key: "api-portals:publish",
      pluginId: "api-portals",
      type: "page-tab",
      id: "publish",
      page: "mcp-proxy",
      label: "Publish",
      Component: ({ orgName, proxy: p }) => (
        <div>
          publish {(p as { id: string }).id} in {orgName as string}
        </div>
      ),
    };

    it("opens one from its link, with the organization and the proxy", () => {
      renderPage("?tab=publish", [publish]);
      expect(screen.getByText("publish github in acme")).toBeInTheDocument();
    });

    it("shows it locked while its module is off", () => {
      const requires = { type: "config-module" as const, module: "AI Hub" };
      renderPage("?tab=publish", [{ ...publish, Component: undefined, requires }]);
      expect(screen.getByText("Publish requires the AI Hub module")).toBeInTheDocument();
    });

    it("leaves it out on a project's proxy", () => {
      hoisted.proxy = { data: { ...proxy, projectName: "web" }, isLoading: false, error: null };
      renderPage("?tab=publish", [publish]);
      expect(screen.queryByRole("tab", { name: "Publish" })).not.toBeInTheDocument();
    });
  });
});

const managedByGateway = {
  manager: "ai-gateway",
  managerDisplayName: "AI Gateway",
  managerActive: true,
  sourceLabel: "gw-prod",
  editableFields: ["description"],
};

describe("ViewMCPProxy of a managed proxy", () => {
  beforeEach(() => {
    hoisted.proxy = {
      data: { ...proxy, managed: managedByGateway },
      isLoading: false,
      error: null,
    };
  });

  it("shows the managed badge", async () => {
    renderPage();
    expect(await screen.findByText("Gateway import")).toBeInTheDocument();
  });

  it.each([
    ["connection", /save connection locked/],
    ["manage-tools", /manage tools tab locked/],
    ["security", /edit security locked/],
    ["rewrite", /rewrite tab locked/],
    ["policies", /policies tab locked/],
  ])("tells the %s tab it is managed", async (slug, text) => {
    renderPage(`?tab=${slug}`);
    expect(await screen.findByText(text)).toBeInTheDocument();
  });

  it("still offers Edit, since the description is editable", () => {
    renderPage();
    expect(screen.getByText(/^Edit MCP/i)).toBeInTheDocument();
  });

  it("shows no badge and locks nothing without managed", async () => {
    hoisted.proxy = { data: proxy, isLoading: false, error: null };
    renderPage("?tab=policies");
    expect(await screen.findByText("policies tab")).toBeInTheDocument();
    expect(screen.queryByText(/Managed by/)).not.toBeInTheDocument();
  });
});
