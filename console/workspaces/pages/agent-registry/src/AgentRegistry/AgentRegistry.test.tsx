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

import { beforeEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, render, screen, within } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import type { AgentRegistryEntry } from "@agent-management-platform/types";

const unmanaged = (id: string, name: string): AgentRegistryEntry => ({
  name: id,
  displayName: name,
  management: "unmanaged",
  discovery: {
    findingId: id,
    provider: "openai",
    providerDisplayName: "OpenAI",
    scope: "proj_1",
    ownerHint: {},
    firstSeenAt: "2026-11-01T00:00:00Z",
    lastSeenAt: "2026-11-10T00:00:00Z",
    present: true,
    onboarded: false,
    connectionName: "OpenAI prod",
    kind: "platform_agent",
    externalId: `agent_${id}`,
    state: "active",
    foundBy: [],
  },
  projectName: "",
  projectDisplayName: "",
  hosting: "external",
  interface: null,
  createdBy: null,
  labels: {},
  environments: [],
  createdAt: "2026-11-01T00:00:00Z",
});

const managed = (name: string): AgentRegistryEntry => ({
  name,
  displayName: name,
  management: "managed",
  projectName: "default",
  projectDisplayName: "Default",
  hosting: "platform",
  interface: "chat-api",
  createdBy: null,
  labels: {},
  environments: [],
  createdAt: "2026-11-01T00:00:00Z",
});

const hoisted = vi.hoisted(() => ({
  managed: [] as AgentRegistryEntry[],
  unmanaged: [] as AgentRegistryEntry[],
  canManage: true,
  deleteOne: vi.fn(),
  deleteSelection: vi.fn(),
  selectionPending: false,
  selectionVariables: undefined as readonly string[] | undefined,
  addConfirmation: vi.fn(),
}));

vi.mock("@agent-management-platform/api-client", () => ({
  useListAgentRegistry: () => ({
    data: { agents: hoisted.managed },
    isLoading: false,
    error: null,
  }),
  useListUnmanagedAgents: () => ({
    data: { agents: hoisted.unmanaged },
    isLoading: false,
    error: null,
  }),
  useDeleteUnmanagedAgent: () => ({ mutate: hoisted.deleteOne, isPending: false }),
  useDeleteShadowFindingSelection: () => ({
    mutate: hoisted.deleteSelection,
    isPending: hoisted.selectionPending,
    variables: hoisted.selectionVariables,
  }),
}));

vi.mock("@agent-management-platform/shadow-agent-discovery", () => ({
  useShadowAccess: () => ({
    resolved: true,
    canRead: true,
    canManage: hoisted.canManage,
  }),
  ProviderLogo: () => null,
}));

vi.mock("@agent-management-platform/shared-component", async () => {
  const React = await import("react");
  return {
    // Like the real one: an error or a search with no match replaces the list.
    ResourceListShell: ({
      toolbar,
      children,
      error,
      isSearchEmpty,
    }: {
      toolbar?: React.ReactNode;
      children: React.ReactNode;
      error?: unknown;
      isSearchEmpty?: boolean;
    }) => React.createElement("div", null, toolbar, error || isSearchEmpty ? null : children),
    formatRelativeTime: (value: string) => `rel(${value})`,
    useConfirmationDialog: () => ({ addConfirmation: hoisted.addConfirmation }),
  };
});

import { AgentRegistry } from "./AgentRegistry";

function ShowLocation() {
  const l = useLocation();
  return <div data-testid="location">{`${l.pathname}${l.search}`}</div>;
}

const renderRegistry = (search = "?management=unmanaged") => {
  // A new element each time, so a rerender renders again with the current mocks.
  const ui = () => (
    <MemoryRouter
      initialEntries={[`/organizations/acme/agent-registry${search}`]}
      future={{ v7_startTransition: true, v7_relativeSplatPath: true }}
    >
      <Routes>
        <Route path="/organizations/:orgId/agent-registry" element={<AgentRegistry />} />
        <Route path="*" element={null} />
      </Routes>
      <ShowLocation />
    </MemoryRouter>
  );
  return { ...render(ui()), ui };
};

const lastConfirmation = () => hoisted.addConfirmation.mock.lastCall?.[0];

beforeEach(() => {
  vi.clearAllMocks();
  hoisted.managed = [managed("orders")];
  hoisted.unmanaged = [unmanaged("f1", "Support Bot"), unmanaged("f2", "Billing Bot")];
  hoisted.canManage = true;
  hoisted.selectionPending = false;
  hoisted.selectionVariables = undefined;
});

describe("AgentRegistry deleting unmanaged agents", () => {
  it("deletes one row's agent after confirming, without opening the row", () => {
    renderRegistry();
    fireEvent.click(screen.getByRole("button", { name: "Delete Support Bot" }));
    expect(screen.getByTestId("location")).toHaveTextContent(
      "/organizations/acme/agent-registry?management=unmanaged",
    );
    expect(hoisted.deleteOne).not.toHaveBeenCalled();
    expect(lastConfirmation()).toMatchObject({
      title: "Delete Support Bot?",
      confirmButtonText: "Delete",
      confirmButtonColor: "error",
    });
    expect(lastConfirmation().description).toContain(
      "Nothing changes on the platform or repository",
    );
    act(() => lastConfirmation().onConfirm());
    expect(hoisted.deleteOne).toHaveBeenCalledWith("f1");
  });

  it("deletes the selected agents with Delete (n), then clears the selection", () => {
    hoisted.unmanaged = [
      unmanaged("f1", "Support Bot"),
      unmanaged("f2", "Billing Bot"),
      unmanaged("f3", "Triage Bot"),
    ];
    renderRegistry();
    expect(screen.queryByRole("button", { name: /^Delete \(/ })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("checkbox", { name: "Select Support Bot" }));
    // Ticking a row selects it; it does not open the agent's page.
    expect(screen.getByTestId("location")).toHaveTextContent("?management=unmanaged");
    fireEvent.click(screen.getByRole("checkbox", { name: "Select Triage Bot" }));
    fireEvent.click(screen.getByRole("button", { name: "Delete (2)" }));

    expect(lastConfirmation()).toMatchObject({
      title: "Delete 2 unmanaged agents?",
      confirmButtonColor: "error",
    });
    expect(lastConfirmation().description).toContain(
      "The agents and their evidence are deleted from Agent Manager.",
    );
    act(() => lastConfirmation().onConfirm());
    expect(hoisted.deleteSelection).toHaveBeenCalledWith(["f1", "f3"], expect.any(Object));

    act(() => hoisted.deleteSelection.mock.lastCall?.[1].onSettled());
    expect(screen.queryByRole("button", { name: /^Delete \(/ })).not.toBeInTheDocument();
    expect(screen.getByRole("checkbox", { name: "Select Support Bot" })).not.toBeChecked();
  });

  it("locks the selection and the row deletes while the selected agents are deleted", () => {
    const view = renderRegistry();
    fireEvent.click(screen.getByRole("checkbox", { name: "Select Support Bot" }));
    fireEvent.click(screen.getByRole("checkbox", { name: "Select Billing Bot" }));
    fireEvent.click(screen.getByRole("button", { name: "Delete (2)" }));
    act(() => lastConfirmation().onConfirm());

    hoisted.selectionPending = true;
    hoisted.selectionVariables = ["f1", "f2"];
    view.rerender(view.ui());
    expect(screen.getByRole("button", { name: "Deleting 2…" })).toBeDisabled();
    expect(screen.getByRole("checkbox", { name: "Select all agents on this page" })).toBeDisabled();
    expect(screen.getByRole("checkbox", { name: "Select Support Bot" })).toBeDisabled();
    expect(screen.getByRole("checkbox", { name: "Select Billing Bot" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Delete Support Bot" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Delete Billing Bot" })).toBeDisabled();

    hoisted.selectionPending = false;
    act(() => hoisted.deleteSelection.mock.lastCall?.[1].onSettled());
    view.rerender(view.ui());
    expect(screen.queryByRole("button", { name: /^Delet(e \(|ing)/ })).not.toBeInTheDocument();
    expect(screen.getByRole("checkbox", { name: "Select Support Bot" })).toBeEnabled();
    expect(screen.getByRole("checkbox", { name: "Select Support Bot" })).not.toBeChecked();
    expect(screen.getByRole("button", { name: "Delete Support Bot" })).toBeEnabled();
  });

  it("selects every row on the page from the header, and clears it again", () => {
    renderRegistry();
    const all = screen.getByRole("checkbox", { name: "Select all agents on this page" });
    fireEvent.click(all);
    expect(screen.getByRole("checkbox", { name: "Select Support Bot" })).toBeChecked();
    expect(screen.getByRole("checkbox", { name: "Select Billing Bot" })).toBeChecked();
    expect(screen.getByRole("button", { name: "Delete (2)" })).toBeInTheDocument();
    fireEvent.click(all);
    expect(screen.queryByRole("button", { name: /^Delete \(/ })).not.toBeInTheDocument();
  });

  it("drops a selected agent that the search hides", () => {
    renderRegistry();
    fireEvent.click(screen.getByRole("checkbox", { name: "Select Support Bot" }));
    fireEvent.click(screen.getByRole("checkbox", { name: "Select Billing Bot" }));
    expect(screen.getByRole("button", { name: "Delete (2)" })).toBeInTheDocument();
    fireEvent.change(screen.getByPlaceholderText("Search by name, source or connector"), {
      target: { value: "Billing" },
    });
    expect(screen.getByRole("button", { name: "Delete (1)" })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Delete (1)" }));
    act(() => lastConfirmation().onConfirm());
    expect(hoisted.deleteSelection).toHaveBeenCalledWith(["f2"], expect.any(Object));
  });

  it("clears the selection when the search matches no agent", () => {
    renderRegistry();
    fireEvent.click(screen.getByRole("checkbox", { name: "Select Support Bot" }));
    fireEvent.click(screen.getByRole("checkbox", { name: "Select Billing Bot" }));
    const search = screen.getByPlaceholderText("Search by name, source or connector");
    fireEvent.change(search, { target: { value: "no such agent" } });
    // The table is gone, so nothing selected may stay deletable.
    expect(screen.queryByRole("button", { name: /^Delete/ })).not.toBeInTheDocument();
    fireEvent.change(search, { target: { value: "" } });
    expect(screen.queryByRole("button", { name: /^Delete \(/ })).not.toBeInTheDocument();
    expect(screen.getByRole("checkbox", { name: "Select Support Bot" })).not.toBeChecked();
  });

  it("clears the selection on the tile view and has no selection there", () => {
    renderRegistry();
    fireEvent.click(screen.getByRole("checkbox", { name: "Select Support Bot" }));
    fireEvent.click(screen.getByRole("button", { name: "Tile view" }));
    expect(screen.queryByRole("checkbox")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /^Delete/ })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Table view" }));
    expect(screen.getByRole("checkbox", { name: "Select Support Bot" })).not.toBeChecked();
  });

  it("has no checkboxes or delete buttons on managed rows", () => {
    renderRegistry("");
    const row = screen.getByText("orders").closest("tr") as HTMLElement;
    expect(within(row).queryByRole("checkbox")).not.toBeInTheDocument();
    expect(screen.queryByRole("checkbox")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /^Delete/ })).not.toBeInTheDocument();
  });

  it("shows N/A for when an external agent was last deployed, on rows and tiles", () => {
    hoisted.managed = [
      managed("orders"),
      {
        ...managed("partner-bot"),
        hosting: "external",
        // Agent Manager never deploys an external agent, whatever an environment reports.
        environments: [
          {
            name: "development",
            displayName: "Development",
            deploymentStatus: "active",
            lastDeployedAt: "2026-11-02T00:00:00Z",
            isProduction: false,
            llmProviders: [],
            mcpServers: [],
          },
        ],
      },
    ];
    renderRegistry("");
    const externalRow = screen.getByText("partner-bot").closest("tr") as HTMLElement;
    expect(within(externalRow).getByText("N/A")).toBeInTheDocument();
    expect(within(externalRow).queryByText("rel(2026-11-02T00:00:00Z)")).not.toBeInTheDocument();
    const platformRow = screen.getByText("orders").closest("tr") as HTMLElement;
    expect(within(platformRow).getByText("Never")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Tile view" }));
    expect(screen.getByText("N/A")).toBeInTheDocument();
    expect(screen.getByText("never")).toBeInTheDocument();
    expect(screen.queryByText("rel(2026-11-02T00:00:00Z)")).not.toBeInTheDocument();
  });

  it("has no checkboxes or delete buttons without permission to manage", () => {
    hoisted.canManage = false;
    renderRegistry();
    expect(screen.getByText("Support Bot")).toBeInTheDocument();
    expect(screen.queryByRole("checkbox")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /^Delete/ })).not.toBeInTheDocument();
  });
});

describe("AgentRegistry managed agents' time", () => {
  beforeEach(() => {
    hoisted.managed = [
      managed("orders"),
      { ...managed("billing"), hosting: "external", interface: null },
    ];
  });

  const rowOf = (name: string) => screen.getByText(name).closest("tr") as HTMLElement;

  it("shows N/A for an external agent, and keeps Last deployed for others", () => {
    renderRegistry("");
    expect(screen.getByRole("columnheader", { name: "Last deployed" })).toBeInTheDocument();
    expect(within(rowOf("orders")).getByText("Never")).toBeInTheDocument();
    expect(within(rowOf("billing")).getByText("N/A")).toBeInTheDocument();
    expect(within(rowOf("billing")).queryByText(/Managed since/)).not.toBeInTheDocument();
  });

  it("labels the tiles the same way", () => {
    renderRegistry("");
    fireEvent.click(screen.getByRole("button", { name: "Tile view" }));
    const tileOf = (name: string) =>
      screen.getByText(name).closest(".MuiCard-root") as HTMLElement;
    expect(tileOf("orders")).toHaveTextContent(/Last deployed\s*never/);
    expect(tileOf("billing")).toHaveTextContent(/Last deployed\s*N\/A/);
    expect(tileOf("billing")).not.toHaveTextContent("Managed since");
  });
});

describe("AgentRegistry unmanaged agents' time", () => {
  it("labels when a discovered agent was last scanned, on rows and tiles", () => {
    hoisted.unmanaged = [unmanaged("f1", "Support Bot")];
    renderRegistry();
    expect(screen.getByRole("columnheader", { name: "Last scanned" })).toBeInTheDocument();
    expect(screen.queryByText("Last seen")).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Tile view" }));
    const tile = screen.getByText("Support Bot").closest(".MuiCard-root") as HTMLElement;
    expect(tile).toHaveTextContent(/Last scanned\s*rel\(2026-11-10T00:00:00Z\)/);
    expect(tile).not.toHaveTextContent("Last seen");
  });
});
