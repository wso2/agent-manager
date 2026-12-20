/**
 * Copyright (c) (2025-2026), Choreo Labs LLC. (https://choreolabs.com).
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
import { Header, OxygenUIThemeProvider } from "@wso2/oxygen-ui";
import { TopNavigation } from "./TopNavigation";


const mocks = vi.hoisted(() => ({
  orgs: undefined as unknown,
  projects: undefined as unknown,
  agents: undefined as unknown,
  userInfo: {} as Record<string, unknown>,
}));

vi.mock("@agent-management-platform/auth", async (importOriginal) => ({
  ...(await importOriginal<object>()),
  useAuthHooks: () => ({ userInfo: mocks.userInfo }),
}));

vi.mock("@agent-management-platform/api-client", async (importOriginal) => ({
  ...(await importOriginal<object>()),
  useListOrganizations: () => ({ data: mocks.orgs }),
  useListProjects: () => ({ data: mocks.projects }),
  useListAgents: () => ({ data: mocks.agents }),
}));

function Where() {
  const location = useLocation();
  const state = location.state as { from?: string; openCreated?: boolean } | null;
  return (
    <div
      data-testid="where"
      data-from={state?.from ?? ""}
      data-open-created={String(state?.openCreated ?? false)}
    >
      {location.pathname}
    </div>
  );
}

function renderAt(path: string) {
  const element = (
    <>
      <Header>
        <TopNavigation />
      </Header>
      <Where />
    </>
  );
  return render(
    <OxygenUIThemeProvider>
      <MemoryRouter initialEntries={[path]}>
        <Routes>
          <Route path="/org/:orgId/*" element={element} />
          <Route path="/org/:orgId/project/:projectId/*" element={element} />
          <Route path="/org/:orgId/project/:projectId/agents/:agentId/*" element={element} />
        </Routes>
      </MemoryRouter>
    </OxygenUIThemeProvider>,
  );
}

const twoOrgs = {
  organizations: [
    { name: "ns-acme", handle: "acme", displayName: "Acme Corp" },
    { name: "ns-beta", handle: "beta", displayName: "" },
  ],
  total: 2,
};

beforeEach(() => {
  mocks.orgs = twoOrgs;
  mocks.projects = undefined;
  mocks.agents = undefined;
  mocks.userInfo = {};
});

describe("TopNavigation", () => {
  it("links the selected org and keeps the current org page when switching", () => {
    renderAt("/org/acme/gateways");
    expect(screen.getAllByText("Organization").length).toBeGreaterThan(0);
    expect(screen.getByRole("button", { name: "Acme Corp", hidden: true })).toHaveAttribute(
      "href",
      "/org/acme/gateways",
    );
    fireEvent.click(screen.getByRole("button", { name: "Switch organization", hidden: true }));
    const menu = screen.getAllByRole("menu", { hidden: true })[0];
    // An org without a display name is listed by its namespace.
    expect(within(menu).getByRole("menuitemradio", { name: "ns-beta", hidden: true })).toHaveAttribute(
      "href",
      "/org/beta/gateways",
    );
    fireEvent.click(within(menu).getByRole("menuitemradio", { name: "ns-beta", hidden: true }));
    expect(screen.getByTestId("where")).toHaveTextContent("/org/beta/gateways");
  });

  it("drops project-scoped pages from the org link", () => {
    renderAt("/org/acme/project/p1");
    expect(screen.getByRole("button", { name: "Acme Corp", hidden: true })).toHaveAttribute(
      "href",
      "/org/acme",
    );
  });

  it("names a single org from the user's claims when it has no display name", () => {
    mocks.orgs = { organizations: [{ name: "ns-solo", displayName: "" }], total: 1 };
    mocks.userInfo = { ouName: "Solo Org" };
    renderAt("/org/ns-solo");
    expect(screen.getAllByText("Organization").length).toBeGreaterThan(0);
    expect(screen.getByRole("button", { name: "Solo Org", hidden: true })).toBeInTheDocument();
  });

  it("hides the org card for an org not in the list", () => {
    renderAt("/org/unknown");
    expect(screen.queryAllByText("Organization")).toHaveLength(0);
  });

  it("offers to select or create a project when none is selected", () => {
    mocks.projects = { list: [{ metadata: { name: "p1" }, spec: { displayName: "Project One" } }] };
    renderAt("/org/acme/projects");
    fireEvent.click(screen.getByRole("button", { name: "Select or create a project", hidden: true }));
    const menu = screen.getAllByRole("menu", { hidden: true })[0];
    const actions = screen.getAllByRole("menu", { hidden: true })[1];
    expect(within(actions).getByRole("menuitem", { name: /Create a Project/, hidden: true })).toHaveAttribute(
      "href",
      "/org/acme/newProject",
    );
    expect(within(menu).getByRole("menuitemradio", { name: "Project One", hidden: true })).toHaveAttribute(
      "href",
      "/org/acme/project/p1",
    );
    // The create page is told where it was opened from, so Cancel returns here, and
    // that a switcher opened it, so it opens the project it creates.
    fireEvent.click(within(actions).getByRole("menuitem", { name: /Create a Project/, hidden: true }));
    expect(screen.getByTestId("where")).toHaveTextContent("/org/acme/newProject");
    expect(screen.getByTestId("where")).toHaveAttribute("data-from", "/org/acme/projects");
    expect(screen.getByTestId("where")).toHaveAttribute("data-open-created", "true");
  });

  it("shows the selected project and switches projects on the same page", () => {
    mocks.projects = {
      list: [
        { metadata: { name: "p1" }, spec: { displayName: "Project One" } },
        { metadata: { name: "p2" }, spec: { displayName: "Project Two" } },
      ],
    };
    renderAt("/org/acme/project/p1/settings");
    expect(screen.getByRole("button", { name: "Project One", hidden: true })).toHaveAttribute(
      "href",
      "/org/acme/project/p1/settings",
    );
    fireEvent.click(screen.getByRole("button", { name: "Switch project", hidden: true }));
    expect(screen.getByRole("menuitemradio", { name: "Project Two", hidden: true })).toHaveAttribute(
      "href",
      "/org/acme/project/p2/settings",
    );
  });

  it("keeps the agent listing when switching projects from it", () => {
    mocks.projects = {
      list: [
        { metadata: { name: "p1" }, spec: { displayName: "Project One" } },
        { metadata: { name: "p2" }, spec: { displayName: "Project Two" } },
      ],
    };
    mocks.agents = { agents: [] };
    renderAt("/org/acme/project/p1/agents");
    expect(screen.getByRole("button", { name: "Project One", hidden: true })).toHaveAttribute(
      "href",
      "/org/acme/project/p1/agents",
    );
  });

  it.each([
    ["agents", "/org/acme/agents", "/org/acme/project/p1/agents"],
    ["events", "/org/acme/events", "/org/acme/project/p1/events"],
    ["MCP servers", "/org/acme/mcp-servers", "/org/acme/project/p1/mcp-servers"],
    ["MCP proxies", "/org/acme/mcp-proxies", "/org/acme/project/p1/mcp-proxies"],
  ])("keeps %s when switching between the org and a project", (_page, orgPath, projectPath) => {
    mocks.projects = { list: [{ metadata: { name: "p1" }, spec: { displayName: "Project One" } }] };
    // Org Events also needs the events scopes.
    mocks.userInfo = { scope: "acp:events:read" };

    // Org level -> pick a project: that project's version of the page. (Org Agents
    // selects "All projects", so its menu is a switch menu.)
    const { unmount } = renderAt(orgPath);
    fireEvent.click(
      screen.getByRole("button", {
        name: /^(Select or create a project|Switch project)$/,
        hidden: true,
      }),
    );
    expect(screen.getByRole("menuitemradio", { name: "Project One", hidden: true })).toHaveAttribute(
      "href",
      projectPath,
    );
    unmount();

    // Project level -> the org link: the org's version of the page.
    renderAt(projectPath);
    expect(screen.getByRole("button", { name: "Acme Corp", hidden: true })).toHaveAttribute(
      "href",
      orgPath,
    );
  });

  it("opens the org root, not org Events, from project Events without the events scopes", () => {
    mocks.projects = { list: [{ metadata: { name: "p1" }, spec: { displayName: "Project One" } }] };
    renderAt("/org/acme/project/p1/events");
    expect(screen.getByRole("button", { name: "Acme Corp", hidden: true })).toHaveAttribute(
      "href",
      "/org/acme",
    );
  });

  it("reads All projects on the org's Agents page", () => {
    mocks.projects = { list: [{ metadata: { name: "p1" }, spec: { displayName: "Project One" } }] };
    renderAt("/org/acme/agents");
    expect(screen.getByRole("button", { name: "All projects", hidden: true })).toHaveAttribute(
      "href",
      "/org/acme/agents",
    );
  });

  it("offers All projects inside a project's Agents and an agent's pages", () => {
    mocks.projects = { list: [{ metadata: { name: "p1" }, spec: { displayName: "Project One" } }] };
    renderAt("/org/acme/project/p1/agents/a1/builds");
    fireEvent.click(screen.getByRole("button", { name: "Switch project", hidden: true }));
    expect(screen.getByRole("menuitemradio", { name: "All projects", hidden: true })).toHaveAttribute(
      "href",
      "/org/acme/agents",
    );
  });

  it.each(["/org/acme/gateways", "/org/acme/events", "/org/acme/project/p1/settings"])(
    "has no All projects entry outside Agents (%s)",
    (path) => {
      mocks.projects = { list: [{ metadata: { name: "p1" }, spec: { displayName: "Project One" } }] };
      renderAt(path);
      expect(screen.queryByRole("button", { name: "All projects", hidden: true })).not.toBeInTheDocument();
      fireEvent.click(
        screen.getByRole("button", {
          name: /^(Select or create a project|Switch project)$/,
          hidden: true,
        }),
      );
      expect(
        screen.queryByRole("menuitemradio", { name: "All projects", hidden: true }),
      ).not.toBeInTheDocument();
    },
  );

  it("opens a project's overview from an org page it has no version of", () => {
    mocks.projects = { list: [{ metadata: { name: "p1" }, spec: { displayName: "Project One" } }] };
    renderAt("/org/acme/gateways");
    fireEvent.click(screen.getByRole("button", { name: "Select or create a project", hidden: true }));
    expect(screen.getByRole("menuitemradio", { name: "Project One", hidden: true })).toHaveAttribute(
      "href",
      "/org/acme/project/p1",
    );
  });

  it("keeps Agents when leaving an agent's page from the header", () => {
    mocks.projects = {
      list: [
        { metadata: { name: "p1" }, spec: { displayName: "Project One" } },
        { metadata: { name: "p2" }, spec: { displayName: "Project Two" } },
      ],
    };
    renderAt("/org/acme/project/p1/agents/a1/builds");
    expect(screen.getByRole("button", { name: "Acme Corp", hidden: true })).toHaveAttribute(
      "href",
      "/org/acme/agents",
    );
    fireEvent.click(screen.getByRole("button", { name: "Switch project", hidden: true }));
    expect(screen.getByRole("menuitemradio", { name: "Project Two", hidden: true })).toHaveAttribute(
      "href",
      "/org/acme/project/p2/agents",
    );
  });

  it("does not offer an agent switcher; an agent's pages are tabs on the page", () => {
    mocks.projects = { list: [{ metadata: { name: "p1" }, spec: { displayName: "Project One" } }] };
    mocks.agents = { agents: [{ name: "a1", displayName: "Agent One" }] };
    renderAt("/org/acme/project/p1/agents/a1/builds");
    expect(screen.queryByRole("button", { name: "Agent One", hidden: true })).not.toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: "Select or create an agent", hidden: true }),
    ).not.toBeInTheDocument();
    // An agent's pages belong to Agents: the project link opens its agents.
    expect(screen.getByRole("button", { name: "Project One", hidden: true })).toHaveAttribute(
      "href",
      "/org/acme/project/p1/agents",
    );
  });
});
