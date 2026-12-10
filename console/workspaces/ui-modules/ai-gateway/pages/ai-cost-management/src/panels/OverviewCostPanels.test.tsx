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

import { useState } from "react";
import { fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { ThemeProvider, createTheme } from "@wso2/oxygen-ui";
import { UIModuleStatusProvider } from "@agent-management-platform/views";
import { beforeEach, describe, expect, it, vi } from "vitest";

vi.setConfig({ testTimeout: 60_000 });

const hoisted = vi.hoisted(() => ({
  access: new Set<string>(),
  confirm: vi.fn(),
}));

vi.mock("@agent-management-platform/feature-management", () => ({
  useFeatureManagement: () => ({
    hasAccess: (feature: string) => hoisted.access.has(feature),
  }),
}));
vi.mock("@agent-management-platform/shared-component", async (original) => ({
  ...(await original<object>()),
  useConfirmIfUnsaved: () => hoisted.confirm,
}));
vi.mock("./EntityCostPanel", () => ({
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
    height: number;
  }) => (
    <div data-testid="chart">
      {p.orgName} {p.filter} {p.groupBy} {p.height}
    </div>
  ),
}));
vi.mock("./QuickBudgetDialog", () => ({
  QuickBudgetDialog: (p: {
    onClose: () => void;
    orgName: string;
    start: unknown;
    kind: string;
    label: string;
    createHref: string;
    viewHref: (n: string) => string;
  }) => {
    const [seeded] = useState(p.label); // a form is filled from its start once
    return (
    <div data-testid="quick">
      <span data-testid="seeded">{seeded}</span>
      {p.orgName} {JSON.stringify(p.start)} {p.kind} {p.label} {p.createHref}{" "}
      {p.viewHref("azure-eu-monthly")}
      <button onClick={p.onClose}>close quick</button>
    </div>
    );
  },
}));

import { AddBudget, LLMProviderCostSection } from "./OverviewCostPanels";

const renderSection = (
  providerName?: string,
  /** The console's page status; none means there is no module host, where pages count as on. */
  pages?: Record<string, "installed" | "not-installed" | "checking">,
) => {
  const section = (
    <MemoryRouter>
      <LLMProviderCostSection
        orgId="acme"
        providerId="azure-openai"
        providerName={providerName}
      />
    </MemoryRouter>
  );
  return render(
    <ThemeProvider theme={createTheme()}>
      {pages ? (
        <UIModuleStatusProvider value={pages}>{section}</UIModuleStatusProvider>
      ) : (
        section
      )}
    </ThemeProvider>,
  );
};

beforeEach(() => {
  hoisted.access = new Set(["cost_read", "budget_create"]);
  // Nothing unsaved on the page: the action runs at once.
  hoisted.confirm = vi.fn((action: () => void) => action());
});

describe("LLMProviderCostSection", () => {
  it("shows nothing where the Cost page is turned off for the console, or not known yet", () => {
    const off = renderSection("Azure OpenAI", {
      "ai-gateway/ai-cost-management": "not-installed",
    });
    expect(screen.queryByText("Cost")).toBeNull();
    expect(screen.queryByTestId("tiles")).toBeNull();
    off.unmount();

    renderSection("Azure OpenAI", {
      "ai-gateway/ai-cost-management": "checking",
    });
    expect(screen.queryByTestId("tiles")).toBeNull();
  });

  it("shows the section while the Cost page is installed", () => {
    renderSection("Azure OpenAI", {
      "ai-gateway/ai-cost-management": "installed",
    });
    expect(screen.getByTestId("tiles")).toBeInTheDocument();
  });

  it("shows the provider's tiles and its cost by model", () => {
    renderSection("Azure OpenAI");
    expect(screen.getByText("Cost")).toBeInTheDocument();
    expect(screen.getByTestId("tiles")).toHaveTextContent(
      "acme llmProvider:azure-openai true",
    );
    expect(screen.getByTestId("chart")).toHaveTextContent(
      "acme llmProvider:azure-openai model 130",
    );
  });

  it("links to the Dashboard picked to the provider", () => {
    renderSection();
    expect(
      screen.getByRole("link", { name: /View cost details/ }),
    ).toHaveAttribute(
      "href",
      "/org/acme/cost-management?groupBy=llmProvider&pick=azure-openai",
    );
  });

  it("opens the quick budget form for the provider and closes it", () => {
    renderSection("Azure OpenAI");
    expect(screen.queryByTestId("quick")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Add budget" }));
    expect(screen.getByTestId("quick")).toHaveTextContent(
      'acme {"provider":"azure-openai"} LLM provider Azure OpenAI /org/acme/cost-management/budgets/create /org/acme/cost-management/budgets/view/azure-eu-monthly',
    );
    fireEvent.click(screen.getByText("close quick"));
    expect(screen.queryByTestId("quick")).toBeNull();
  });

  it("asks before opening the form over unsaved changes", () => {
    hoisted.confirm = vi.fn(); // the user has not chosen Leave
    renderSection("Azure OpenAI");
    fireEvent.click(screen.getByRole("button", { name: "Add budget" }));
    expect(hoisted.confirm).toHaveBeenCalledTimes(1);
    expect(screen.queryByTestId("quick")).toBeNull();
  });

  it("closes the quick form, and drops its draft, when the page moves to another organization", () => {
    const section = (orgId: string) => (
      <ThemeProvider theme={createTheme()}>
        <MemoryRouter>
          <LLMProviderCostSection orgId={orgId} providerId="azure-openai" providerName="Azure OpenAI" />
        </MemoryRouter>
      </ThemeProvider>
    );
    const { rerender } = render(section("acme"));
    fireEvent.click(screen.getByRole("button", { name: "Add budget" }));
    expect(screen.getByTestId("quick")).toHaveTextContent("acme");
    rerender(section("globex"));
    expect(screen.queryByTestId("quick")).toBeNull();
  });

  it("labels the budget with the handle when no name is given", () => {
    renderSection();
    fireEvent.click(screen.getByRole("button", { name: "Add budget" }));
    expect(screen.getByTestId("quick")).toHaveTextContent(
      "LLM provider azure-openai",
    );
  });

  it("hides Add budget without budget_create", () => {
    hoisted.access = new Set(["cost_read"]);
    renderSection();
    expect(screen.queryByRole("button", { name: "Add budget" })).toBeNull();
    expect(screen.getByTestId("tiles")).toBeInTheDocument();
  });

  it("shows nothing without cost_read", () => {
    hoisted.access = new Set(["budget_create"]);
    renderSection();
    expect(screen.queryByText("Cost")).toBeNull();
    expect(screen.queryByTestId("tiles")).toBeNull();
  });
});

describe("AddBudget when the page moves to another entity", () => {
  const button = (agent: string) => (
    <ThemeProvider theme={createTheme()}>
      <MemoryRouter>
        <AddBudget
          orgName="acme"
          start={{ agent }}
          kind="Agent"
          label={agent}
          createHref="/budgets/create"
          viewHref={(n) => `/budgets/${n}`}
        />
      </MemoryRouter>
    </ThemeProvider>
  );

  it("fills the open dialog for the entity now shown", () => {
    hoisted.access = new Set(["budget_create"]);
    const view = render(button("shop/b"));
    fireEvent.click(screen.getByRole("button", { name: "Add budget" }));
    view.rerender(button("shop/a"));
    expect(screen.getByTestId("seeded")).toHaveTextContent("shop/a");
  });
});
