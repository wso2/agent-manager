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
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { ThemeProvider, createTheme } from "@wso2/oxygen-ui";
import { beforeEach, describe, expect, it, vi } from "vitest";

vi.setConfig({ testTimeout: 60_000 });

const hoisted = vi.hoisted(() => ({
  access: new Set<string>(),
  names: { agent: {} as Record<string, string> },
}));

vi.mock("@agent-management-platform/feature-management", () => ({
  useFeatureManagement: () => ({
    hasAccess: (feature: string) => hoisted.access.has(feature),
  }),
}));
vi.mock("@agent-management-platform/views", () => ({
  PageLayout: ({
    title,
    description,
    actions,
    children,
  }: {
    title: string;
    description: React.ReactNode;
    actions?: React.ReactNode;
    children: React.ReactNode;
  }) => (
    <section>
      <h1>{title}</h1>
      <p data-testid="description">{description}</p>
      <div data-testid="actions">{actions}</div>
      {children}
    </section>
  ),
}));
vi.mock("../AICostManagement/useEntityNames", () => ({
  useEntityNames: () => hoisted.names,
}));
vi.mock("../panels/EntityCostPanel", () => ({
  EntityCostTiles: (p: {
    orgName: string;
    filter: string;
    stacked?: boolean;
  }) => (
    <div data-testid="tiles">
      {p.orgName} {p.filter} {String(p.stacked)}
    </div>
  ),
  EntityCostChart: (p: {
    orgName: string;
    filter: string;
    groupBy: string;
  }) => (
    <div data-testid="chart">
      {p.orgName} {p.filter} {p.groupBy}
    </div>
  ),
}));
vi.mock("../panels/QuickBudgetDialog", () => ({
  QuickBudgetDialog: (p: {
    onClose: () => void;
    start: unknown;
    kind: string;
    label: string;
    createHref: string;
  }) => (
    <div data-testid="quick">
      {JSON.stringify(p.start)} {p.kind} {p.label} {p.createHref}
      <button onClick={p.onClose}>close quick</button>
    </div>
  ),
}));

import { AgentCost } from "./AgentCost";

const renderPage = () =>
  render(
    <ThemeProvider theme={createTheme()}>
      <MemoryRouter
        initialEntries={[
          "/org/acme/project/payments/agents/checkout/cost-management",
        ]}
      >
        <Routes>
          <Route
            path="/org/:orgId/project/:projectId/agents/:agentId/cost-management/*"
            element={<AgentCost />}
          />
        </Routes>
      </MemoryRouter>
    </ThemeProvider>,
  );

beforeEach(() => {
  hoisted.access = new Set(["budget_create"]);
  hoisted.names = { agent: { "payments/checkout": "Checkout Agent" } };
});

describe("AgentCost", () => {
  it("shows the agent's totals and its cost by model", () => {
    renderPage();
    expect(
      screen.getAllByRole("heading", { name: "Cost" }).length,
    ).toBeGreaterThan(0);
    expect(screen.getByTestId("description")).toHaveTextContent(
      "Monthly LLM cost of agent Checkout Agent.",
    );
    expect(screen.getByTestId("tiles")).toHaveTextContent(
      "acme agent:payments/checkout true",
    );
    expect(screen.getByTestId("chart")).toHaveTextContent(
      "acme agent:payments/checkout model",
    );
  });

  it("links to the project's Dashboard picked to the agent", () => {
    renderPage();
    expect(
      screen.getByRole("link", { name: /View cost details/ }),
    ).toHaveAttribute(
      "href",
      "/org/acme/project/payments/cost-management?groupBy=agent&pick=payments%2Fcheckout",
    );
  });

  // Inside an agent, the layout moves a page's actions up into the agent's header.
  it("puts Add budget in the tab, not among the page header's actions", () => {
    renderPage();
    const add = screen.getByRole("button", { name: "Add budget" });
    expect(screen.getByTestId("actions")).not.toContainElement(add);
  });

  it("holds Add budget and View cost details in one card headed Cost", () => {
    renderPage();
    const card = screen
      .getByRole("button", { name: "Add budget" })
      .closest<HTMLElement>(".MuiCard-root");
    expect(card).not.toBeNull();
    expect(card).toContainElement(
      screen.getByRole("link", { name: /View cost details/ }),
    );
    expect(
      within(card!).getByRole("heading", { name: "Cost" }),
    ).toBeInTheDocument();
  });

  it("adds a budget for the agent with the quick form", () => {
    renderPage();
    fireEvent.click(screen.getByRole("button", { name: "Add budget" }));
    expect(screen.getByTestId("quick")).toHaveTextContent(
      '{"agent":"payments/checkout"} Agent Checkout Agent /org/acme/cost-management/budgets/create',
    );
    fireEvent.click(screen.getByText("close quick"));
    expect(screen.queryByTestId("quick")).toBeNull();
  });

  it("names the agent by its handle until its name is known", () => {
    hoisted.names = { agent: {} };
    renderPage();
    expect(screen.getByTestId("description")).toHaveTextContent(
      "Monthly LLM cost of agent checkout.",
    );
  });

  it("hides Add budget without budget_create", () => {
    hoisted.access = new Set(["cost_read"]);
    renderPage();
    expect(screen.queryByRole("button", { name: "Add budget" })).toBeNull();
    expect(screen.getByTestId("tiles")).toBeInTheDocument();
  });
});
