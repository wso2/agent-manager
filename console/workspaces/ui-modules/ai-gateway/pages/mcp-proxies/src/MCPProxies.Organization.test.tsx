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

import { fireEvent, render, screen, within } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ThemeProvider, createTheme } from "@wso2/oxygen-ui";

// These pages render real MUI forms, which can be slow on a busy CI runner.
vi.setConfig({ testTimeout: 30000 });

const hoisted = vi.hoisted(() => ({
  canWrite: true,
  canReadA2A: true,
  canCreateServer: true,
  list: {
    data: undefined as unknown,
    isLoading: false,
    error: null as unknown,
  },
  projectList: { data: undefined as unknown, isLoading: false, error: null as unknown },
  listScoped: vi.fn(),
  deleteProxy: vi.fn(),
  addConfirmation: vi.fn(),
}));

vi.mock("@agent-management-platform/api-client", async (orig) => ({
  ...(await orig<Record<string, unknown>>()),
  useListScopedMCPProxies: (params: { projName?: string }) => {
    hoisted.listScoped(params);
    return params.projName ? hoisted.projectList : hoisted.list;
  },
  useListAllProjects: () => ({
    data: { list: [{ metadata: { name: "web" }, spec: { displayName: "Web shop" } }] },
  }),
  useDeleteMCPProxy: () => ({ mutate: hoisted.deleteProxy, isPending: false }),
}));
vi.mock("@agent-management-platform/feature-management", () => ({
  useResourceAccess: () => ({ canRead: true, canWrite: hoisted.canWrite }),
  useFeatureAccess: (key: string) =>
    ({
      a2a_proxy_read: hoisted.canReadA2A,
      mcp_server_create: hoisted.canCreateServer,
    })[key] ?? true,
}));
vi.mock("@agent-management-platform/shared-component", async (orig) => ({
  ...(await orig<Record<string, unknown>>()),
  useConfirmationDialog: () => ({ addConfirmation: hoisted.addConfirmation }),
}));
vi.mock("./subComponents/AddMCPProxyForm", () => ({
  AddMCPProxyForm: ({ onCancel }: { onCancel: () => void }) => (
    <button onClick={onCancel}>add form cancel</button>
  ),
}));
vi.mock("./subComponents/ViewMCPProxy", () => ({
  ViewMCPProxy: () => <div>view page</div>,
}));
vi.mock("./subComponents/EditMCPProxy", () => ({
  EditMCPProxy: () => <div>edit page</div>,
}));

import { MCPProxiesOrganization } from "./MCPProxies.Organization";

const Location = () => <div data-testid="location">{useLocation().pathname}</div>;

const rowOf = (name: string) => screen.getByText(name).closest("tr") as HTMLElement;

const renderAt = (path: string) =>
  render(
    <MemoryRouter
      initialEntries={[path]}
      future={{ v7_startTransition: true, v7_relativeSplatPath: true }}
    >
      <Routes>
        <Route
          path="/org/:orgId/mcp-proxies/*"
          element={
            <>
              <MCPProxiesOrganization />
              <Location />
            </>
          }
        />
        <Route
          path="/org/:orgId/project/:projectId/mcp-proxies/*"
          element={
            <>
              <MCPProxiesOrganization />
              <Location />
            </>
          }
        />
        <Route path="*" element={<Location />} />
      </Routes>
    </MemoryRouter>,
  );

const proxies = [
  {
    id: "github",
    name: "GitHub MCP",
    version: "1.0.0",
    context: "/default/github",
    description: "Repository tools",
  },
  { id: "jira", name: "Jira MCP", version: "2.1.0", context: "/default/jira" },
];

beforeEach(() => {
  hoisted.canWrite = true;
  hoisted.canReadA2A = true;
  hoisted.canCreateServer = true;
  hoisted.list = { data: { list: proxies }, isLoading: false, error: null };
  hoisted.deleteProxy.mockReset();
  hoisted.addConfirmation.mockReset();
});

describe("MCPProxiesOrganization list", () => {
  it("lists MCP proxies with their versions and an add action", () => {
    renderAt("/org/acme/mcp-proxies");

    expect(screen.getByText("Proxies")).toBeInTheDocument();
    expect(screen.getByRole("tab", { name: "MCP proxies" })).toHaveAttribute("aria-selected", "true");
    expect(screen.getByRole("tab", { name: "A2A proxies" })).toHaveAttribute(
      "href",
      "/org/acme/a2a-proxies",
    );
    expect(screen.getByText("GitHub MCP")).toBeInTheDocument();
    expect(screen.getByText("Jira MCP")).toBeInTheDocument();
    expect(screen.getByText("2.1.0")).toBeInTheDocument();
    expect(
      screen.getByRole("link", { name: "Add MCP proxy" }),
    ).toHaveAttribute("href", "/org/acme/mcp-proxies/add");
  });

  it("filters the list by the search term", () => {
    renderAt("/org/acme/mcp-proxies");

    fireEvent.change(screen.getByPlaceholderText("Search MCP proxies"), {
      target: { value: "repository" },
    });

    expect(screen.getByText("GitHub MCP")).toBeInTheDocument();
    expect(screen.queryByText("Jira MCP")).not.toBeInTheDocument();

    fireEvent.change(screen.getByPlaceholderText("Search MCP proxies"), {
      target: { value: "nothing-matches" },
    });
    expect(
      screen.getByText("No MCP proxies match your search"),
    ).toBeInTheDocument();
  });

  it("opens a server's page when its row is clicked", () => {
    renderAt("/org/acme/mcp-proxies");

    fireEvent.click(screen.getByText("Jira MCP"));

    expect(screen.getByText("view page")).toBeInTheDocument();
    expect(screen.getByTestId("location")).toHaveTextContent(
      "/org/acme/mcp-proxies/view/jira",
    );
  });

  it("asks for confirmation and deletes the server on confirm", () => {
    renderAt("/org/acme/mcp-proxies");

    // The row reveals Delete on hover, so the button is in the DOM but CSS-hidden.
    fireEvent.click(screen.getAllByRole("button", { name: "Delete", hidden: true })[0]);

    expect(hoisted.addConfirmation).toHaveBeenCalledTimes(1);
    const confirmation = hoisted.addConfirmation.mock.calls[0][0];
    expect(confirmation.title).toBe("Delete MCP Proxy");
    expect(confirmation.description).toContain("GitHub MCP");
    expect(hoisted.deleteProxy).not.toHaveBeenCalled();

    confirmation.onConfirm();
    expect(hoisted.deleteProxy).toHaveBeenCalledWith({
      orgName: "acme",
      proxyId: "github",
    });
    // The click on Delete must not also open the row.
    expect(screen.getByTestId("location")).toHaveTextContent(
      "/org/acme/mcp-proxies",
    );
  });

  it("shows the empty state with the register action when there are no servers", () => {
    hoisted.list = { data: { list: [] }, isLoading: false, error: null };
    renderAt("/org/acme/mcp-proxies");

    expect(screen.getByText("No MCP Proxies Yet")).toBeInTheDocument();
    // Only the empty-state CTA, not the header action.
    expect(
      screen.getAllByRole("link", { name: "Add MCP proxy" }),
    ).toHaveLength(1);
  });

  it("shows the load error", () => {
    hoisted.list = {
      data: undefined,
      isLoading: false,
      error: new Error("backend unavailable"),
    };
    renderAt("/org/acme/mcp-proxies");

    expect(screen.getByText(/backend unavailable/)).toBeInTheDocument();
    expect(screen.queryByText("GitHub MCP")).not.toBeInTheDocument();
  });

  it("hides register and delete actions without write access", () => {
    hoisted.canWrite = false;
    renderAt("/org/acme/mcp-proxies");

    expect(screen.getByText("GitHub MCP")).toBeInTheDocument();
    expect(
      screen.queryByRole("link", { name: "Add MCP proxy" }),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: "Delete", hidden: true }),
    ).not.toBeInTheDocument();
  });
});

describe("MCPProxiesOrganization for a proxy writer who can't fetch server info", () => {
  beforeEach(() => {
    hoisted.canCreateServer = false;
  });

  it("offers no Add, but keeps deleting and editing", () => {
    const { unmount } = renderAt("/org/acme/mcp-proxies");
    expect(screen.queryByRole("link", { name: "Add MCP proxy" })).not.toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: "Delete", hidden: true })).not.toHaveLength(0);
    unmount();
    renderAt("/org/acme/mcp-proxies/view/github/edit");
    expect(screen.getByText("edit page")).toBeInTheDocument();
  });

  it("sends the add page's URL back to the list", () => {
    renderAt("/org/acme/mcp-proxies/add");
    expect(screen.getByTestId("location")).toHaveTextContent(/^\/org\/acme\/mcp-proxies$/);
    expect(screen.queryByText("add form cancel")).not.toBeInTheDocument();
  });
});

describe("MCPProxiesOrganization in a project", () => {
  beforeEach(() => {
    hoisted.projectList = {
      data: { list: [proxies[0], { id: "orders", name: "Orders MCP", projectName: "web" }] },
      isLoading: false,
      error: null,
    };
  });

  it("lists the project's proxies along with the organization's, beside the project's A2A tab", () => {
    renderAt("/org/acme/project/web/mcp-proxies");
    expect(hoisted.listScoped).toHaveBeenCalledWith({ orgName: "acme", projName: "web" });
    expect(screen.getByRole("columnheader", { name: "Level" })).toBeInTheDocument();
    expect(within(rowOf("GitHub MCP")).getByText("Organization")).toBeInTheDocument();
    expect(within(rowOf("Orders MCP")).getByText("Project")).toBeInTheDocument();
    expect(screen.getByRole("tab", { name: "A2A proxies" })).toHaveAttribute(
      "href",
      "/org/acme/project/web/a2a-proxies",
    );
    expect(screen.getByRole("link", { name: "Add MCP proxy" })).toHaveAttribute(
      "href",
      "/org/acme/project/web/mcp-proxies/add",
    );
  });

  it("leaves out the project's A2A tab for users who can't read A2A proxies", () => {
    hoisted.canReadA2A = false;
    renderAt("/org/acme/project/web/mcp-proxies");
    expect(screen.getByRole("tab", { name: "MCP proxies" })).toBeInTheDocument();
    expect(screen.queryByRole("tab", { name: "A2A proxies" })).not.toBeInTheDocument();
  });

  it("stays in the project when a proxy is opened or the form is cancelled", () => {
    const { unmount } = renderAt("/org/acme/project/web/mcp-proxies");
    fireEvent.click(screen.getByText("Orders MCP"));
    expect(screen.getByTestId("location")).toHaveTextContent(
      "/org/acme/project/web/mcp-proxies/view/orders",
    );
    unmount();
    renderAt("/org/acme/project/web/mcp-proxies/add");
    fireEvent.click(screen.getByText("add form cancel"));
    expect(screen.getByTestId("location")).toHaveTextContent(
      /^\/org\/acme\/project\/web\/mcp-proxies$/,
    );
  });
});

describe("MCPProxiesOrganization routes", () => {
  it("renders the register page and returns to the list on cancel", () => {
    renderAt("/org/acme/mcp-proxies/add");

    expect(screen.getByText("Add MCP Proxy")).toBeInTheDocument();
    fireEvent.click(screen.getByText("add form cancel"));

    expect(screen.getByTestId("location")).toHaveTextContent(
      /^\/org\/acme\/mcp-proxies$/,
    );
  });

  it("redirects the register page to the list without write access", () => {
    hoisted.canWrite = false;
    renderAt("/org/acme/mcp-proxies/add");
    expect(screen.queryByText("Add MCP Proxy")).not.toBeInTheDocument();
    expect(screen.getByTestId("location")).toHaveTextContent(
      /^\/org\/acme\/mcp-proxies$/,
    );
  });

  it("does not render the edit page without write access", () => {
    hoisted.canWrite = false;
    renderAt("/org/acme/mcp-proxies/view/github/edit");

    expect(screen.queryByText("edit page")).not.toBeInTheDocument();
    expect(screen.getByTestId("location")).toHaveTextContent(
      /^\/org\/acme\/mcp-proxies$/,
    );
  });

  it("renders the edit page with write access", () => {
    renderAt("/org/acme/mcp-proxies/view/github/edit");

    expect(screen.getByText("edit page")).toBeInTheDocument();
  });

  it("redirects unknown paths to the list", () => {
    renderAt("/org/acme/mcp-proxies/does-not-exist");

    expect(screen.getByTestId("location")).toHaveTextContent(
      /^\/org\/acme\/mcp-proxies$/,
    );
    expect(screen.getByText("GitHub MCP")).toBeInTheDocument();
  });
});

describe("A2A proxies tab", () => {
  it("shows the coming-soon notice under the Proxies tabs", async () => {
    const { A2AProxiesOrganization } = await import("./A2AProxies.Organization");
    render(
      <MemoryRouter initialEntries={["/org/acme/a2a-proxies"]}>
        <ThemeProvider theme={createTheme()}>
          <Routes>
            <Route path="/org/:orgId/a2a-proxies" element={<A2AProxiesOrganization />} />
          </Routes>
        </ThemeProvider>
      </MemoryRouter>,
    );
    expect(screen.getByText("A2A proxies are coming soon")).toBeInTheDocument();
    expect(screen.getByRole("tab", { name: "A2A proxies" })).toHaveAttribute("aria-selected", "true");
    expect(screen.getByRole("tab", { name: "MCP proxies" })).toHaveAttribute(
      "href",
      "/org/acme/mcp-proxies",
    );
  });
});
