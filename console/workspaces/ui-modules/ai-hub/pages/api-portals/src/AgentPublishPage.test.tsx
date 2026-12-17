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

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation, useNavigate } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";

const state = vi.hoisted(() => ({
  denied: new Set<string>(),
  agent: {} as Record<string, unknown> | undefined,
  agentNow: {} as Record<string, unknown>,
  portals: [] as Record<string, unknown>[],
  gateway: true as boolean | undefined,
  // Overrides for the agent and listings queries: loading, failed, and the refetch spy.
  agentQuery: {} as Record<string, unknown>,
  listingsQuery: {} as Record<string, unknown>,
  refetchListings: vi.fn(),
}));

vi.mock("@agent-management-platform/views", async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  useIsUIModuleInstalled: () => state.gateway,
}));

vi.mock("@agent-management-platform/feature-management", () => ({
  useFeatureAccess: (key: string) => !state.denied.has(key),
}));

vi.mock("@agent-management-platform/api-client", () => {
  const loaded = (data: unknown) => ({
    data,
    isSuccess: true,
    isLoading: false,
    isError: false,
    error: null,
    refetch: vi.fn(),
  });
  return {
    useTrack: () => ({ track: vi.fn() }),
    useGetAgent: () => ({ ...loaded(state.agent), ...state.agentQuery }),
    useListAgentPublications: () => ({
      ...loaded(state.agentNow),
      refetch: state.refetchListings,
      ...state.listingsQuery,
    }),
    useListAPIPortals: () =>
      loaded({ portals: state.portals, count: state.portals.length }),
  };
});

import { AgentPublishPage } from "./AgentPublishPage";

const Where = () => <div data-testid="where">{useLocation().pathname}</div>;
const renderPage = () =>
  render(
    <QueryClientProvider client={new QueryClient()}>
      <MemoryRouter initialEntries={["/org/acme/project/finance/agents/triage/environment/default/publish"]}>
        <Routes>
          <Route
            path="/org/:orgId/project/:projectId/agents/:agentId/environment/:envId/publish"
            element={<AgentPublishPage />}
          />
          <Route path="*" element={<Where />} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );

const partners = { handle: "partners", name: "Partners", status: "active", description: "" };
const draft = {
  portalHandle: "partners",
  portalName: "Partners",
  state: "DRAFT",
  hasDraft: true,
  displayName: "Triage",
  version: "v1",
};

beforeEach(() => {
  state.denied = new Set();
  state.agent = { name: "triage", provisioning: { type: "external" } };
  state.agentNow = { count: 0, list: [], cardStatus: "READY", agentCard: { name: "Triage" } };
  state.portals = [partners];
  state.gateway = true;
  state.agentQuery = {};
  state.listingsQuery = {};
  state.refetchListings = vi.fn();
});

describe("AgentPublishPage", () => {
  it("lists the AI Hubs and opens an agent's listing on one", () => {
    renderPage();
    fireEvent.click(screen.getByRole("button", { name: "Configure & publish on Partners" }));
    expect(screen.getByTestId("where")).toHaveTextContent(
      "/org/acme/project/finance/agents/triage/environment/default/publish/partners",
    );
  });

  it("says why it can't publish while the card isn't fetched, and keeps listings reachable", () => {
    const other = { handle: "other", name: "Other", status: "active", description: "" };
    state.portals = [partners, other];
    state.agentNow = { count: 1, list: [draft], cardStatus: "NOT_READY" };
    renderPage();
    expect(screen.getByText("The Agent Card hasn't been fetched yet")).toBeInTheDocument();
    // The label follows the permissions; only a hub without a listing waits for the card.
    expect(screen.getByRole("button", { name: "Configure & publish on Partners" })).toBeEnabled();
    expect(screen.getByRole("button", { name: "Configure & publish on Other" })).toBeDisabled();
    expect(screen.queryByRole("button", { name: /View listing/ })).not.toBeInTheDocument();
  });

  it("gates new listings the same way when fetching the card failed for good", () => {
    const other = { handle: "other", name: "Other", status: "active", description: "" };
    state.portals = [partners, other];
    state.agentNow = { count: 1, list: [draft], cardStatus: "FAILED" };
    renderPage();
    expect(screen.getByText("The Agent Card couldn't be fetched")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Configure & publish on Partners" })).toBeEnabled();
    expect(screen.getByRole("button", { name: "Configure & publish on Other" })).toBeDisabled();
  });

  it("starts listings on any hub once the card is ready", () => {
    const other = { handle: "other", name: "Other", status: "active", description: "" };
    state.portals = [partners, other];
    renderPage();
    expect(screen.getByRole("button", { name: "Configure & publish on Partners" })).toBeEnabled();
    expect(screen.getByRole("button", { name: "Configure & publish on Other" })).toBeEnabled();
  });

  it("says the AI Gateway is off instead of reading the card status", () => {
    state.gateway = false;
    renderPage();
    expect(screen.getAllByText(/AI Gateway/).length).toBeGreaterThan(0);
    expect(screen.queryByRole("button", { name: /Configure & publish/ })).not.toBeInTheDocument();
  });

  it("asks for a card URL instead of the hubs when nothing can be read and nothing is listed", () => {
    state.agentNow = { count: 0, list: [], cardStatus: "NOT_EXPOSED" };
    renderPage();
    expect(screen.getByText("Register the agent's card URL first")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Go to A2A settings" })).toHaveAttribute(
      "href",
      "/org/acme/project/finance/agents/triage/configure?tab=a2a&env=default",
    );
  });

  it("explains that only external agents are published", () => {
    state.agent = { name: "triage", provisioning: { type: "internal" } };
    renderPage();
    expect(screen.getByText("Only external A2A agents can be published")).toBeInTheDocument();
  });

  it("is read only without the agent publish or draft permissions", () => {
    state.denied = new Set(["api_portal_draft_update", "api_portal_agent_publish"]);
    state.agentNow = { count: 1, list: [draft], cardStatus: "READY" };
    renderPage();
    expect(screen.queryByRole("button", { name: /Configure & publish/ })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "View listing on Partners" })).toBeEnabled();
  });

  it("shows a labelled spinner while the agent loads", () => {
    state.agentQuery = { data: undefined, isLoading: true, isSuccess: false };
    renderPage();
    expect(screen.getByRole("progressbar", { name: "Loading the agent's listings" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Configure & publish/ })).not.toBeInTheDocument();
  });

  it("says why when the agent can't be read", () => {
    state.agentQuery = {
      data: undefined,
      isError: true,
      isSuccess: false,
      error: new Error("Agent service is down."),
    };
    renderPage();
    expect(screen.getByText("Couldn't load the agent")).toBeInTheDocument();
    expect(screen.getByText(/Agent service is down\. Wait a few minutes/)).toBeInTheDocument();
  });

  it("shows a failed refetch's error and Try again, not the stale no-card notice", () => {
    // The last good answer had no card and no listings; the refetch after it failed.
    state.agentNow = { count: 0, list: [], cardStatus: "NOT_EXPOSED" };
    state.listingsQuery = { isError: true, error: new Error("The listings couldn't be read.") };
    renderPage();
    expect(screen.queryByText("Register the agent's card URL first")).not.toBeInTheDocument();
    expect(screen.getByText(/The listings couldn't be read\./)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /Try again/ }));
    expect(state.refetchListings).toHaveBeenCalled();
  });

  it.each([
    [403, "You don't have access to this agent."],
    [404, "This agent no longer exists."],
  ])("says plainly why the agent can't be read on a %s, without asking to wait", (status, text) => {
    state.agentQuery = {
      data: undefined,
      isError: true,
      isSuccess: false,
      error: Object.assign(new Error(`HTTP error! status: ${status}`), { status }),
    };
    renderPage();
    expect(screen.getByText("Couldn't load the agent")).toBeInTheDocument();
    expect(screen.getByText(text)).toBeInTheDocument();
    expect(screen.queryByText(/Wait a few minutes/)).not.toBeInTheDocument();
  });

  it("starts afresh for an agent of the same name in another project", () => {
    const Go = () => {
      const navigate = useNavigate();
      return (
        <button
          type="button"
          onClick={() => navigate("/org/acme/project/hr/agents/triage/environment/default/publish")}
        >
          Other project
        </button>
      );
    };
    render(
      <QueryClientProvider client={new QueryClient()}>
        <MemoryRouter initialEntries={["/org/acme/project/finance/agents/triage/environment/default/publish"]}>
          <Go />
          <Routes>
            <Route
              path="/org/:orgId/project/:projectId/agents/:agentId/environment/:envId/publish"
              element={<AgentPublishPage />}
            />
          </Routes>
        </MemoryRouter>
      </QueryClientProvider>,
    );
    const search = () => screen.getByPlaceholderText("Search AI Hubs");
    fireEvent.change(search(), { target: { value: "partners" } });
    expect(search()).toHaveValue("partners");
    fireEvent.click(screen.getByRole("button", { name: "Other project" }));
    // The search typed for the finance agent doesn't carry over to the hr agent.
    expect(search()).toHaveValue("");
  });
});
