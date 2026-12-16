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
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import type {
  AgentRegistryEntry,
  UnmanagedAgentListQuery,
  UnmanagedAgentListResponse,
} from "@agent-management-platform/types";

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
    foundBy: [{ findingId: id, connectionId: "c1", connectionName: "OpenAI prod", present: true }],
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
  /** Every unmanaged agent the server has; the mocked hook pages and filters them. */
  unmanaged: [] as AgentRegistryEntry[],
  /** Each unmanaged list request the page makes: the query, and whether it is enabled. */
  unmanagedRequests: [] as { query: UnmanagedAgentListQuery; enabled: boolean }[],
  /** One response per query, so a rerender gets the same data, as from the query cache. */
  unmanagedResponses: new Map<string, UnmanagedAgentListResponse>(),
  /** The unfiltered count has not loaded (or failed). */
  countUnknown: false,
  /** Replaces the hook's result for a query: a page still loading, say. */
  override: undefined as
    | ((query: UnmanagedAgentListQuery) => Record<string, unknown> | undefined)
    | undefined,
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
  // Like the findings API: search (name), provider and connection filters, then a page.
  useListUnmanagedAgents: (
    _params: unknown,
    query: UnmanagedAgentListQuery,
    options: { enabled?: boolean } = {},
  ) => {
    hoisted.unmanagedRequests.push({ query, enabled: options.enabled ?? true });
    const isCount = query.limit === 1 && !query.search && !query.provider && !query.connectionId;
    if (isCount && hoisted.countUnknown) return { data: undefined, isLoading: true, error: null };
    const overridden = hoisted.override?.(query);
    if (overridden) return overridden;
    const key = JSON.stringify(query);
    if (!hoisted.unmanagedResponses.has(key)) {
      const term = query.search?.toLowerCase() ?? "";
      const matching = hoisted.unmanaged.filter(
        (a) =>
          a.displayName.toLowerCase().includes(term) &&
          (!query.provider || a.discovery?.provider === query.provider) &&
          (!query.connectionId ||
            !!a.discovery?.foundBy.some((s) => s.connectionId === query.connectionId)),
      );
      hoisted.unmanagedResponses.set(key, {
        agents: matching.slice(query.offset, query.offset + query.limit),
        total: matching.length,
      });
    }
    return {
      data: hoisted.unmanagedResponses.get(key),
      isLoading: false,
      isPlaceholderData: false,
      error: null,
    };
  },
  useShadowProviders: (org: string | undefined) => ({
    data: org ? { providers: [{ provider: "openai", displayName: "OpenAI" }] } : undefined,
  }),
  useShadowConnections: (org: string | undefined) => ({
    data: org
      ? {
          connections: [
            { id: "c1", name: "OpenAI prod", provider: "openai" },
            { id: "c2", name: "OpenAI staging", provider: "openai" },
          ],
        }
      : undefined,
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
    // Like the real one: an error, an empty list or a search with no match replaces the list.
    ResourceListShell: ({
      toolbar,
      children,
      error,
      isLoading,
      isEmpty,
      isSearchEmpty,
      emptyState,
      searchEmptyState,
    }: {
      toolbar?: React.ReactNode;
      children: React.ReactNode;
      error?: unknown;
      isLoading?: boolean;
      isEmpty?: boolean;
      isSearchEmpty?: boolean;
      emptyState: { title: string };
      searchEmptyState?: { title: string };
    }) =>
      React.createElement(
        "div",
        null,
        isEmpty ? null : toolbar,
        error
          ? null
          : isLoading
            ? "Loading agents"
            : isEmpty
            ? emptyState.title
            : isSearchEmpty
              ? searchEmptyState?.title
              : children,
      ),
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
  hoisted.unmanagedRequests = [];
  hoisted.unmanagedResponses = new Map();
  hoisted.countUnknown = false;
  hoisted.override = undefined;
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
    expect(lastConfirmation().description).toContain(
      "The scans that found them keep only their names and sources.",
    );
    expect(lastConfirmation().description).toContain("lists an agent again as a new agent");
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

  it("drops a selected agent that the search hides", async () => {
    renderRegistry();
    fireEvent.click(screen.getByRole("checkbox", { name: "Select Support Bot" }));
    fireEvent.click(screen.getByRole("checkbox", { name: "Select Billing Bot" }));
    expect(screen.getByRole("button", { name: "Delete (2)" })).toBeInTheDocument();
    fireEvent.change(screen.getByPlaceholderText("Search by name, source or connector"), {
      target: { value: "Billing" },
    });
    fireEvent.click(await screen.findByRole("button", { name: "Delete (1)" }));
    act(() => lastConfirmation().onConfirm());
    expect(hoisted.deleteSelection).toHaveBeenCalledWith(["f2"], expect.any(Object));
  });

  it("clears the selection when the search matches no agent", async () => {
    renderRegistry();
    fireEvent.click(screen.getByRole("checkbox", { name: "Select Support Bot" }));
    fireEvent.click(screen.getByRole("checkbox", { name: "Select Billing Bot" }));
    const search = screen.getByPlaceholderText("Search by name, source or connector");
    fireEvent.change(search, { target: { value: "no such agent" } });
    // The table is gone, so nothing selected may stay deletable.
    await waitFor(() =>
      expect(screen.queryByRole("button", { name: /^Delete/ })).not.toBeInTheDocument(),
    );
    fireEvent.change(search, { target: { value: "" } });
    expect(await screen.findByRole("checkbox", { name: "Select Support Bot" })).not.toBeChecked();
    expect(screen.queryByRole("button", { name: /^Delete \(/ })).not.toBeInTheDocument();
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

describe("AgentRegistry unmanaged agents paged by the server", () => {
  const many = (n: number) =>
    Array.from({ length: n }, (_, i) => unmanaged(`f${i + 1}`, `Bot ${i + 1}`));
  /** The list requests for the page shown (enabled), not the count's. */
  const pageRequests = () =>
    hoisted.unmanagedRequests.filter((r) => r.enabled && r.query.limit !== 1).map((r) => r.query);
  const lastPageRequest = () => pageRequests()[pageRequests().length - 1];

  beforeEach(() => {
    hoisted.unmanaged = many(25);
  });

  it("fetches only the page shown, and pages by the server's total", () => {
    renderRegistry();
    expect(lastPageRequest()).toEqual({
      search: undefined,
      provider: undefined,
      connectionId: undefined,
      limit: 10,
      offset: 0,
    });
    expect(screen.getAllByRole("checkbox", { name: /^Select Bot/ })).toHaveLength(10);
    expect(screen.getByText("1–10 of 25")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Go to next page" }));
    expect(lastPageRequest()).toMatchObject({ limit: 10, offset: 10 });
    expect(screen.getByText("Bot 11")).toBeInTheDocument();
    expect(screen.queryByText("Bot 1")).not.toBeInTheDocument();
    expect(screen.getByText("11–20 of 25")).toBeInTheDocument();
  });

  it("asks for the tile view's page size, and never gives a view the other's", () => {
    const warn = vi.spyOn(console, "warn");
    const error = vi.spyOn(console, "error");
    renderRegistry();
    fireEvent.click(screen.getByRole("button", { name: "Tile view" }));
    expect(lastPageRequest()).toMatchObject({ limit: 12, offset: 0 });
    expect(screen.getByText("1–12 of 25")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Table view" }));
    expect(lastPageRequest()).toMatchObject({ limit: 10, offset: 0 });
    // MUI warns when a pager is given a page size it does not offer.
    const said = [...warn.mock.calls, ...error.mock.calls].flat().join(" ");
    expect(said).not.toMatch(/out-of-range/);
    // Each view asked only with its own page size.
    const limits = pageRequests().map((q) => q.limit);
    expect(limits.filter((limit, i) => limit !== limits[i - 1])).toEqual([10, 12, 10]);
    warn.mockRestore();
    error.mockRestore();
  });

  it("goes back to the last page when a delete empties the page shown", () => {
    const view = renderRegistry();
    fireEvent.click(screen.getByRole("button", { name: "Go to next page" }));
    fireEvent.click(screen.getByRole("button", { name: "Go to next page" }));
    expect(lastPageRequest()).toMatchObject({ offset: 20 });
    expect(screen.getByText("Bot 21")).toBeInTheDocument();

    // Bot 21 to Bot 25 are deleted: the refreshed third page is empty.
    hoisted.unmanaged = many(20);
    hoisted.unmanagedResponses = new Map();
    view.rerender(view.ui());
    expect(lastPageRequest()).toMatchObject({ offset: 10 });
    expect(screen.getByText("Bot 11")).toBeInTheDocument();
    expect(screen.getByText("11–20 of 20")).toBeInTheDocument();
  });

  it("shows the skeleton only while a page loads, not for a settled empty page", () => {
    // The next page is loading, with the emptied page before it as a placeholder.
    hoisted.override = (query) =>
      query.limit === 10
        ? {
            data: { agents: [], total: 25 },
            isLoading: false,
            isFetching: true,
            isPlaceholderData: true,
            error: null,
          }
        : undefined;
    const view = renderRegistry();
    expect(screen.getByText("Loading agents")).toBeInTheDocument();

    // Settled, but empty though the total says otherwise (it changed between the two reads).
    hoisted.override = (query) =>
      query.limit === 10
        ? {
            data: { agents: [], total: 25 },
            isLoading: false,
            isFetching: false,
            isPlaceholderData: false,
            error: null,
          }
        : undefined;
    view.rerender(view.ui());
    expect(screen.queryByText("Loading agents")).not.toBeInTheDocument();
    expect(screen.getByText("No agents match")).toBeInTheDocument();
  });

  it("drops the selection when the page changes", () => {
    renderRegistry();
    fireEvent.click(screen.getByRole("checkbox", { name: "Select Bot 1" }));
    fireEvent.click(screen.getByRole("checkbox", { name: "Select Bot 2" }));
    expect(screen.getByRole("button", { name: "Delete (2)" })).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Go to next page" }));
    expect(screen.queryByRole("button", { name: /^Delete \(/ })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("checkbox", { name: "Select Bot 11" }));
    fireEvent.click(screen.getByRole("button", { name: "Delete (1)" }));
    act(() => lastConfirmation().onConfirm());
    expect(hoisted.deleteSelection).toHaveBeenCalledWith(["f11"], expect.any(Object));

    fireEvent.click(screen.getByRole("button", { name: "Go to previous page" }));
    expect(screen.getByRole("checkbox", { name: "Select Bot 1" })).not.toBeChecked();
  });

  it("searches on the server once typing stops, from the first page", async () => {
    renderRegistry();
    fireEvent.click(screen.getByRole("button", { name: "Go to next page" }));
    fireEvent.change(screen.getByPlaceholderText("Search by name, source or connector"), {
      target: { value: " Bot 2 " },
    });
    // Not per keystroke: the request waits for the debounce.
    expect(pageRequests().some((q) => q.search)).toBe(false);
    await waitFor(() => expect(lastPageRequest()).toMatchObject({ search: "Bot 2", offset: 0 }));
    // Bot 2 and Bot 20 to Bot 25.
    expect(screen.getByText("Showing 7 of 25 agents")).toBeInTheDocument();
  });

  it("sends the Source and Connector filters, and a changed filter goes back to page one", () => {
    renderRegistry("?management=unmanaged&foundOn=openai&connection=c1");
    expect(lastPageRequest()).toMatchObject({ provider: "openai", connectionId: "c1", offset: 0 });
    fireEvent.click(screen.getByRole("button", { name: "Go to next page" }));
    expect(lastPageRequest()).toMatchObject({ connectionId: "c1", offset: 10 });

    fireEvent.click(screen.getByRole("button", { name: "Remove Connector filter" }));
    expect(lastPageRequest()).toMatchObject({
      provider: "openai",
      connectionId: undefined,
      offset: 0,
    });
  });

  it("names the filters from the platforms and connectors lists, not from the agents", () => {
    // No agent was found by c2, so the agents alone could not name it.
    renderRegistry("?management=unmanaged&connection=c2&foundOn=openai");
    expect(screen.getByTitle("Connector: OpenAI staging")).toBeInTheDocument();
    expect(screen.getByTitle("Source: OpenAI")).toBeInTheDocument();
  });

  it("counts the unfiltered list on both tabs, and fetches no page on the Managed tab", () => {
    renderRegistry("");
    expect(screen.getByText("Unmanaged (25)")).toBeInTheDocument();
    expect(screen.getByText("Managed (1)")).toBeInTheDocument();
    expect(pageRequests()).toEqual([]);
    expect(hoisted.unmanagedRequests[hoisted.unmanagedRequests.length - 1]).toEqual({
      query: { limit: 1, offset: 0 },
      enabled: true,
    });
  });

  it("keeps the unfiltered count with a search", () => {
    renderRegistry("?management=unmanaged&q=Bot%202");
    expect(lastPageRequest()).toMatchObject({ search: "Bot 2" });
    expect(screen.getByText("Unmanaged (25)")).toBeInTheDocument();
    expect(screen.getByText("Showing 7 of 25 agents")).toBeInTheDocument();
  });

  it("shows no count while the count is unknown, not 0", () => {
    hoisted.countUnknown = true;
    renderRegistry();
    expect(screen.getByText("Unmanaged")).toBeInTheDocument();
    expect(screen.queryByText(/Unmanaged \(/)).not.toBeInTheDocument();
    expect(screen.queryByText("No unmanaged agents")).not.toBeInTheDocument();
  });

  it("says there are no unmanaged agents only when the unfiltered list is empty", () => {
    hoisted.unmanaged = [];
    renderRegistry("?management=unmanaged&foundOn=openai");
    expect(screen.getByText("No unmanaged agents")).toBeInTheDocument();
  });

  it("says no agents match when the search finds none", async () => {
    renderRegistry();
    fireEvent.change(screen.getByPlaceholderText("Search by name, source or connector"), {
      target: { value: "no such agent" },
    });
    expect(await screen.findByText("No agents match")).toBeInTheDocument();
  });
});
