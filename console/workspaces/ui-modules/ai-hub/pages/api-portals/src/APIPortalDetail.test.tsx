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
import { act, fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { APIPortal } from "@agent-management-platform/types";
import { APIPortalDetail } from "./APIPortalDetail";

const state = vi.hoisted(() => ({
  portal: undefined as APIPortal | undefined,
  isLoading: false,
  error: null as unknown,
  canWrite: true,
  denied: [] as string[],
  removePending: false,
  remove: vi.fn(),
  addConfirmation: vi.fn(),
  eventsProps: [] as unknown[],
}));

vi.mock("@agent-management-platform/api-client", () => ({
  apiPortalErrorMessage: (e: { body?: { code?: string } } | null) =>
    e?.body?.code === "API_PORTAL_EXISTS" ? "An AI Hub with this handle already exists." : undefined,
  useGetAPIPortal: () => ({ data: state.portal, isLoading: state.isLoading, error: state.error }),
  useDeleteAPIPortal: () => ({ mutate: state.remove, isPending: state.removePending }),
}));
vi.mock("@agent-management-platform/feature-management", () => ({
  // canWrite grants every portal action; denied takes single ones away (a custom role).
  useFeatureAccess: (key: string) => state.canWrite && !state.denied.includes(key),
}));
vi.mock("@agent-management-platform/views", () => ({
  PageLayout: ({
    title,
    actions,
    meta,
    children,
  }: {
    title: string;
    actions?: ReactNode;
    meta?: ReactNode;
    children: ReactNode;
  }) => (
    <div>
      <h1>{title}</h1>
      {meta}
      {actions}
      {children}
    </div>
  ),
  PageMetaItem: ({ children }: { children: ReactNode }) => <span>{children}</span>,
  StateNotice: ({ title, description }: { title: string; description: string }) => (
    <div role="status">
      {title}: {description}
    </div>
  ),
}));
vi.mock("@agent-management-platform/shared-component", () => ({
  formatRelativeTime: (at: string) => `at ${at}`,
  getErrorMessage: (err: Error) => err.message,
  useConfirmationDialog: () => ({ addConfirmation: state.addConfirmation }),
}));
vi.mock("./subComponents/PortalEvents", () => ({
  PortalEvents: (props: unknown) => {
    state.eventsProps.push(props);
    return <p>Portal events steps</p>;
  },
}));

const partners = {
  id: "id-1",
  handle: "partners",
  name: "Partners",
  url: "https://p.example.com",
  status: "active",
  createdAt: "2026-12-01",
  description: "Our partners' portal",
} as APIPortal;

function Where() {
  return <p>At {useLocation().pathname}</p>;
}

const renderDetail = () =>
  render(
    <MemoryRouter initialEntries={["/org/acme/ai-hubs/partners"]}>
      <Routes>
        <Route path="/org/:orgId/ai-hubs/:portalHandle" element={<APIPortalDetail />} />
        <Route path="*" element={<Where />} />
      </Routes>
    </MemoryRouter>,
  );

beforeEach(() => {
  vi.resetAllMocks();
  Object.assign(state, {
    portal: partners,
    isLoading: false,
    error: null,
    canWrite: true,
    denied: [],
    removePending: false,
    eventsProps: [],
  });
});

describe("APIPortalDetail", () => {
  it("shows the portal's details and the portal events card", () => {
    renderDetail();
    expect(screen.getByRole("heading", { name: "Partners" })).toBeInTheDocument();
    expect(screen.getByText("Added at 2026-12-01")).toBeInTheDocument();
    expect(screen.getByText("https://p.example.com")).toBeInTheDocument();
    expect(screen.getByText("https://p.example.com/api-portal/default")).toBeInTheDocument();
    expect(screen.queryByText("Portal organization")).not.toBeInTheDocument();
    expect(screen.getByText("Portal events steps")).toBeInTheDocument();
    expect(state.eventsProps[0]).toMatchObject({
      orgId: "acme",
      portalId: "id-1",
      portalHandle: "partners",
      portalName: "Partners",
    });
  });

  it("deletes the portal after confirming, then goes back to the list", () => {
    state.remove.mockImplementation((_p, opts: { onSuccess: () => void }) => opts.onSuccess());
    renderDetail();
    fireEvent.click(screen.getByRole("button", { name: "Delete" }));
    const confirm = state.addConfirmation.mock.calls[0][0];
    expect(confirm.description).toContain('"Partners"');
    expect(confirm.confirmationText).toBe("Partners");
    act(() => confirm.onConfirm());
    expect(state.remove.mock.calls[0][0]).toEqual({ orgName: "acme", portalHandle: "partners" });
    expect(screen.getByText("At /org/acme/ai-hubs")).toBeInTheDocument();
  });

  it("shows a delete in progress", () => {
    state.removePending = true;
    renderDetail();
    expect(screen.getByRole("button", { name: "Deleting…" })).toBeDisabled();
  });

  it("offers edit and delete each by its own permission", () => {
    state.denied = ["api_portal_delete"];
    const editOnly = renderDetail();
    expect(screen.getByRole("link", { name: "Edit" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Delete" })).not.toBeInTheDocument();
    editOnly.unmount();
    state.denied = ["api_portal_update"];
    renderDetail();
    expect(screen.queryByRole("link", { name: "Edit" })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Delete" })).toBeInTheDocument();
  });

  it("offers no edit or delete without write access", () => {
    state.canWrite = false;
    renderDetail();
    expect(screen.queryByRole("link", { name: "Edit" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Delete" })).not.toBeInTheDocument();
  });

  it("shows a placeholder while loading", () => {
    state.portal = undefined;
    state.isLoading = true;
    renderDetail();
    expect(screen.queryByRole("heading", { name: "Partners" })).not.toBeInTheDocument();
  });

  it("says when the portal is gone, and when it couldn't be loaded", () => {
    state.portal = undefined;
    const { unmount } = renderDetail();
    expect(screen.getByRole("status")).toHaveTextContent(
      "AI Hub not found: It may have been removed.",
    );
    unmount();
    state.error = new Error("network down");
    renderDetail();
    expect(screen.getByRole("status")).toHaveTextContent(
      "Couldn't load the AI Hub: network down",
    );
  });
});
