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
import { fireEvent, render, screen, within } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { APIPortal } from "@agent-management-platform/types";
import { APIPortalsList } from "./APIPortalsList";

const state = vi.hoisted(() => ({
  portals: [] as APIPortal[],
  isLoading: false,
  error: null as unknown,
  canWrite: true,
  remove: vi.fn(),
  addConfirmation: vi.fn(),
}));

vi.mock("@agent-management-platform/api-client", () => ({
  useListAPIPortals: () => ({
    data: { portals: state.portals, count: state.portals.length },
    isLoading: state.isLoading,
    error: state.error,
  }),
  useDeleteAPIPortal: () => ({ mutate: state.remove }),
}));
vi.mock("@agent-management-platform/feature-management", () => ({
  useResourceAccess: () => ({ canRead: true, canWrite: state.canWrite }),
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

const portal = (handle: string, name: string, extra: Partial<APIPortal> = {}) =>
  ({
    id: `id-${handle}`,
    handle,
    name,
    url: `https://${handle}.example.com`,
    orgHandle: "default",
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
  Object.assign(state, { portals: [], isLoading: false, error: null, canWrite: true });
});

describe("APIPortalsList", () => {
  it("lists each portal with its URL, and the browser URL when it has one", () => {
    state.portals = [
      portal("partners", "Partners", { publicUrl: "https://portal.example.com" }),
      portal("eu", "EU"),
    ];
    renderList();
    expect(screen.getByText("Partners")).toBeInTheDocument();
    expect(screen.getByText("https://partners.example.com")).toBeInTheDocument();
    expect(screen.getByText("Browser: https://portal.example.com")).toBeInTheDocument();
    expect(screen.getAllByText("at 2026-12-01")).toHaveLength(2);
  });

  it("filters by name, handle or URL, and says so when nothing matches", () => {
    state.portals = [portal("partners", "Partners"), portal("eu", "Europe")];
    renderList();
    const search = screen.getByPlaceholderText("Search");
    fireEvent.change(search, { target: { value: "EURO" } });
    expect(screen.queryByText("Partners")).not.toBeInTheDocument();
    expect(screen.getByText("Europe")).toBeInTheDocument();
    fireEvent.change(search, { target: { value: "nothing" } });
    expect(screen.getByText("No API Portals match your search")).toBeInTheDocument();
  });

  it("shows the empty state, with the only add button, when there are no portals", () => {
    renderList();
    expect(screen.getByText("No API Portals yet")).toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: "Add API Portal" })).toHaveLength(1);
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
      "Couldn't load API Portals. Reload to try again.",
    );
  });

  it("opens a portal's page, and the add page", () => {
    state.portals = [portal("partners", "Partners")];
    const { unmount } = renderList();
    fireEvent.click(screen.getByText("Partners"));
    expect(screen.getByText("At /org/acme/api-portals/partners")).toBeInTheDocument();
    unmount();
    renderList();
    fireEvent.click(screen.getByRole("button", { name: "Add API Portal" }));
    expect(screen.getByText("At /org/acme/api-portals/create")).toBeInTheDocument();
  });

  it("deletes a portal after confirming, without opening it", () => {
    state.portals = [portal("partners", "Partners")];
    renderList();
    fireEvent.click(screen.getByRole("button", { name: "Delete Partners" }));
    expect(screen.queryByText(/^At /)).not.toBeInTheDocument();
    const confirm = state.addConfirmation.mock.calls[0][0];
    expect(confirm.title).toBe("Delete API Portal?");
    expect(confirm.description).toContain('"Partners"');
    confirm.onConfirm();
    expect(state.remove).toHaveBeenCalledWith({ orgName: "acme", portalHandle: "partners" });
  });

  it("offers no add or delete without write access", () => {
    state.canWrite = false;
    state.portals = [portal("partners", "Partners")];
    renderList();
    const row = screen.getByText("Partners").closest("tr") as HTMLElement;
    expect(within(row).queryByRole("button")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Add API Portal" })).not.toBeInTheDocument();
  });
});
