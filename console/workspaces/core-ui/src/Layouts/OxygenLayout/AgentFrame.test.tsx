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
import type { ReactNode } from "react";

const mocks = vi.hoisted(() => ({
  canWrite: true,
  agent: { data: undefined as unknown, isLoading: false },
  displayName: undefined as string | undefined,
}));

vi.mock("@agent-management-platform/api-client", () => ({
  useGetAgent: () => mocks.agent,
  useUserDisplayName: () => mocks.displayName,
}));
vi.mock("@agent-management-platform/feature-management", () => ({
  useResourceAccess: () => ({ canWrite: mocks.canWrite }),
}));
vi.mock("@agent-management-platform/shared-component", () => ({
  AgentTypeChips: () => <span>External</span>,
}));

import { AgentFrameHeader, AgentTabsContext } from "./AgentFrame";
import type { AgentTab } from "./navigationItems";

const tab = (key: string, label: string, href: string, isActive = false): AgentTab => ({
  key,
  label,
  href,
  isActive,
  icon: null,
});

const BASE = "/org/acme/project/shop/agents/bot";
const TABS = [
  tab("overview", "Overview", BASE, true),
  tab("configure", "Configure", `${BASE}/configure`),
  tab("credentials", "Credentials", `${BASE}/environment/dev/security`),
];

const Where = () => {
  const location = useLocation();
  return <div>{`at ${location.pathname}`}</div>;
};

const renderHeader = ({
  tabs = TABS,
  state,
  actions,
}: { tabs?: AgentTab[]; state?: unknown; actions?: ReactNode } = {}) =>
  render(
    <MemoryRouter
      initialEntries={[{ pathname: BASE, state }]}
      future={{ v7_startTransition: true, v7_relativeSplatPath: true }}
    >
      <AgentTabsContext.Provider value={tabs}>
        <Routes>
          <Route
            path="/org/:orgId/project/:projectId/agents/:agentId"
            element={<AgentFrameHeader actions={actions} />}
          />
          <Route path="*" element={<Where />} />
        </Routes>
      </AgentTabsContext.Provider>
    </MemoryRouter>,
  );

beforeEach(() => {
  mocks.canWrite = true;
  mocks.displayName = undefined;
  mocks.agent = {
    isLoading: false,
    data: {
      name: "bot",
      displayName: "Support Bot",
      description: "Answers support tickets",
      createdAt: "2026-01-01T00:00:00Z",
      createdBy: { id: "u-1", display: "jdoe" },
      provisioning: { type: "external" },
      labels: { a: "1", b: "2", c: "3", d: "4", e: "5" },
    },
  };
});

describe("AgentFrameHeader", { timeout: 30000 }, () => {
  it("shows the agent's name, type, description and creator", () => {
    renderHeader();
    expect(screen.getByRole("heading", { name: "Support Bot" })).toBeInTheDocument();
    expect(screen.getByText("External")).toBeInTheDocument();
    expect(screen.getByText("Answers support tickets")).toBeInTheDocument();
    expect(screen.getByText("jdoe")).toBeInTheDocument();
  });

  it("shows a Markdown description as one line of plain text", () => {
    mocks.agent.data.description = "## Support bot\n\nAnswers **support** tickets.";
    renderHeader();
    expect(screen.getByText("Support bot Answers support tickets.")).toBeInTheDocument();
  });

  it("prefers the creator's resolved profile name", () => {
    mocks.displayName = "Jane Doe";
    renderHeader();
    expect(screen.getByText("Jane Doe")).toBeInTheDocument();
    expect(screen.queryByText("jdoe")).not.toBeInTheDocument();
  });

  it("shows three labels and a +N chip for the rest", () => {
    renderHeader();
    expect(screen.getByText("a: 1")).toBeInTheDocument();
    expect(screen.getByText("c: 3")).toBeInTheDocument();
    expect(screen.queryByText("d: 4")).not.toBeInTheDocument();
    expect(screen.getByText("+2")).toBeInTheDocument();
  });

  it("lists every label in the +N tooltip", async () => {
    renderHeader();
    fireEvent.mouseOver(screen.getByText("+2"));
    const tooltip = await screen.findByRole("tooltip");
    expect(within(tooltip).getByText("a: 1")).toBeInTheDocument();
    expect(within(tooltip).getByText("e: 5")).toBeInTheDocument();
  });

  it("shows no +N chip for three labels or fewer", () => {
    (mocks.agent.data as { labels: object }).labels = { a: "1", b: "2" };
    renderHeader();
    expect(screen.queryByText(/^\+/)).not.toBeInTheDocument();
  });

  it("draws a divider only between the meta items that exist", () => {
    (mocks.agent.data as { createdBy?: unknown }).createdBy = undefined;
    renderHeader();
    // Tags and created-at: one divider between them, none dangling after.
    expect(document.querySelectorAll(".MuiDivider-root")).toHaveLength(1);
  });

  it("breadcrumbs Agents / name, without the active tab", () => {
    renderHeader();
    const crumbs = screen.getByRole("navigation", { name: "Breadcrumb" });
    expect(within(crumbs).getByRole("link", { name: "Agents" })).toHaveAttribute(
      "href",
      "/org/acme/project/shop/agents",
    );
    expect(within(crumbs).getByText("Support Bot")).toBeInTheDocument();
    expect(within(crumbs).queryByText("Overview")).not.toBeInTheDocument();
  });

  it("starts the breadcrumb at Overview when the agent was opened from the project overview", () => {
    renderHeader({ state: { from: "/org/acme/project/shop" } });
    const crumbs = screen.getByRole("navigation", { name: "Breadcrumb" });
    expect(within(crumbs).getByRole("link", { name: "Overview" })).toHaveAttribute(
      "href",
      "/org/acme/project/shop",
    );
  });

  it.each(["/org/acme/agents", "/org/acme/agents/"])(
    "leads the Agents crumb back to every project's agents when opened from %s",
    (from) => {
      renderHeader({ state: { from } });
      const crumbs = screen.getByRole("navigation", { name: "Breadcrumb" });
      expect(within(crumbs).getByRole("link", { name: "Agents" })).toHaveAttribute(
        "href",
        "/org/acme/agents",
      );
    },
  );

  it("shows a tab per agent page and links to each", () => {
    renderHeader();
    const tabs = screen.getByRole("tablist", { name: "Agent pages" });
    expect(within(tabs).getByRole("tab", { name: "Overview" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    expect(within(tabs).getByRole("tab", { name: "Configure" })).toHaveAttribute(
      "href",
      `${BASE}/configure`,
    );
    expect(within(tabs).getByRole("tab", { name: "Credentials" })).toBeInTheDocument();
  });

  it("hides the tab bar when there is only one page", () => {
    renderHeader({ tabs: [TABS[0]] });
    expect(screen.queryByRole("tablist")).not.toBeInTheDocument();
  });

  it("opens the edit page from Edit agent", () => {
    renderHeader();
    fireEvent.click(screen.getByRole("button", { name: "Edit agent" }));
    expect(screen.getByText(`at ${BASE}/edit`)).toBeInTheDocument();
  });

  it("offers no Edit agent without write access", () => {
    mocks.canWrite = false;
    renderHeader();
    expect(screen.queryByRole("button", { name: "Edit agent" })).not.toBeInTheDocument();
  });

  it("shows the page's own actions beside Edit agent", () => {
    renderHeader({ actions: <button type="button">Environment</button> });
    expect(screen.getByRole("button", { name: "Environment" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Edit agent" })).toBeInTheDocument();
  });

  it("shows skeletons instead of the name while the agent loads", () => {
    mocks.agent = { data: undefined, isLoading: true };
    renderHeader();
    expect(screen.queryByRole("heading")).not.toBeInTheDocument();
  });
});
