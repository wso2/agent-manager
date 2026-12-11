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

import type { ReactNode } from "react";
import { act, fireEvent, render, screen, within } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { APIPortal } from "@agent-management-platform/types";
import { APIPortalsList } from "./APIPortalsList";

const state = vi.hoisted(() => ({
  portals: [] as APIPortal[],
  isLoading: false,
  error: null as unknown,
  canWrite: true,
  denied: [] as string[],
  remove: vi.fn(),
  addConfirmation: vi.fn(),
  queries: [] as (string | undefined)[],
  pages: [] as { limit?: number; offset?: number }[],
  placeholder: false,
}));

vi.mock("@agent-management-platform/api-client", () => ({
  // Searches and pages as the server does: by name or handle, case-insensitively.
  useListAPIPortals: ({
    query,
    limit = 100,
    offset = 0,
  }: {
    query?: string;
    limit?: number;
    offset?: number;
  }) => {
    state.queries.push(query);
    state.pages.push({ limit, offset });
    const q = query?.toLowerCase() ?? "";
    const matching = state.portals.filter((p) =>
      [p.name, p.handle].some((v) => v.toLowerCase().includes(q)),
    );
    const portals = matching.slice(offset, offset + limit);
    return {
      data: { portals, count: portals.length, total: matching.length },
      isLoading: state.isLoading,
      error: state.error,
      isPlaceholderData: state.placeholder,
    };
  },
  useDeleteAPIPortal: () => ({ mutateAsync: state.remove }),
}));
vi.mock("@agent-management-platform/feature-management", () => ({
  // canWrite grants every portal action; denied takes single ones away (a custom role).
  useFeatureAccess: (key: string) => state.canWrite && !state.denied.includes(key),
}));
vi.mock("@agent-management-platform/views", () => ({
  PageLayout: ({
    title,
    actions,
    children,
  }: {
    title: string;
    actions?: ReactNode;
    children: ReactNode;
  }) => (
    <div>
      <h1>{title}</h1>
      {actions}
      {children}
    </div>
  ),
}));
type EmptyState = { title: string; description: string; action?: ReactNode };
vi.mock("@agent-management-platform/shared-component", () => ({
  formatRelativeTime: (at: string) => `at ${at}`,
  isListEmpty: ({
    isLoading,
    count,
    isFiltered,
  }: {
    isLoading: boolean;
    count: number;
    isFiltered: boolean;
  }) => !isLoading && count === 0 && !isFiltered,
  useConfirmationDialog: () => ({ addConfirmation: state.addConfirmation }),
  // The shell's states, top-down, as the real one shows them.
  ResourceListShell: ({
    children,
    emptyState,
    error,
    isEmpty,
    isLoading,
    isSearchEmpty,
    searchEmptyState,
    toolbar,
  }: {
    children: ReactNode;
    emptyState: EmptyState;
    error?: unknown;
    isEmpty?: boolean;
    isLoading?: boolean;
    isSearchEmpty?: boolean;
    searchEmptyState?: EmptyState;
    toolbar?: ReactNode;
  }) => {
    const shown = (s: EmptyState) => (
      <div>
        <h2>{s.title}</h2>
        <p>{s.description}</p>
        {s.action}
      </div>
    );
    if (error) return <div role="alert">{(error as Error).message}</div>;
    if (isLoading) return <div>Loading portals</div>;
    if (isEmpty) return shown(emptyState);
    return (
      <div>
        {toolbar}
        {isSearchEmpty && searchEmptyState ? shown(searchEmptyState) : children}
      </div>
    );
  },
}));

function deferred() {
  let resolve!: () => void;
  let reject!: (e: Error) => void;
  const promise = new Promise<void>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

const portal = (handle: string, name: string, extra: Partial<APIPortal> = {}) =>
  ({
    id: `id-${handle}`,
    handle,
    name,
    url: `https://${handle}.example.com`,
      status: "active",
    createdAt: "2026-12-01",
    ...extra,
  }) as APIPortal;

function Where() {
  return <p>At {useLocation().pathname}</p>;
}

const renderList = () =>
  render(
    <MemoryRouter initialEntries={["/org/acme/api-portals"]}>
      <Routes>
        <Route path="/org/:orgId/api-portals" element={<APIPortalsList />} />
        <Route path="*" element={<Where />} />
      </Routes>
    </MemoryRouter>,
  );

beforeEach(() => {
  vi.resetAllMocks();
  state.remove.mockResolvedValue(undefined);
  Object.assign(state, {
    portals: [],
    isLoading: false,
    error: null,
    canWrite: true,
    denied: [],
    queries: [],
    pages: [],
    placeholder: false,
  });
});

describe("APIPortalsList", () => {
  it("lists each portal with its URL, and the browser URL when it has one", () => {
    state.portals = [
      portal("partners", "Partners", { publicUrl: "https://portal.example.com/api-portal/acme" }),
      portal("eu", "EU"),
    ];
    renderList();
    expect(screen.getByText("Partners")).toBeInTheDocument();
    expect(screen.getByText("https://partners.example.com")).toBeInTheDocument();
    expect(screen.getByText("Browser: https://portal.example.com/api-portal/acme")).toBeInTheDocument();
    expect(screen.getAllByText("at 2026-12-01")).toHaveLength(2);
  });

  it("asks the server for the search once typing stops, and says so when nothing matches", () => {
    vi.useFakeTimers();
    try {
      state.portals = [portal("partners", "Partners"), portal("eu", "Europe")];
      renderList();
      const search = screen.getByPlaceholderText("Search AI Hubs");
      fireEvent.change(search, { target: { value: " EURO " } });
      expect(state.queries[state.queries.length - 1]).toBeUndefined();
      act(() => vi.advanceTimersByTime(300));
      expect(state.queries[state.queries.length - 1]).toBe("EURO");
      expect(screen.queryByText("Partners")).not.toBeInTheDocument();
      expect(screen.getByText("Europe")).toBeInTheDocument();
      fireEvent.change(search, { target: { value: "nothing" } });
      act(() => vi.advanceTimersByTime(300));
      expect(screen.getByText("No AI Hubs match your search")).toBeInTheDocument();
    } finally {
      vi.useRealTimers();
    }
  });

  it("keeps the previous search's rows from being deleted while the new ones load", () => {
    state.portals = [portal("partners", "Partners")];
    state.placeholder = true;
    renderList();
    expect(screen.getByRole("button", { name: "Delete Partners" })).toBeDisabled();
  });

  it("shows the empty state, with the only add button, when there are no portals", () => {
    renderList();
    expect(screen.getByText("No AI Hubs yet")).toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: "Add AI Hub" })).toHaveLength(1);
  });

  it("shows loading and errors", () => {
    state.isLoading = true;
    const { unmount } = renderList();
    expect(screen.getByText("Loading portals")).toBeInTheDocument();
    unmount();
    state.isLoading = false;
    state.error = new Error("boom");
    renderList();
    expect(screen.getByRole("alert")).toHaveTextContent(
      "Couldn't load AI Hubs. Reload to try again.",
    );
  });

  it("opens a portal's page, and the add page", () => {
    state.portals = [portal("partners", "Partners")];
    const { unmount } = renderList();
    fireEvent.click(screen.getByText("Partners"));
    expect(screen.getByText("At /org/acme/api-portals/partners")).toBeInTheDocument();
    unmount();
    renderList();
    fireEvent.click(screen.getByRole("button", { name: "Add AI Hub" }));
    expect(screen.getByText("At /org/acme/api-portals/create")).toBeInTheDocument();
  });

  it("deletes a portal after confirming, without opening it", () => {
    state.portals = [portal("partners", "Partners")];
    renderList();
    fireEvent.click(screen.getByRole("button", { name: "Delete Partners" }));
    expect(screen.queryByText(/^At /)).not.toBeInTheDocument();
    const confirm = state.addConfirmation.mock.calls[0][0];
    expect(confirm.title).toBe("Delete AI Hub?");
    expect(confirm.description).toContain('"Partners"');
    // It can't be undone: the name must be typed, as for its webhook secret.
    expect(confirm.confirmationText).toBe("Partners");
    act(() => confirm.onConfirm());
    expect(state.remove).toHaveBeenCalledWith({ orgName: "acme", portalHandle: "partners" });
  });

  it("keeps a portal's delete off until it leaves the list, and on again if the deletion fails", async () => {
    state.portals = [portal("partners", "Partners")];
    const deletion = deferred();
    state.remove.mockReturnValueOnce(deletion.promise);
    renderList();
    fireEvent.click(screen.getByRole("button", { name: "Delete Partners" }));
    act(() => state.addConfirmation.mock.calls[0][0].onConfirm());
    expect(screen.getByRole("button", { name: "Delete Partners" })).toBeDisabled();
    await act(async () => deletion.reject(new Error("refused")));
    expect(screen.getByRole("button", { name: "Delete Partners" })).toBeEnabled();
  });

  it("turns each failed delete back on, when two run at once", async () => {
    state.portals = [portal("partners", "Partners"), portal("eu", "Europe")];
    const first = deferred();
    const second = deferred();
    state.remove.mockReturnValueOnce(first.promise).mockReturnValueOnce(second.promise);
    renderList();
    fireEvent.click(screen.getByRole("button", { name: "Delete Partners" }));
    act(() => state.addConfirmation.mock.calls[0][0].onConfirm());
    fireEvent.click(screen.getByRole("button", { name: "Delete Europe" }));
    act(() => state.addConfirmation.mock.calls[1][0].onConfirm());
    await act(async () => {
      first.reject(new Error("refused"));
      second.reject(new Error("refused"));
    });
    expect(screen.getByRole("button", { name: "Delete Partners" })).toBeEnabled();
    expect(screen.getByRole("button", { name: "Delete Europe" })).toBeEnabled();
  });

  it("keeps a running delete off when its row comes back from another search", () => {
    state.portals = [portal("partners", "Partners"), portal("eu", "Europe")];
    state.remove.mockReturnValueOnce(new Promise(() => {}));
    const view = renderList();
    const rerender = () =>
      view.rerender(
        <MemoryRouter initialEntries={["/org/acme/api-portals"]}>
          <Routes>
            <Route path="/org/:orgId/api-portals" element={<APIPortalsList />} />
          </Routes>
        </MemoryRouter>,
      );
    fireEvent.click(screen.getByRole("button", { name: "Delete Partners" }));
    act(() => state.addConfirmation.mock.calls[0][0].onConfirm());
    const all = state.portals;
    state.portals = [portal("eu", "Europe")]; // another page or search without it
    rerender();
    state.portals = all;
    rerender();
    expect(screen.getByRole("button", { name: "Delete Partners" })).toBeDisabled();
  });

  it("keeps a deleted portal's row off until the list drops it, and a portal added again with its handle can be deleted", async () => {
    state.portals = [portal("partners", "Partners")];
    const view = renderList();
    const rerender = () =>
      view.rerender(
        <MemoryRouter initialEntries={["/org/acme/api-portals"]}>
          <Routes>
            <Route path="/org/:orgId/api-portals" element={<APIPortalsList />} />
          </Routes>
        </MemoryRouter>,
      );
    fireEvent.click(screen.getByRole("button", { name: "Delete Partners" }));
    await act(async () => state.addConfirmation.mock.calls[0][0].onConfirm());
    rerender(); // the request succeeded; the reloaded list isn't in yet
    expect(screen.getByRole("button", { name: "Delete Partners" })).toBeDisabled();
    state.portals = [];
    rerender();
    state.portals = [portal("partners", "Partners")];
    rerender();
    expect(screen.getByRole("button", { name: "Delete Partners" })).toBeEnabled();
  });

  it("says the search matched nothing after the last portal is deleted while searching", () => {
    state.portals = [portal("partners", "Partners")];
    const { rerender } = renderList();
    fireEvent.change(screen.getByPlaceholderText("Search AI Hubs"), { target: { value: "part" } });
    state.portals = [];
    rerender(
      <MemoryRouter initialEntries={["/org/acme/api-portals"]}>
        <Routes>
          <Route path="/org/:orgId/api-portals" element={<APIPortalsList />} />
        </Routes>
      </MemoryRouter>,
    );
    expect(screen.getByText("No AI Hubs match your search")).toBeInTheDocument();
  });

  it("opens a portal from a link, so the keyboard can reach it", () => {
    state.portals = [portal("partners", "Partners")];
    renderList();
    expect(screen.getByRole("link", { name: "Partners" })).toHaveAttribute(
      "href",
      "/org/acme/api-portals/partners",
    );
  });

  it("opens each AI Hub in the browser, at its public URL or the default organization", () => {
    state.portals = [
      portal("partners", "Partners", { publicUrl: "https://dev.example.com/api-portal/acme" }),
      portal("eu", "Europe"),
    ];
    state.canWrite = false;
    renderList();
    const open = screen.getByRole("link", { name: "Open Partners" });
    expect(open).toHaveAttribute("href", "https://dev.example.com/api-portal/acme");
    expect(open).toHaveAttribute("target", "_blank");
    expect(screen.getByRole("link", { name: "Open Europe" })).toHaveAttribute(
      "href",
      "https://eu.example.com/api-portal/default",
    );
  });

  it("pages through the AI Hubs from the server", () => {
    state.portals = Array.from({ length: 7 }, (_, i) => portal(`hub-${i}`, `Hub ${i}`));
    renderList();
    expect(state.pages[state.pages.length - 1]).toEqual({ limit: 5, offset: 0 });
    expect(screen.getByText("1–5 of 7")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Next page" }));
    expect(state.pages[state.pages.length - 1]).toEqual({ limit: 5, offset: 5 });
    expect(screen.getByText("Hub 6")).toBeInTheDocument();
  });

  it("offers add and delete each by its own permission", () => {
    state.portals = [portal("partners", "Partners")];
    state.denied = ["api_portal_delete"];
    const addOnly = renderList();
    expect(screen.getByRole("button", { name: "Add AI Hub" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Delete Partners" })).not.toBeInTheDocument();
    addOnly.unmount();
    state.denied = ["api_portal_create"];
    renderList();
    expect(screen.queryByRole("button", { name: "Add AI Hub" })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Delete Partners" })).toBeInTheDocument();
  });

  it("offers no add or delete without write access", () => {
    state.canWrite = false;
    state.portals = [portal("partners", "Partners")];
    renderList();
    const row = screen.getByText("Partners").closest("tr") as HTMLElement;
    expect(within(row).queryByRole("button")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Add AI Hub" })).not.toBeInTheDocument();
  });
});
