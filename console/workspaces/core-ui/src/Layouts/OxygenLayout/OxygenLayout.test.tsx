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

import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { OxygenUIThemeProvider, PageContent } from "@wso2/oxygen-ui";
import {
  PLUGIN_API_VERSION,
  type PluginAgentTabContribution,
  type PluginNavItemContribution,
  type UIModuleManifest,
} from "@agent-management-platform/types";
import {
  useAgentFrame,
  usePageFooter,
  type ExternalModule,
} from "@agent-management-platform/views";
import { PluginActivators, PluginProvider } from "../../plugins";
import { MountPoints } from "../../types";
import { OxygenLayout } from "./OxygenLayout";


const mocks = vi.hoisted(() => ({
  auth: {} as Record<string, unknown>,
  idp: false,
  flags: {} as Record<string, boolean>,
  agent: {} as { data?: unknown; isLoading: boolean },
  envs: {} as { environments: { name: string }[]; isLoading: boolean },
  profile: undefined as unknown,
  profileOptions: [] as unknown[],
  canManageSecrets: true,
  projects: undefined as unknown,
}));

vi.mock("@agent-management-platform/auth", async (importOriginal) => ({
  ...(await importOriginal<object>()),
  useAuthHooks: () => mocks.auth,
  get hasIdentityAdmin() {
    return mocks.idp;
  },
}));

vi.mock("@agent-management-platform/feature-management", async (importOriginal) => ({
  ...(await importOriginal<object>()),
  useFeatureFlag: (key: string) => !!mocks.flags[key],
}));

vi.mock("@agent-management-platform/shared-component", async (importOriginal) => ({
  ...(await importOriginal<object>()),
  useOrgEnvironmentsState: () => ({ ...mocks.envs, isError: false }),
}));

// Stable like a real query result: a new object per render would loop the
// manifest effect in PluginActivators.
const uiManifest = vi.hoisted(() => ({
  data: { modules: [] as string[] },
  isError: false,
  isPending: false,
}));

vi.mock("@agent-management-platform/api-client", async (importOriginal) => ({
  ...(await importOriginal<object>()),
  useRuntimeConfig: () => uiManifest,
  useRouteAgent: () => mocks.agent,
  useGetUserProfile: (_params: unknown, options?: unknown) => {
    mocks.profileOptions.push(options);
    return { data: mocks.profile };
  },
  useUpdateUserProfile: () => ({ mutateAsync: vi.fn(), isPending: false, error: null }),
  useListOrganizations: () => ({
    data: { organizations: [{ name: "ns-acme", handle: "acme", displayName: "Acme" }], total: 1 },
  }),
  useListProjects: () => ({ data: mocks.projects }),
  useListAgents: () => ({ data: undefined }),
}));

const Icon = () => <svg />;

function nav(
  id: string,
  level: PluginNavItemContribution["level"],
  path: string,
  extra: Partial<PluginNavItemContribution> = {},
): PluginNavItemContribution {
  return {
    type: "nav-item",
    id,
    level,
    label: extra.label ?? id,
    icon: Icon,
    route: { path, wildPath: `${path}/*` },
    ...extra,
  };
}

function tab(
  id: string,
  path: string,
  group: PluginAgentTabContribution["group"],
): PluginAgentTabContribution {
  return { type: "agent-tab", id, label: id, icon: Icon, route: { path, wildPath: path }, group };
}

const coreModule: UIModuleManifest = {
  id: "core",
  name: "Core",
  description: "",
  apiVersion: PLUGIN_API_VERSION,
  core: true,
  plugins: [
    {
      id: "core-nav",
      name: "Core nav",
      apiVersion: PLUGIN_API_VERSION,
      contributions: [
        nav("Overview", "org", "/org/:orgId/overview", { section: "main", order: 1 }),
        nav("Projects", "org", "/org/:orgId/projects", { section: "main", order: 2, orgOnly: true }),
        nav("Settings", "org", "/org/:orgId/settings", { section: "footer", pinBottom: true }),
        nav("Help", "org", "/org/:orgId/help", { section: "footer", dividerBefore: true }),
        nav("Gateways", "org", "/org/:orgId/gateways", { section: "resources" }),
        nav("Agent identities", "org", "/org/:orgId/agent-identities", {
          section: "agents",
          order: 20,
        }),
        nav("Evaluators", "org", "/org/:orgId/evaluators", { section: "agents", order: 30 }),
        // Listed out of order: a section sorts its items by order.
        nav("Model catalog", "org", "/org/:orgId/models", { section: "models", order: 20 }),
        nav("LLM providers", "org", "/org/:orgId/llm-providers", { section: "models", order: 10 }),
        nav("Orphan", "org", "/org/:orgId/orphan", { section: "no-such-slot" }),
        nav("Secrets", "org", "/org/:orgId/secrets", {
          section: "resources",
          // Stands in for a permission check: hidden when the user lacks it.
          useActivation: () => mocks.canManageSecrets,
        }),
        nav("Budgets", "org", "/org/:orgId/budgets", { section: "cost", locked: true }),
        nav("Groups", "org", "/org/:orgId/groups", {
          section: "cost",
          locked: true,
          requires: { type: "config-module", module: "Agent Identity", docsPath: "/identity/" },
        }),
        nav("Roles", "org", "/org/:orgId/roles", {
          section: "cost",
          locked: true,
          requires: { type: "config-module", module: "Agent Identity" },
        }),
        nav("Agent list", "org", "/org/:orgId/project/:projectId/agents", {
          label: "All agents",
          section: "resources",
          fallbackPath: "/org/:orgId/projects",
        }),
        nav("Project deploys", "org", "/org/:orgId/project/:projectId/deploys", {
          label: "Deploys",
          section: "resources",
        }),
        nav("Org events", "org", "/org/:orgId/events", { label: "Events", section: "footer" }),
        nav("Project events", "project", "/org/:orgId/project/:projectId/events", {
          label: "Events",
          section: "footer",
        }),
        nav("Agents", "project", "/org/:orgId/project/:projectId/agents", { section: "main" }),
        // Listed out of order: tabs sort by group, then order.
        tab("Deploy", "/org/:orgId/project/:projectId/agents/:agentId/env/:envId", "lifecycle"),
        tab("Agent overview", "/org/:orgId/project/:projectId/agents/:agentId", "main"),
      ],
    },
  ],
};

// A non-core module whose server module is off: its menu items stay, locked.
const offModule: UIModuleManifest = {
  id: "observability",
  name: "Observability",
  description: "",
  apiVersion: PLUGIN_API_VERSION,
  plugins: [
    {
      id: "obs",
      name: "Obs",
      apiVersion: PLUGIN_API_VERSION,
      contributions: [nav("Traces", "org", "/org/:orgId/traces", { section: "main" })],
    },
  ],
};

const panel = (mountPoint: string, text: string): ExternalModule => ({
  kind: "component",
  mountPoint,
  moduleName: text,
  component: () => <span>{text}</span>,
});

const runtimeConfig = (window as unknown as { __RUNTIME_CONFIG__: Record<string, unknown> })
  .__RUNTIME_CONFIG__;

// Pages render the layout footer through PageContent (as PageLayout does).
function Where() {
  const footer = usePageFooter();
  const frame = useAgentFrame();
  return (
    <PageContent footer={footer}>
      <div data-testid="where">{useLocation().pathname}</div>
      {/* The pages the agent header frames, for the agent-frame tests. */}
      <div data-testid="framed">{frame ? frame.tabPaths.join(",") : "none"}</div>
    </PageContent>
  );
}

function renderAt(path: string, externalModules: ExternalModule[] = []) {
  return render(
    <OxygenUIThemeProvider>
      <MemoryRouter initialEntries={[path]}>
        <PluginProvider modules={[coreModule, offModule]} externalModules={externalModules}>
          <PluginActivators />
          <Routes>
            {[
              "/org/:orgId/*",
              "/org/:orgId/project/:projectId/*",
              "/org/:orgId/project/:projectId/agents/:agentId/*",
              "/elsewhere",
            ].map((p) => (
              <Route key={p} path={p} element={<OxygenLayout />}>
                <Route path="*" element={<Where />} />
              </Route>
            ))}
          </Routes>
        </PluginProvider>
      </MemoryRouter>
    </OxygenUIThemeProvider>,
  );
}

beforeEach(() => {
  mocks.auth = {
    userInfo: { sub: "u1", givenName: "Jane", familyName: "Doe", email: "jane@example.com" },
    logout: vi.fn().mockResolvedValue(undefined),
  };
  mocks.idp = false;
  mocks.flags = {};
  mocks.agent = { data: undefined, isLoading: false };
  mocks.envs = { environments: [{ name: "dev" }], isLoading: false };
  mocks.profile = undefined;
  mocks.canManageSecrets = true;
  mocks.projects = undefined;
  delete runtimeConfig.acpVersion;
  delete runtimeConfig.docsUrl;
  delete runtimeConfig.footerLinks;
});

describe("OxygenLayout profile", () => {
  // The layout only shows the profile's picture, so a missing profile must not
  // pop an error over a page that loaded fine.
  it("reads the profile silently", () => {
    mocks.profileOptions.length = 0;
    renderAt("/org/acme/overview", []);
    expect(mocks.profileOptions.length).toBeGreaterThan(0);
    const silent = mocks.profileOptions.map((o) => (o as { silent?: boolean })?.silent);
    expect(silent.every((s) => s === true)).toBe(true);
  });
});

describe("OxygenLayout navigation", () => {
  it("lays out the org menu by slot and renders the page", () => {
    renderAt("/org/acme/overview", [
      {
        kind: "nav-item",
        mountPoint: "nav",
        moduleName: "legacy",
        level: "org",
        title: "Legacy page",
        route: "/org/:orgId/legacy",
        icon: <Icon />,
      },
      {
        kind: "nav-item",
        mountPoint: "nav",
        moduleName: "legacy-project",
        level: "project",
        title: "Legacy project page",
        route: "/org/:orgId/project/:projectId/legacy",
        icon: <Icon />,
      },
    ]);
    expect(screen.getByTestId("where")).toHaveTextContent("/org/acme/overview");
    expect(screen.getByRole("link", { name: "Overview" })).toHaveAttribute(
      "href",
      "/org/acme/overview",
    );
    expect(screen.getByText("Resources")).toBeInTheDocument();
    for (const label of ["Projects", "Settings", "Help", "Gateways", "Orphan", "Secrets"]) {
      expect(screen.getByText(label)).toBeInTheDocument();
    }
    expect(screen.getByRole("link", { name: "Legacy page" })).toHaveAttribute(
      "href",
      "/org/acme/legacy",
    );
    expect(screen.queryByText("Legacy project page")).not.toBeInTheDocument();
    // Other levels' items stay out of the org menu.
    expect(screen.queryByRole("link", { name: "Agents" })).not.toBeInTheDocument();
  });

  it("hides nav items the user may not see", () => {
    mocks.canManageSecrets = false;
    renderAt("/org/acme/overview");
    expect(screen.getByText("Gateways")).toBeInTheDocument();
    expect(screen.queryByText("Secrets")).not.toBeInTheDocument();
  });

  it("keeps the items of a module that is off, locked and asking for the module", async () => {
    renderAt("/org/acme/overview");
    // Not a link: the item opens the dialog, not /traces.
    expect(screen.queryByRole("link", { name: /Traces/ })).not.toBeInTheDocument();
    fireEvent.click(screen.getByText("Traces"));
    expect(
      await screen.findByRole("dialog", { name: "Traces requires the Observability module" }),
    ).toBeInTheDocument();
    expect(screen.getByTestId("where")).toHaveTextContent("/org/acme/overview");
  });

  it("keeps the same menu inside a project, adding its project items", () => {
    renderAt("/org/acme/project/p1/agents");
    // Budgets is in the Cost section, which starts closed: its title is there.
    for (const label of ["Overview", "Gateways", "Cost", "Settings"]) {
      expect(screen.getByText(label)).toBeInTheDocument();
    }
    expect(screen.getByRole("link", { name: "Agents" })).toHaveAttribute(
      "href",
      "/org/acme/project/p1/agents",
    );
  });

  it("shows an org-only item (Projects) only outside a project", () => {
    const { unmount } = renderAt("/org/acme/overview");
    expect(screen.getByRole("link", { name: "Projects" })).toBeInTheDocument();
    unmount();
    renderAt("/org/acme/project/p1/agents");
    expect(screen.queryByText("Projects")).not.toBeInTheDocument();
  });

  it("keeps the same menu on an agent's pages, without the agent's own pages", () => {
    mocks.agent = { data: { provisioning: { type: "internal" } }, isLoading: false };
    renderAt("/org/acme/project/p1/agents/a1");
    expect(screen.getByText("Gateways")).toBeInTheDocument();
    expect(screen.queryByText("Projects")).not.toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Agents" })).toHaveAttribute(
      "href",
      "/org/acme/project/p1/agents",
    );
    // The agent's own pages are tabs on the page, not sidebar items.
    expect(screen.queryByText("Agent lifecycle")).not.toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Deploy" })).not.toBeInTheDocument();
    expect(screen.queryByText("Agent overview")).not.toBeInTheDocument();
  });

  it("shows the menu while the agent loads", () => {
    mocks.agent = { isLoading: true };
    renderAt("/org/acme/project/p1/agents/a1");
    expect(screen.getByText("Gateways")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Agents" })).toBeInTheDocument();
  });

  it("swaps an org item for the project's item with the same label inside a project", () => {
    const { unmount } = renderAt("/org/acme/overview");
    expect(screen.getByRole("link", { name: "Events" })).toHaveAttribute(
      "href",
      "/org/acme/events",
    );
    unmount();
    renderAt("/org/acme/project/p1/agents");
    const events = screen.getAllByRole("link", { name: "Events" });
    expect(events).toHaveLength(1);
    expect(events[0]).toHaveAttribute("href", "/org/acme/project/p1/events");
  });

  it("points project-scoped links at the current project", () => {
    renderAt("/org/acme/project/p1/edit");
    expect(screen.getByRole("link", { name: "All agents" })).toHaveAttribute(
      "href",
      "/org/acme/project/p1/agents",
    );
  });

  it("outside a project, links an item with a fallback there and others to the first project", () => {
    mocks.projects = {
      list: [
        { metadata: { name: "first" }, spec: { displayName: "First" } },
        { metadata: { name: "second" }, spec: { displayName: "Second" } },
      ],
    };
    renderAt("/org/acme/overview");
    // e.g. Agents: a page that asks which project.
    expect(screen.getByRole("link", { name: "All agents" })).toHaveAttribute(
      "href",
      "/org/acme/projects",
    );
    expect(screen.getByRole("link", { name: "Deploys" })).toHaveAttribute(
      "href",
      "/org/acme/project/first/deploys",
    );
  });

  it("uses the fallback link when the org has no project", () => {
    renderAt("/org/acme/overview");
    expect(screen.getByRole("link", { name: "All agents" })).toHaveAttribute(
      "href",
      "/org/acme/projects",
    );
  });

  it("keeps the agent header on the overview of an agent with no tabs", () => {
    // An internal agent with no environment yet has no agent pages to tab between.
    mocks.agent = { data: { provisioning: { type: "internal" } }, isLoading: false };
    mocks.envs = { environments: [], isLoading: false };
    renderAt("/org/acme/project/p1/agents/a1");
    expect(screen.getByTestId("framed")).toHaveTextContent("/org/acme/project/p1/agents/a1");
  });

  it("frames an agent's tab pages, in group order, with old-style agent pages after them", () => {
    mocks.agent = { data: { provisioning: { type: "external" } }, isLoading: false };
    renderAt("/org/acme/project/p1/agents/a1", [
      {
        kind: "nav-item",
        mountPoint: "nav",
        moduleName: "legacy-agent",
        level: "component",
        title: "Legacy agent page",
        route: "/org/:orgId/project/:projectId/agents/:agentId/legacy",
        icon: <Icon />,
      },
    ]);
    expect(screen.getByTestId("framed")).toHaveTextContent(
      [
        "/org/acme/project/p1/agents/a1",
        "/org/acme/project/p1/agents/a1/env/dev",
        "/org/acme/project/p1/agents/a1/legacy",
      ].join(","),
    );
  });

  it("frames a tab page deep-linked while the agent loads, so its header doesn't swap", () => {
    mocks.agent = { isLoading: true };
    renderAt("/org/acme/project/p1/agents/a1/env/dev");
    expect(screen.getByTestId("framed").textContent).toContain(
      "/org/acme/project/p1/agents/a1/env/dev",
    );
  });

  it("frames no page outside an agent", () => {
    renderAt("/org/acme/overview");
    expect(screen.getByTestId("framed")).toHaveTextContent("none");
  });

  it("shows no menu outside an org", () => {
    renderAt("/elsewhere");
    expect(screen.queryByText("Overview")).not.toBeInTheDocument();
  });

  it("collapses and expands the sidebar", () => {
    renderAt("/org/acme/overview");
    fireEvent.click(screen.getByText("Collapse"));
    expect(screen.getByText("Expand")).toBeInTheDocument();
    fireEvent.click(screen.getByText("Expand"));
    expect(screen.getByText("Collapse")).toBeInTheDocument();
  });

  it("starts collapsible sections closed and toggles them from the title", () => {
    renderAt("/org/acme/overview");
    const cost = screen.getByRole("button", { name: "Cost" });
    expect(cost).toHaveAttribute("aria-expanded", "false");
    expect(screen.queryByText("Budgets")).not.toBeInTheDocument();
    fireEvent.click(cost);
    expect(cost).toHaveAttribute("aria-expanded", "true");
    expect(screen.getByText("Budgets")).toBeInTheDocument();
    fireEvent.click(cost);
    expect(screen.queryByText("Budgets")).not.toBeInTheDocument();
  });

  it("opens the section holding the current page", () => {
    renderAt("/org/acme/budgets");
    expect(screen.getByRole("button", { name: "Cost" })).toHaveAttribute("aria-expanded", "true");
    expect(screen.getByRole("link", { name: /Budgets/ })).toBeInTheDocument();
  });

  it("draws a divider above Agent management and Resources only", () => {
    renderAt("/org/acme/overview");
    for (const title of ["Agent management", "Resources"]) {
      const category = screen.getByText(title).closest(".MuiBox-root")!;
      expect(category.previousElementSibling).toHaveClass("MuiDivider-root");
    }
    const cost = screen.getByRole("button", { name: "Cost" }).closest(".MuiBox-root")!;
    expect(cost.previousElementSibling).not.toHaveClass("MuiDivider-root");
  });

  it("draws a divider between the last group and the items set apart after it", () => {
    renderAt("/org/acme/overview");
    const help = screen.getByRole("link", { name: "Help" }).closest(".MuiBox-root")!;
    expect(help.previousElementSibling).toHaveClass("MuiDivider-root");
  });

  it("shows an Agent management section above Resources holding agents' identities and evaluators", () => {
    renderAt("/org/acme/overview");
    const agents = screen.getByText("Agent management").closest(".MuiBox-root")! as HTMLElement;
    const resources = screen.getByText("Resources").closest(".MuiBox-root")!;
    expect(
      agents.compareDocumentPosition(resources) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Agent management" })).not.toBeInTheDocument();
    expect(within(agents).getByRole("link", { name: "Agent identities" })).toBeInTheDocument();
    expect(within(agents).queryByText("Evaluation")).not.toBeInTheDocument();
    expect(within(agents).getByRole("link", { name: "Evaluators" })).toHaveAttribute(
      "href",
      "/org/acme/evaluators",
    );
  });

  it("nests LLM providers and the model catalog under a Models item in Resources", () => {
    renderAt("/org/acme/overview");
    const resources = screen.getByText("Resources").closest(".MuiBox-root")!;
    const group = within(resources as HTMLElement).getByText("Models");
    expect(screen.queryByRole("link", { name: "LLM providers" })).not.toBeInTheDocument();
    fireEvent.click(group);
    const links = within(resources as HTMLElement)
      .getAllByRole("link")
      .map((l) => l.textContent);
    expect(links).toEqual(expect.arrayContaining(["LLM providers", "Model catalog"]));
    expect(links.indexOf("LLM providers")).toBeLessThan(links.indexOf("Model catalog"));
    expect(screen.getByRole("link", { name: "Model catalog" })).toHaveAttribute(
      "href",
      "/org/acme/models",
    );
  });

  it("opens the Models item on one of its pages", () => {
    renderAt("/org/acme/models");
    expect(screen.getByRole("link", { name: "Model catalog" })).toHaveAttribute(
      "href",
      "/org/acme/models",
    );
    expect(screen.getByRole("link", { name: "LLM providers" })).toBeInTheDocument();
  });

  it("shows Resources as a plain title that always stays open", () => {
    renderAt("/org/acme/overview");
    expect(screen.getByText("Resources")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Resources" })).not.toBeInTheDocument();
  });

  it("explains a server module an item needs instead of opening its page", async () => {
    runtimeConfig.docsUrl = "https://docs.example.com/";
    renderAt("/org/acme/overview");
    fireEvent.click(screen.getByRole("button", { name: "Cost" }));
    // Not a link: the item opens the dialog, not /groups.
    expect(screen.queryByRole("link", { name: /Groups/ })).not.toBeInTheDocument();
    fireEvent.click(screen.getByText("Groups"));

    const dialog = await screen.findByRole("dialog", {
      name: "Groups requires the Agent Identity module",
    });
    expect(screen.getByTestId("where")).toHaveTextContent("/org/acme/overview");
    expect(within(dialog).getByText(/enable it in the server configuration/)).toBeInTheDocument();
    // Everything the module adds.
    expect(within(dialog).getByText("Included with Agent Identity")).toBeInTheDocument();
    for (const label of ["Groups", "Roles"]) {
      expect(within(dialog).getByText(label, { selector: ".MuiChip-label" })).toBeInTheDocument();
    }
    const docs = within(dialog).getByRole("link", { name: /How to enable Agent Identity/ });
    expect(docs).toHaveAttribute("href", "https://docs.example.com/identity/");
    expect(docs).toHaveAttribute("target", "_blank");

    fireEvent.click(within(dialog).getByRole("button", { name: "Got it" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
  });

  it("leaves out the docs link when no docs URL is configured", async () => {
    renderAt("/org/acme/overview");
    fireEvent.click(screen.getByRole("button", { name: "Cost" }));
    fireEvent.click(screen.getByText("Roles"));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).queryByRole("link")).not.toBeInTheDocument();
  });

  it("marks a locked item with a lock", () => {
    renderAt("/org/acme/overview");
    fireEvent.click(screen.getByRole("button", { name: "Cost" }));
    const budgets = screen.getByRole("link", { name: /Budgets/ });
    expect(within(budgets).getByRole("img", { name: "Locked" })).toBeInTheDocument();
    // Dimmed: icon, label and lock alike.
    expect(getComputedStyle(within(budgets).getByRole("button")).opacity).toBe("0.5");
    const gateways = screen.getByRole("link", { name: /Gateways/ });
    expect(within(gateways).queryByRole("img", { name: "Locked" })).not.toBeInTheDocument();
    expect(getComputedStyle(within(gateways).getByRole("button")).opacity).not.toBe("0.5");
  });
});

describe("OxygenLayout header and footer", () => {
  it("shows the user's name and initials, and signs out", async () => {
    renderAt("/org/acme/overview");
    expect(screen.getAllByText("JD").length).toBeGreaterThan(0);
    fireEvent.click(screen.getAllByText("JD")[0]);
    expect(await screen.findByText("jane@example.com")).toBeInTheDocument();
    expect(screen.queryByText("Profile settings")).not.toBeInTheDocument();
    expect(screen.queryByText("AI module manager")).not.toBeInTheDocument();
    fireEvent.click(screen.getByText("Sign out"));
    expect(mocks.auth.logout).toHaveBeenCalled();
  });

  it("uses the profile picture when there is one", () => {
    mocks.profile = { attributes: { picture: "https://example.com/me.png" } };
    renderAt("/org/acme/overview");
    expect(screen.queryByText("JD")).not.toBeInTheDocument();
    expect(document.querySelector('img[src="https://example.com/me.png"]')).not.toBeNull();
  });

  it("falls back to the username, then a generic user", () => {
    mocks.auth = { ...mocks.auth, userInfo: { username: "jdoe" } };
    const view = renderAt("/org/acme/overview");
    expect(screen.getAllByText("J").length).toBeGreaterThan(0);
    view.unmount();
    mocks.auth = { ...mocks.auth, userInfo: undefined };
    renderAt("/org/acme/overview");
    expect(screen.getAllByText("U").length).toBeGreaterThan(0);
  });

  it("offers profile settings with an identity provider", async () => {
    mocks.idp = true;
    renderAt("/org/acme/overview");
    fireEvent.click(screen.getAllByText("JD")[0]);
    fireEvent.click(await screen.findByText("Profile settings"));
    expect(await screen.findByText("Profile Settings")).toBeInTheDocument();
  });

  it("goes home to the first org from the brand", () => {
    renderAt("/org/acme/project/p1/agents", [panel(MountPoints.TopLogo, "custom logo")]);
    fireEvent.click(screen.getByText("custom logo"));
    expect(screen.getByTestId("where")).toHaveTextContent(/^\/org\/acme$/);
  });

  it("renders header mount-point panels and replaces the logo", () => {
    renderAt("/org/acme/overview", [
      panel(MountPoints.TopStartPanel, "top start"),
      panel(MountPoints.TopLogo, "custom logo"),
      panel(MountPoints.TopLeftPanel, "top left"),
      panel(MountPoints.TopRightPanel, "top right"),
    ]);
    for (const text of ["top start", "custom logo", "top left", "top right"]) {
      expect(screen.getByText(text)).toBeInTheDocument();
    }
  });

  it("shows the version and configured footer links", () => {
    runtimeConfig.acpVersion = "v9.9.9";
    runtimeConfig.docsUrl = "https://docs.example.com";
    runtimeConfig.footerLinks = {
      supportUrl: "https://support.example.com",
      termsOfUseUrl: "https://terms.example.com",
      privacyPolicyUrl: "https://privacy.example.com",
    };
    renderAt("/org/acme/overview");
    expect(screen.getByText("v9.9.9")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Documentation" })).toHaveAttribute(
      "href",
      "https://docs.example.com/get-started/what-is-amp/",
    );
    expect(screen.getByRole("link", { name: "Support" })).toHaveAttribute(
      "href",
      "https://support.example.com",
    );
    expect(screen.getByRole("link", { name: "Terms of Use" })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Privacy Policy" })).toBeInTheDocument();
  });

  it("renders footer mount-point panels", () => {
    runtimeConfig.docsUrl = "https://docs.example.com";
    renderAt("/org/acme/overview", [
      panel(MountPoints.BottomLeftPanel, "bottom left"),
      panel(MountPoints.BottomRightPanel, "bottom right"),
    ]);
    expect(screen.getByText("bottom left")).toBeInTheDocument();
    expect(screen.getByText("bottom right")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Documentation" })).toBeInTheDocument();
  });

  it("leaves footer links out when they are not configured", () => {
    renderAt("/org/acme/overview");
    expect(screen.queryByRole("link", { name: "Documentation" })).not.toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Support" })).not.toBeInTheDocument();
  });
});

