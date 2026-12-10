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

import React from "react";
import { fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation, useNavigate } from "react-router-dom";
import { ThemeProvider, createTheme } from "@wso2/oxygen-ui";
import { beforeEach, describe, expect, it, vi } from "vitest";

vi.setConfig({ testTimeout: 60_000 });

const hoisted = vi.hoisted(() => ({
  access: new Set<string>(),
  names: {
    project: { payments: "Payments" } as Record<string, string>,
    agent: { "payments/checkout": "Checkout Agent" } as Record<string, string>,
  },
  returnTo: vi.fn(),
  /** Where useReturnTo says the visitor came from; unset: the fallback. */
  back: undefined as string | undefined,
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
  NoDataFound: ({
    message,
    subtitle,
    action,
  }: {
    message: string;
    subtitle?: string;
    action?: React.ReactNode;
  }) => (
    <div data-testid="no-data">
      <h2>{message}</h2>
      <p>{subtitle}</p>
      {action}
    </div>
  ),
  returnToState: () => ({ returnTo: "/came-from" }),
  useReturnTo: (fallback: string) => {
    hoisted.returnTo(fallback);
    return hoisted.back ?? fallback;
  },
}));
vi.mock("./useEntityNames", () => ({
  useEntityNames: () => hoisted.names,
}));
vi.mock("./subComponents/CostOverview", () => ({
  CostOverview: (p: Record<string, string | undefined>) => (
    <div data-testid="overview">
      {[p.orgName, p.projectName, p.unpricedHref].join(" ")}
    </div>
  ),
}));
vi.mock("./subComponents/ImportBudgetsDialog", () => ({
  ImportBudgetsDialog: ({ open }: { open: boolean }) =>
    open ? <div role="dialog">import dialog</div> : null,
}));
vi.mock("./subComponents/BudgetsTab", () => ({
  BudgetCreateAction: ({
    projectName,
    onCreate,
    onImport,
  }: {
    projectName?: string;
    onCreate: () => void;
    onImport: () => void;
  }) => (
    <>
      <button onClick={onCreate}>
        {projectName ? "Add budget" : "Create budget"}
      </button>
      <button onClick={onImport}>import budgets</button>
    </>
  ),
  BudgetsTab: ({
    onOpen,
    onEmptyChange,
    createAction,
  }: {
    onOpen: (name: string) => void;
    onEmptyChange: (empty: boolean) => void;
    createAction: React.ReactNode;
  }) => (
    <div data-testid="budgets">
      budgets tab
      <button onClick={() => onOpen("azure-eu-monthly")}>open budget</button>
      <button onClick={() => onEmptyChange(true)}>report empty</button>
      {createAction}
    </div>
  ),
}));
vi.mock("./subComponents/BudgetDetail", () => ({
  BudgetDetail: (p: {
    budgetName: string;
    backHref: string;
    editHref: string;
    readOnly: boolean;
    unpricedHref: string;
  }) => (
    <div data-testid="detail">
      {p.budgetName} {p.backHref} {p.editHref} {String(p.readOnly)}{" "}
      {p.unpricedHref}
    </div>
  ),
}));
vi.mock("./subComponents/BudgetForm", () => ({
  BudgetWizard: (p: {
    budgetName?: string;
    backHref: string;
    backLabel: string;
    onSaved: (name: string) => void;
  }) => {
    // As the real form: filled once, from the budget it was opened for.
    const [openedFor] = React.useState(p.budgetName ?? "new");
    return (
    <div data-testid="wizard" data-opened-for={openedFor}>
      {p.budgetName ?? "new"} {p.backHref} {p.backLabel}
      <button onClick={() => p.onSaved("anthropic-quarterly")}>saved</button>
    </div>
    );
  },
}));
vi.mock("./subComponents/UnpricedRequests", () => ({
  UnpricedRequests: (p: Record<string, string | undefined>) => (
    <div data-testid="unpriced">
      {p.orgName} {p.projectName} {p.backHref}
    </div>
  ),
}));
vi.mock("../panels/QuickBudgetDialog", () => ({
  QuickBudgetDialog: (p: {
    onClose: () => void;
    orgName: string;
    start: unknown;
    kind: string;
    label: string;
    createHref: string;
    viewHref: (n: string) => string;
  }) => (
    <div data-testid="quick">
      {p.orgName} {JSON.stringify(p.start)} {p.kind} {p.label} {p.createHref}{" "}
      {p.viewHref("azure-eu-monthly")}
      <button onClick={p.onClose}>close quick</button>
    </div>
  ),
}));
vi.mock("../Pricing/PricingList", () => ({
  PricingList: ({ orgName }: { orgName: string }) => (
    <div data-testid="pricing">{orgName}</div>
  ),
}));

import { AICostManagement } from "./AICostManagement";

const Where = () => {
  const l = useLocation();
  return (
    <span data-testid="where">
      {l.pathname}
      {l.search}
    </span>
  );
};

// What the page was opened with: the return destination a link or navigate call passes.
const OpenedWith = () => {
  const l = useLocation();
  return <span data-testid="opened-with">{JSON.stringify(l.state)}</span>;
};

// The switch to another organization's page, as the organization picker does it.
const GoToOtherOrg = () => {
  const navigate = useNavigate();
  return (
    <button onClick={() => navigate("/org/other/cost-management/budgets")}>
      switch organization
    </button>
  );
};

const ORG = "/org/acme/cost-management";
const PROJECT = "/org/acme/project/payments/cost-management";

// A jump straight from one budget's edit page to another's, as browser history does it.
const GoToOtherEdit = () => {
  const navigate = useNavigate();
  return (
    <button onClick={() => navigate(`${ORG}/budgets/view/budget-a/edit`)}>
      edit another budget
    </button>
  );
};

// The switch to another project's page, as the project picker does it.
const GoToOtherProject = () => {
  const navigate = useNavigate();
  return (
    <button
      onClick={() => navigate("/org/acme/project/support/cost-management/budgets")}
    >
      switch project
    </button>
  );
};

const renderAt = (url: string) =>
  render(
    <ThemeProvider theme={createTheme()}>
      <MemoryRouter initialEntries={[url]}>
        <Routes>
          <Route
            path="/org/:orgId/project/:projectId/cost-management/*"
            element={<AICostManagement />}
          />
          <Route
            path="/org/:orgId/cost-management/*"
            element={<AICostManagement />}
          />
        </Routes>
        <Where />
        <OpenedWith />
        <GoToOtherOrg />
        <GoToOtherProject />
        <GoToOtherEdit />
      </MemoryRouter>
    </ThemeProvider>,
  );

const where = () => screen.getByTestId("where").textContent;

beforeEach(() => {
  hoisted.access = new Set(["budget_create", "budget_update"]);
  hoisted.returnTo.mockClear();
  hoisted.back = undefined;
  hoisted.names = {
    project: { payments: "Payments" },
    agent: { "payments/checkout": "Checkout Agent" },
  };
});

describe("AICostManagement", () => {
  it("shows the organization Dashboard at the index", () => {
    renderAt(ORG);
    expect(screen.getByRole("heading", { name: "Dashboard" })).toBeVisible();
    expect(screen.getByTestId("description")).toHaveTextContent(
      "Monthly LLM cost of the organization.",
    );
    expect(screen.getByTestId("overview")).toHaveTextContent(
      `acme ${ORG}/unpriced-requests`,
    );
  });

  it("describes a project's Dashboard by its display name", () => {
    renderAt(PROJECT);
    expect(screen.getByTestId("description")).toHaveTextContent(
      "Monthly LLM cost of project Payments.",
    );
    expect(screen.getByTestId("overview")).toHaveTextContent("acme payments");
  });

  it("falls back to handles when names are unknown", () => {
    hoisted.names = { project: {}, agent: {} };
    renderAt(PROJECT);
    expect(screen.getByTestId("description")).toHaveTextContent(
      "Monthly LLM cost of project payments.",
    );
  });

  it("shows the Budgets tab with the create action in the header", () => {
    renderAt(`${ORG}/budgets`);
    expect(screen.getByRole("heading", { name: "Budgets" })).toBeVisible();
    expect(screen.getByTestId("description")).toHaveTextContent(
      "Spend limits for LLM traffic.",
    );
    expect(screen.getByTestId("budgets")).toBeInTheDocument();
    expect(
      screen.getAllByRole("button", { name: "Create budget" }),
    ).toHaveLength(2);
  });

  it("moves the create action out of the header when the list is empty", () => {
    renderAt(`${ORG}/budgets`);
    fireEvent.click(screen.getByText("report empty"));
    expect(
      screen.getAllByRole("button", { name: "Create budget" }),
    ).toHaveLength(1);
  });

  it("closes the import dialog when the organization changes", () => {
    renderAt(`${ORG}/budgets`);
    fireEvent.click(screen.getAllByText("import budgets")[0]);
    expect(screen.getByText("import dialog")).toBeInTheDocument();
    fireEvent.click(screen.getByText("switch organization"));
    expect(screen.queryByText("import dialog")).toBeNull();
  });

  it("starts a fresh edit form for another budget", () => {
    renderAt(`${ORG}/budgets/view/budget-b/edit`);
    expect(screen.getByTestId("wizard")).toHaveAttribute("data-opened-for", "budget-b");
    fireEvent.click(screen.getByText("edit another budget"));
    expect(screen.getByTestId("wizard")).toHaveAttribute("data-opened-for", "budget-a");
  });

  it("does not name the list when Back goes elsewhere", () => {
    hoisted.back = "/came-from-a-provider";
    renderAt(`${ORG}/budgets/create`);
    expect(screen.getByTestId("wizard")).toHaveTextContent("/came-from-a-provider Back");
    expect(screen.getByTestId("wizard")).not.toHaveTextContent("Back to");
  });

  it("keeps the import dialog open when the create action moves", () => {
    renderAt(`${ORG}/budgets`);
    fireEvent.click(screen.getAllByText("import budgets")[0]);
    expect(screen.getByText("import dialog")).toBeInTheDocument();
    fireEvent.click(screen.getByText("report empty"));
    expect(screen.getByText("import dialog")).toBeInTheDocument();
  });

  it("describes a project's budgets", () => {
    renderAt(`${PROJECT}/budgets`);
    expect(screen.getByTestId("description")).toHaveTextContent(
      "Budgets for project Payments.",
    );
  });

  it("opens a budget from the list", () => {
    renderAt(`${ORG}/budgets`);
    fireEvent.click(screen.getByText("open budget"));
    expect(where()).toBe(`${ORG}/budgets/view/azure-eu-monthly`);
    expect(screen.getByTestId("detail")).toHaveTextContent(
      `azure-eu-monthly ${ORG}/budgets ${ORG}/budgets/view/azure-eu-monthly/edit false ${ORG}/unpriced-requests`,
    );
  });

  it("navigates to the create form from the organization's page", () => {
    renderAt(`${ORG}/budgets`);
    fireEvent.click(
      screen.getAllByRole("button", { name: "Create budget" })[0],
    );
    expect(where()).toBe(`${ORG}/budgets/create`);
    expect(screen.getByTestId("wizard")).toHaveTextContent(
      `new ${ORG}/budgets Back to budgets`,
    );
  });

  it("opens the quick form on a project's page, filled in with the project", () => {
    renderAt(`${PROJECT}/budgets`);
    fireEvent.click(screen.getAllByRole("button", { name: "Add budget" })[0]);
    expect(screen.getByTestId("quick")).toHaveTextContent(
      `acme {"project":"payments"} Project Payments ${ORG}/budgets/create ${ORG}/budgets/view/azure-eu-monthly`,
    );
    fireEvent.click(screen.getByText("close quick"));
    expect(screen.queryByTestId("quick")).toBeNull();
  });

  it("closes the quick form when the project it was opened for is left", () => {
    renderAt(`${PROJECT}/budgets`);
    fireEvent.click(screen.getAllByRole("button", { name: "Add budget" })[0]);
    expect(screen.getByTestId("quick")).toBeInTheDocument();
    fireEvent.click(screen.getByText("switch project"));
    expect(screen.queryByTestId("quick")).toBeNull();
  });

  it("shows a project's budget read-only", () => {
    renderAt(`${PROJECT}/budgets/view/azure-eu-monthly`);
    expect(screen.getByTestId("detail")).toHaveTextContent(
      `azure-eu-monthly ${PROJECT}/budgets ${ORG}/budgets/view/azure-eu-monthly/edit true`,
    );
  });

  it("shows the unpriced requests page with a way back keeping the selection", () => {
    renderAt(`${ORG}/unpriced-requests?groupBy=model&pick=gpt-4o`);
    expect(screen.getByTestId("unpriced")).toHaveTextContent(
      `acme ${ORG}?groupBy=model&pick=gpt-4o`,
    );
  });

  it("goes back to the Dashboard without a selection", () => {
    renderAt(`${PROJECT}/unpriced-requests`);
    expect(screen.getByTestId("unpriced")).toHaveTextContent(
      `acme payments ${PROJECT}`,
    );
  });

  it("shows the pricing catalog at organization level", () => {
    renderAt(`${ORG}/pricing`);
    expect(
      screen.getByRole("heading", { name: "Pricing catalog" }),
    ).toBeVisible();
    expect(screen.getByTestId("pricing")).toHaveTextContent("acme");
  });

  it("tells a project's user the pricing catalog is organization level only, with a link", () => {
    renderAt(`${PROJECT}/pricing`);
    expect(where()).toBe(`${PROJECT}/pricing`);
    expect(
      screen.getByText("Pricing catalog is available at the organization level."),
    ).toBeVisible();
    expect(
      screen.getByText(
        "Switch to organization level to view and manage the pricing catalog.",
      ),
    ).toBeVisible();
    expect(
      screen.getByRole("link", { name: "Go to organization level" }),
    ).toHaveAttribute("href", `${ORG}/pricing`);
    expect(screen.queryByTestId("pricing")).toBeNull();
  });

  it("sends users without budget_create from the create form to the list", () => {
    hoisted.access = new Set();
    renderAt(`${ORG}/budgets/create`);
    expect(where()).toBe(`${ORG}/budgets`);
    expect(screen.getByTestId("budgets")).toBeInTheDocument();
  });

  it("tells a project's user budgets are created at organization level, with a link that fills in the project", () => {
    renderAt(`${PROJECT}/budgets/create`);
    expect(where()).toBe(`${PROJECT}/budgets/create`);
    expect(
      screen.getByText("Budgets are created at the organization level."),
    ).toBeVisible();
    expect(
      screen.getByText("Switch to organization level to create a budget."),
    ).toBeVisible();
    expect(
      screen.getByRole("link", { name: "Go to organization level" }),
    ).toHaveAttribute("href", `${ORG}/budgets/create?project=payments`);
    expect(screen.queryByTestId("wizard")).toBeNull();
  });

  // Back and Cancel of the organization form go to the page it was opened from, as every
  // other way into that form does, so the user stays in the project.
  it("opens the organization create form with the page it came from as its return destination", () => {
    renderAt(`${PROJECT}/budgets/create`);
    expect(screen.getByTestId("opened-with")).toHaveTextContent("null");

    fireEvent.click(screen.getByRole("link", { name: "Go to organization level" }));

    expect(where()).toBe(`${ORG}/budgets/create?project=payments`);
    expect(screen.getByTestId("opened-with")).toHaveTextContent(
      JSON.stringify({ returnTo: "/came-from" }),
    );
    expect(hoisted.returnTo).toHaveBeenLastCalledWith(`${ORG}/budgets`);
  });

  it("sends a project's user without budget_create from the create form to the list, with no notice", () => {
    hoisted.access = new Set();
    renderAt(`${PROJECT}/budgets/create`);
    expect(where()).toBe(`${PROJECT}/budgets`);
    expect(screen.queryByRole("link", { name: /organization level/i })).toBeNull();
  });

  it("tells a project's user budgets are edited at organization level, with a link", () => {
    renderAt(`${PROJECT}/budgets/view/azure-eu-monthly/edit`);
    expect(where()).toBe(`${PROJECT}/budgets/view/azure-eu-monthly/edit`);
    expect(
      screen.getByText("Budgets are edited at the organization level."),
    ).toBeVisible();
    expect(
      screen.getByText("Switch to organization level to edit this budget."),
    ).toBeVisible();
    expect(
      screen.getByRole("link", { name: "Go to organization level" }),
    ).toHaveAttribute("href", `${ORG}/budgets/view/azure-eu-monthly/edit`);
    expect(screen.queryByTestId("wizard")).toBeNull();
  });

  it("opens the organization edit form without a return destination: it returns to the budget's page", () => {
    renderAt(`${PROJECT}/budgets/view/azure-eu-monthly/edit`);

    fireEvent.click(screen.getByRole("link", { name: "Go to organization level" }));

    expect(where()).toBe(`${ORG}/budgets/view/azure-eu-monthly/edit`);
    expect(screen.getByTestId("opened-with")).toHaveTextContent("null");
    expect(hoisted.returnTo).toHaveBeenLastCalledWith(`${ORG}/budgets/view/azure-eu-monthly`);
  });

  it("sends a project's user without budget_update from edit to the budget's page, with no notice", () => {
    hoisted.access = new Set();
    renderAt(`${PROJECT}/budgets/view/azure-eu-monthly/edit`);
    expect(where()).toBe(`${PROJECT}/budgets/view/azure-eu-monthly`);
    expect(screen.queryByRole("link", { name: /organization level/i })).toBeNull();
  });

  it("edits a budget with budget_update and returns to the budget on save", () => {
    renderAt(`${ORG}/budgets/view/azure-eu-monthly/edit`);
    expect(screen.getByTestId("wizard")).toHaveTextContent(
      `azure-eu-monthly ${ORG}/budgets/view/azure-eu-monthly Back to the budget`,
    );
    expect(hoisted.returnTo).toHaveBeenCalledWith(
      `${ORG}/budgets/view/azure-eu-monthly`,
    );
    fireEvent.click(screen.getByText("saved"));
    expect(where()).toBe(`${ORG}/budgets/view/anthropic-quarterly`);
  });

  it("sends users without budget_update from edit to the budget's page", () => {
    hoisted.access = new Set();
    renderAt(`${ORG}/budgets/view/azure-eu-monthly/edit`);
    expect(where()).toBe(`${ORG}/budgets/view/azure-eu-monthly`);
    expect(screen.getByTestId("detail")).toBeInTheDocument();
  });

  it("opens the create form for budget_create alone, and edit for budget_update alone", () => {
    hoisted.access = new Set(["budget_create"]);
    const created = renderAt(`${ORG}/budgets/create`);
    expect(where()).toBe(`${ORG}/budgets/create`);
    expect(screen.getByTestId("wizard")).toBeInTheDocument();
    created.unmount();

    hoisted.access = new Set(["budget_create"]);
    const refused = renderAt(`${ORG}/budgets/view/azure-eu-monthly/edit`);
    expect(where()).toBe(`${ORG}/budgets/view/azure-eu-monthly`);
    refused.unmount();

    hoisted.access = new Set(["budget_update"]);
    const refusedCreate = renderAt(`${ORG}/budgets/create`);
    expect(where()).toBe(`${ORG}/budgets`);
    refusedCreate.unmount();

    hoisted.access = new Set(["budget_update"]);
    renderAt(`${ORG}/budgets/view/azure-eu-monthly/edit`);
    expect(where()).toBe(`${ORG}/budgets/view/azure-eu-monthly/edit`);
    expect(screen.getByTestId("wizard")).toBeInTheDocument();
  });

  it("redirects unknown paths to the Dashboard", () => {
    renderAt(`${ORG}/nowhere`);
    expect(where()).toBe(ORG);
    expect(screen.getByTestId("overview")).toBeInTheDocument();
  });
});
