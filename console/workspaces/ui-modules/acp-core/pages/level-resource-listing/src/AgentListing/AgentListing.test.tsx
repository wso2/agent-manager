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

type Confirmation = { title: string; description: string; onConfirm: () => void };

const hoisted = vi.hoisted(() => ({
  access: { agent_create: true, agent_delete: true } as Record<string, boolean>,
  agents: { data: undefined as unknown, isLoading: false, error: null as unknown },
  orgAgents: { data: undefined as unknown, isLoading: false, error: null as unknown },
  projects: { data: undefined } as { data: unknown; error?: unknown },
  canWriteProject: true,
  deleteAgent: vi.fn(),
  addConfirmation: vi.fn(),
}));

vi.mock("@agent-management-platform/api-client", () => ({
  ConsoleAction: {},
  useTrack: () => ({ track: vi.fn() }),
  useListAgents: () => hoisted.agents,
  useListAllAgents: () => hoisted.orgAgents,
  useListAllProjects: () => hoisted.projects,
  useDeleteAgent: () => ({ mutate: hoisted.deleteAgent }),
}));
vi.mock("@agent-management-platform/feature-management", () => ({
  useFeatureAccess: (feature: string) => hoisted.access[feature],
  useResourceAccess: () => ({ canWrite: hoisted.canWriteProject }),
}));
vi.mock("@agent-management-platform/shared-component", async (importOriginal) => ({
  ...(await importOriginal<object>()),
  useConfirmationDialog: () => ({ addConfirmation: hoisted.addConfirmation }),
}));

import { AgentListing } from "./AgentListing";
import { AgentList } from "./AgentList";

const Destination = () => {
  const location = useLocation();
  return <div>{`at ${location.pathname} ${JSON.stringify(location.state)}`}</div>;
};

const renderAt = (element: React.ReactNode) =>
  render(
    <MemoryRouter
      initialEntries={["/org/acme/project/shop/agents"]}
      future={{ v7_startTransition: true, v7_relativeSplatPath: true }}
    >
      <Routes>
        <Route path="/org/:orgId/project/:projectId/agents" element={element} />
        <Route path="*" element={<Destination />} />
      </Routes>
    </MemoryRouter>,
  );

const agent = (name: string, displayName: string, extra: Record<string, unknown> = {}) => ({
  name,
  displayName,
  projectName: "shop",
  createdAt: "2026-01-01T00:00:00Z",
  provisioning: { type: "internal" },
  agentType: { type: "agent-api", subType: "chat-api" },
  ...extra,
});

const someAgents = () => ({
  data: {
    agents: [
      agent("support-bot", "Support Bot", { labels: { env: "prod" } }),
      agent("sales-bot", "Sales Bot", { provisioning: { type: "external" }, agentType: {} }),
    ],
  },
  isLoading: false,
  error: null,
});

beforeEach(() => {
  vi.clearAllMocks();
  hoisted.access = { agent_create: true, agent_delete: true };
  hoisted.agents = someAgents();
  hoisted.orgAgents = { data: undefined, isLoading: false, error: null };
  hoisted.projects = { data: undefined, error: null };
  hoisted.canWriteProject = true;
});

describe("AgentListing", () => {
  it("lists the project's agents with their type", () => {
    renderAt(<AgentListing />);

    expect(screen.getByText("Agents")).toBeInTheDocument();
    expect(screen.getByText("Support Bot")).toBeInTheDocument();
    expect(screen.getByText("Platform · Chat")).toBeInTheDocument();
    expect(screen.getByText("Sales Bot")).toBeInTheDocument();
    expect(screen.getByText("External")).toBeInTheDocument();
  });

  it("opens the create-agent page from the header's New agent", () => {
    renderAt(<AgentListing />);

    fireEvent.click(screen.getByRole("button", { name: "New agent" }));

    expect(screen.getByText(/^at \/org\/acme\/project\/shop\/newAgent/)).toBeInTheDocument();
  });

  it("hides New agent from users who cannot create agents", () => {
    hoisted.access.agent_create = false;
    renderAt(<AgentListing />);

    expect(screen.getByText("Support Bot")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "New agent" })).not.toBeInTheDocument();
  });

  it("offers New agent only in the empty state when there are no agents", () => {
    hoisted.agents = { data: { agents: [] }, isLoading: false, error: null };
    renderAt(<AgentListing />);

    expect(screen.getByRole("heading", { name: "Create your first agent" })).toBeInTheDocument();
    expect(screen.getByText(/Agents call models and MCP tools on your behalf/)).toBeInTheDocument();
    expect(screen.getByTestId("empty-state-animation")).toBeInTheDocument();
    // The page-wide invitation replaces the listing: no empty table or search.
    expect(screen.queryByText("No agents found")).not.toBeInTheDocument();
    expect(screen.queryByPlaceholderText("Search agents")).not.toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: "New agent" })).toHaveLength(1);
  });

  it("opens the create-agent page from the empty state", () => {
    hoisted.agents = { data: { agents: [] }, isLoading: false, error: null };
    renderAt(<AgentListing />);

    fireEvent.click(screen.getByRole("button", { name: "New agent" }));

    expect(screen.getByText(/^at \/org\/acme\/project\/shop\/newAgent/)).toBeInTheDocument();
  });

  it("keeps the empty state's button from users who cannot create agents", () => {
    hoisted.agents = { data: { agents: [] }, isLoading: false, error: null };
    hoisted.access.agent_create = false;
    renderAt(<AgentListing />);

    expect(screen.getByRole("heading", { name: "Create your first agent" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "New agent" })).not.toBeInTheDocument();
  });
});

describe("AgentList", () => {
  it("opens an agent when its row is clicked", () => {
    renderAt(<AgentList />);

    fireEvent.click(screen.getByText("Sales Bot"));

    expect(
      screen.getByText(/^at \/org\/acme\/project\/shop\/agents\/sales-bot/),
    ).toBeInTheDocument();
  });

  it("filters by name and by key:value label", () => {
    renderAt(<AgentList />);
    const search = screen.getByPlaceholderText("Search agents");

    fireEvent.change(search, { target: { value: "sales" } });
    expect(screen.queryByText("Support Bot")).not.toBeInTheDocument();
    expect(screen.getByText("Sales Bot")).toBeInTheDocument();

    fireEvent.change(search, { target: { value: "env:prod" } });
    expect(screen.getByText("Support Bot")).toBeInTheDocument();
    expect(screen.queryByText("Sales Bot")).not.toBeInTheDocument();
  });

  it("says when no agent matches the search", () => {
    renderAt(<AgentList />);

    fireEvent.change(screen.getByPlaceholderText("Search agents"), {
      target: { value: "nothing" },
    });

    expect(
      screen.getByText("No agents match your search criteria. Try adjusting your search."),
    ).toBeInTheDocument();
  });

  it("asks before deleting an agent and deletes it on confirm", () => {
    renderAt(<AgentList />);

    const row = screen.getByText("Support Bot").closest("tr") as HTMLElement;
    // The row reveals Delete on hover, so the button is in the DOM but CSS-hidden.
    fireEvent.click(within(row).getByRole("button", { name: "Delete", hidden: true }));

    expect(screen.getByText("Support Bot")).toBeInTheDocument();
    const confirmation = hoisted.addConfirmation.mock.calls[0][0] as Confirmation;
    expect(confirmation.title).toBe("Delete Agent?");
    expect(confirmation.description).toContain('"Support Bot"');
    expect(hoisted.deleteAgent).not.toHaveBeenCalled();

    confirmation.onConfirm();

    expect(hoisted.deleteAgent).toHaveBeenCalledWith({
      orgName: "acme",
      projName: "shop",
      agentName: "support-bot",
    });
  });

  it("offers no Delete without the agent_delete permission", () => {
    hoisted.access.agent_delete = false;
    renderAt(<AgentList />);

    expect(screen.getByText("Support Bot")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Delete", hidden: true })).not.toBeInTheDocument();
  });

  it("shows New agent beside the search when asked to, carrying a way back", () => {
    renderAt(<AgentList showCreateAction />);

    fireEvent.click(screen.getByRole("button", { name: "New agent" }));

    expect(
      screen.getByText(
        'at /org/acme/project/shop/newAgent {"from":"/org/acme/project/shop/agents"}',
      ),
    ).toBeInTheDocument();
  });

  it("hides the agents while they load", () => {
    hoisted.agents = { data: undefined, isLoading: true, error: null };
    renderAt(<AgentList />);

    expect(screen.queryByText("Support Bot")).not.toBeInTheDocument();
    expect(screen.queryByPlaceholderText("Search agents")).not.toBeInTheDocument();
  });

  it("shows only the error when the agents could not be loaded", () => {
    hoisted.agents = { data: undefined, isLoading: false, error: new Error("Agents unavailable") };
    renderAt(<AgentList />);

    expect(screen.getByText("Agents unavailable")).toBeInTheDocument();
    expect(screen.queryByPlaceholderText("Search agents")).not.toBeInTheDocument();
  });

  it("keeps showing loaded agents alongside a refetch error", () => {
    hoisted.agents = { ...someAgents(), error: new Error("Refresh failed") };
    renderAt(<AgentList />);

    expect(screen.getByText("Refresh failed")).toBeInTheDocument();
    expect(screen.getByText("Support Bot")).toBeInTheDocument();
  });

  it("pages through more than five agents", () => {
    hoisted.agents = {
      data: { agents: Array.from({ length: 7 }, (_, i) => agent(`bot-${i}`, `Bot ${i}`)) },
      isLoading: false,
      error: null,
    };
    renderAt(<AgentList />);

    expect(screen.getByText("Bot 4")).toBeInTheDocument();
    expect(screen.queryByText("Bot 5")).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Go to next page" }));

    expect(screen.getByText("Bot 5")).toBeInTheDocument();
    expect(screen.queryByText("Bot 0")).not.toBeInTheDocument();
  });
});

describe("every project's agents (no project in the URL)", () => {
  const renderOrgLevel = (element: React.ReactNode) =>
    render(
      <MemoryRouter
        initialEntries={["/org/acme/agents"]}
        future={{ v7_startTransition: true, v7_relativeSplatPath: true }}
      >
        <Routes>
          <Route path="/org/:orgId/agents" element={element} />
          <Route path="*" element={<Destination />} />
        </Routes>
      </MemoryRouter>,
    );

  beforeEach(() => {
    hoisted.orgAgents = {
      data: {
        agents: [
          agent("support-bot", "Support Bot"),
          // Same name in another project: both rows show.
          agent("support-bot", "Billing Support", { projectName: "billing" }),
        ],
      },
      isLoading: false,
      error: null,
    };
    hoisted.projects = {
      data: {
        list: [
          { metadata: { name: "shop" }, spec: { displayName: "Shop" } },
          { metadata: { name: "billing" }, spec: { displayName: "" } },
        ],
      },
    };
  });

  it("lists agents of all projects with a Project column", () => {
    renderOrgLevel(<AgentListing />);

    expect(screen.getByText("Project")).toBeInTheDocument();
    expect(screen.getByText("Support Bot")).toBeInTheDocument();
    expect(screen.getByText("Billing Support")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Shop" })).toBeInTheDocument();
    // A project without a display name shows its handle.
    expect(screen.getByRole("link", { name: "billing" })).toBeInTheDocument();
  });

  it("opens the project's agents from the Project link, not the agent", () => {
    renderOrgLevel(<AgentList />);

    fireEvent.click(screen.getByRole("link", { name: "Shop" }));

    expect(screen.getByText(/^at \/org\/acme\/project\/shop\/agents /)).toBeInTheDocument();
  });

  it("opens an agent in its own project from the row", () => {
    renderOrgLevel(<AgentList />);

    fireEvent.click(screen.getByText("Billing Support"));

    expect(
      screen.getByText(/^at \/org\/acme\/project\/billing\/agents\/support-bot/),
    ).toBeInTheDocument();
  });

  it("filters by project name", () => {
    renderOrgLevel(<AgentList />);

    fireEvent.change(screen.getByPlaceholderText("Search agents"), {
      target: { value: "shop" },
    });

    expect(screen.getByText("Support Bot")).toBeInTheDocument();
    expect(screen.queryByText("Billing Support")).not.toBeInTheDocument();
  });

  it("deletes an agent in its own project", () => {
    renderOrgLevel(<AgentList />);

    const row = screen.getByText("Billing Support").closest("tr") as HTMLElement;
    fireEvent.click(within(row).getByRole("button", { name: "Delete", hidden: true }));
    (hoisted.addConfirmation.mock.calls[0][0] as Confirmation).onConfirm();

    expect(hoisted.deleteAgent).toHaveBeenCalledWith({
      orgName: "acme",
      projName: "billing",
      agentName: "support-bot",
    });
  });

  it("offers no header New agent, since there is no project to create in", () => {
    renderOrgLevel(<AgentListing />);
    expect(screen.queryByRole("button", { name: "New agent" })).not.toBeInTheDocument();
  });

  it("creates the first agent in a project picked from the empty state", () => {
    hoisted.orgAgents = { data: { agents: [] }, isLoading: false, error: null };
    renderOrgLevel(<AgentList showCreateAction />);
    expect(
      screen.getByText("Agents live in a project. Pick one to create the first."),
    ).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "New agent" }));
    fireEvent.click(screen.getByRole("menuitem", { name: "billing" }));
    expect(screen.getByText(/^at \/org\/acme\/project\/billing\/newAgent/)).toBeInTheDocument();
  });

  it("waits for the projects before offering the project picker", () => {
    hoisted.orgAgents = { data: { agents: [] }, isLoading: false, error: null };
    hoisted.projects = { data: undefined, error: null };
    renderOrgLevel(<AgentList showCreateAction />);
    expect(screen.getByRole("button", { name: "New agent" })).toBeDisabled();
  });

  it("offers no New agent in the empty state without agent_create", () => {
    hoisted.access = { agent_create: false, agent_delete: true };
    hoisted.orgAgents = { data: { agents: [] }, isLoading: false, error: null };
    renderOrgLevel(<AgentList />);
    expect(screen.getByText("No agents found")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "New agent" })).not.toBeInTheDocument();
  });

  it("shows the projects error, not an empty state, when projects could not be loaded", () => {
    hoisted.orgAgents = { data: { agents: [] }, isLoading: false, error: null };
    hoisted.projects = { data: undefined, error: new Error("projects unavailable") };
    renderOrgLevel(<AgentList />);
    expect(screen.getByText("projects unavailable")).toBeInTheDocument();
    expect(screen.queryByText("No agents found")).not.toBeInTheDocument();
    expect(screen.queryByText("No projects yet")).not.toBeInTheDocument();
  });

  it("offers to create a project when the org has none", () => {
    hoisted.orgAgents = { data: { agents: [] }, isLoading: false, error: null };
    hoisted.projects = { data: { list: [] } };
    renderOrgLevel(<AgentList />);

    expect(screen.getByText("No projects yet")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Create a project" }));
    expect(screen.getByText(/^at \/org\/acme\/newProject/)).toBeInTheDocument();
  });

  it("offers no Create a project without project write access", () => {
    hoisted.canWriteProject = false;
    hoisted.orgAgents = { data: { agents: [] }, isLoading: false, error: null };
    hoisted.projects = { data: { list: [] } };
    renderOrgLevel(<AgentList />);

    expect(screen.getByText("No projects yet")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Create a project" })).not.toBeInTheDocument();
  });
});
