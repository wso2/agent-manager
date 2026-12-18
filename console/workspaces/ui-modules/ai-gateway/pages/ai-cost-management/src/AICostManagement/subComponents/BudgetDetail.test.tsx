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

import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { MemoryRouter, useLocation } from "react-router-dom";
import { ThemeProvider, createTheme } from "@wso2/oxygen-ui";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { Budget } from "@agent-management-platform/types";

const hoisted = vi.hoisted(() => ({
  useBudgetUsage: vi.fn(),
  get: {
    data: undefined as unknown,
    isLoading: false,
    error: undefined as unknown,
    refetch: vi.fn(),
  },
  usage: {
    data: undefined as unknown,
    isLoading: false,
    error: undefined as unknown,
    refetch: vi.fn(),
  },
  update: vi.fn(),
  confirmDelete: vi.fn(),
  access: new Set<string>(),
}));

vi.mock("@agent-management-platform/api-client", () => ({
  ConsoleAction: {},
  useTrack: () => ({ track: vi.fn() }),
  useGetBudget: () => hoisted.get,
  useBudgetUsage: (...args: unknown[]) => {
    hoisted.useBudgetUsage(...args);
    return hoisted.usage;
  },
  useUpdateBudget: () => ({ mutate: hoisted.update, isPending: false }),
  useListAllLLMProviders: () => ({
    data: {
      providers: [{ id: "openai-production", name: "OpenAI Production" }],
    },
  }),
  useListAllProjects: () => ({ data: { list: [] } }),
  useListOrgAgents: () => ({ data: { agents: [] } }),
}));
vi.mock("@agent-management-platform/feature-management", () => ({
  useFeatureManagement: () => ({
    hasAccess: (feature: string) => hoisted.access.has(feature),
  }),
}));
vi.mock("./useConfirmDeleteBudget", () => ({
  useConfirmDeleteBudget: () => ({
    confirmDelete: hoisted.confirmDelete,
    isDeleting: false,
  }),
}));

import { BudgetDetail } from "./BudgetDetail";

const budget = (
  over: Partial<Budget["spec"]> = {},
  status?: Partial<NonNullable<Budget["status"]>>,
): Budget => ({
  apiVersion: "ai-control-plane.choreolabs.com/v1",
  kind: "Budget",
  metadata: { name: "ui-test-budget", labels: ["uitest"] },
  spec: {
    displayName: "UI test budget",
    description: "Created in a test",
    status: "active",
    limit: { amount: "50.00", period: "month", action: "block", blockAt: 100 },
    filters: [
      {
        type: "attribute",
        expression:
          "(request.Path.startsWith('/lt-mini/')) || (request.Path.startsWith('/lt-claude/'))",
      },
    ],
    exemptions: [{ type: "llmProvider", id: "openai-production" }],
    warnings: { thresholds: [80], channels: ["finance-alerts"] },
    ...over,
  },
  status: {
    currentPeriod: {
      periodStart: "2026-11-01",
      spent: "12.50",
      unpricedRequests: 0,
    },
    createdAt: "2026-11-26T08:00:00Z",
    updatedAt: "2026-11-26T08:00:00Z",
    ...status,
  },
});

/** Shows where the app went, so a click that navigates can be checked. */
function Where() {
  const l = useLocation();
  return <div data-testid="where">{l.pathname}</div>;
}

const theme = createTheme();
const detail = (
  props: Partial<React.ComponentProps<typeof BudgetDetail>> = {},
) => (
    <ThemeProvider theme={theme}>
      <MemoryRouter>
        <BudgetDetail
          orgName="acme"
          budgetName="ui-test-budget"
          backHref="/budgets"
          editHref="/budgets/view/ui-test-budget/edit"
          {...props}
        />
        <Where />
      </MemoryRouter>
    </ThemeProvider>
);

const renderDetail = (
  props: Partial<React.ComponentProps<typeof BudgetDetail>> = {},
) => render(detail(props));

beforeEach(() => {
  hoisted.useBudgetUsage.mockClear();
  hoisted.update.mockClear();
  hoisted.confirmDelete.mockClear();
  hoisted.get = {
    data: budget(),
    isLoading: false,
    error: undefined,
    refetch: vi.fn(() => Promise.resolve({ data: hoisted.get.data, isError: false })),
  };
  hoisted.usage = {
    data: { periodStart: "2026-11-01", usages: [] },
    isLoading: false,
    error: undefined,
    refetch: vi.fn(),
  };
  hoisted.access = new Set(["cost_read", "budget_update", "budget_delete"]);
});

const imported = (gateways: { name: string; removed: boolean }[]) =>
  budget(
    {},
    {
      managed: {
        manager: "ai-gateway",
        managerDisplayName: "AI Gateway",
        managerActive: true,
        sourceLabel: "gw-1, gw-2",
        editableFields: ["spec.displayName", "spec.description", "spec.warnings"],
      },
      gateways,
    },
  );

describe("BudgetDetail", () => {
  it("disables Delete while a gateway holds the budget", () => {
    hoisted.access = new Set(["budget_update", "budget_delete"]);
    hoisted.get.data = imported([
      { name: "gw-1", removed: false },
      { name: "gw-2", removed: true },
    ]);
    render(detail());
    expect(screen.getByText("Gateway import")).toBeInTheDocument();
    expect(screen.getByText("On gateways: gw-1")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Delete budget" })).toBeDisabled();
    expect(screen.getByText("Still on gateway gw-1")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Edit" })).toBeEnabled();
  });

  it("allows Delete once every gateway has removed the budget", () => {
    hoisted.access = new Set(["budget_update", "budget_delete"]);
    hoisted.get.data = imported([{ name: "gw-1", removed: true }]);
    render(detail());
    expect(screen.getByText("Removed from its gateways")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Delete budget" })).toBeEnabled();
  });

  it("goes back to a page that exists when the usages shrink", () => {
    const entry = (i: number) => ({
      usage: { agent: `shop/agent-${i}` },
      spent: "1.00",
      unpricedRequests: 0,
    });
    const split = budget();
    split.spec.limit.splitBy = { type: "agent" };
    hoisted.get.data = split;
    hoisted.usage.data = {
      periodStart: "2026-11-01",
      total: 15,
      usages: Array.from({ length: 10 }, (_, i) => entry(i)),
    };
    const view = renderDetail();
    fireEvent.click(screen.getByRole("button", { name: /next page/i }));
    const offset = () =>
      (hoisted.useBudgetUsage.mock.lastCall?.[1] as { offset: number }).offset;
    expect(offset()).toBe(10);

    // A new period: three usages, none on the second page.
    hoisted.usage.data = { periodStart: "2026-11-02", total: 3, usages: [] };
    view.rerender(detail());
    expect(offset()).toBe(0);
  });

  it("shows the keys the viewer cannot see as one spend, measured against no limit", () => {
    const split = budget();
    split.spec.limit.splitBy = { type: "apiKey" };
    hoisted.get.data = split;
    hoisted.usage.data = {
      periodStart: "2026-11-01",
      total: 2,
      usages: [
        { usage: { apiKey: "Other keys" }, spent: "250.00", unpricedRequests: 0 },
        { usage: { apiKey: "team-a" }, spent: "4.00", unpricedRequests: 0 },
      ],
    };
    renderDetail();
    expect(screen.getByText("Other keys")).toBeInTheDocument();
    expect(screen.getByText("Keys you can't view, combined")).toBeInTheDocument();
    expect(screen.getByText("$250.00")).toBeInTheDocument();
    expect(screen.queryByText(/\$250\.00 of/)).not.toBeInTheDocument();
    expect(screen.queryByText(/Over the limit/)).not.toBeInTheDocument();
    expect(screen.getByText(/\$4\.00 of/)).toBeInTheDocument();
  });

  it("keeps the meter within its range when spend passes the limit", () => {
    const over = budget({}, { currentPeriod: { periodStart: "2026-11-01", spent: "96.00", unpricedRequests: 0 } });
    hoisted.get.data = over;
    renderDetail();
    const meter = screen.getByRole("meter");
    expect(meter).toHaveAttribute("aria-valuenow", "100");
    expect(meter.getAttribute("aria-valuetext")).toMatch(/^\d+% of the limit spent$/);
    expect(meter.getAttribute("aria-valuetext")).not.toBe("100% of the limit spent");
  });

  it("shows a named spinner while the budget loads", () => {
    hoisted.get = {
      data: undefined,
      isLoading: true,
      error: undefined,
      refetch: vi.fn(),
    };
    renderDetail();
    expect(
      screen.getByRole("progressbar", { name: "Loading budget" }),
    ).toBeInTheDocument();
  });

  it("names the budget, its status and its labels", () => {
    renderDetail();
    expect(screen.getByText("UI test budget")).toBeInTheDocument();
    expect(screen.getByText("Created in a test")).toBeInTheDocument();
    expect(screen.getByText("Active")).toBeInTheDocument();
    expect(screen.getAllByText("uitest").length).toBeGreaterThan(0);
  });

  it("shows this period's spend against the limit", () => {
    renderDetail();
    expect(screen.getByText("$12.50")).toBeInTheDocument();
    expect(screen.getByText(/of \$50\.00 used/)).toBeInTheDocument();
  });

  it("says what a Block budget does at the limit", () => {
    renderDetail();
    expect(screen.getByText("Block")).toBeInTheDocument();
    expect(screen.getByText("Blocks at $50.00 (100%).")).toBeInTheDocument();
  });

  it("blocks at the share chosen, not at the whole amount", () => {
    hoisted.get.data = budget({
      limit: { amount: "200.00", period: "week", action: "block", blockAt: 80 },
    });
    renderDetail();
    expect(screen.getByText("Blocks at $160.00 (80%).")).toBeInTheDocument();
  });

  it("says an Allow budget only warns", () => {
    hoisted.get.data = budget({
      limit: { amount: "50.00", period: "month", action: "allow" },
    });
    renderDetail();
    expect(screen.getByText("Only warns.")).toBeInTheDocument();
  });

  it("shows several CEL expressions as alternatives, each on its own", () => {
    renderDetail();
    expect(
      screen.getByText("request.Path.startsWith('/lt-mini/')"),
    ).toBeInTheDocument();
    expect(
      screen.getByText("request.Path.startsWith('/lt-claude/')"),
    ).toBeInTheDocument();
    expect(screen.getByText("or")).toBeInTheDocument();
  });

  it("puts each filter type on its own line, its values joined by or", () => {
    hoisted.get.data = budget({
      filters: [
        { type: "llmProvider", id: "openai" },
        { type: "llmProvider", id: "openai-eu" },
        { type: "project", id: "shop" },
        { type: "project", id: "support" },
      ],
    });
    renderDetail();
    const lines = screen.getByLabelText("Budget filters").children;
    expect(lines).toHaveLength(2);
    expect(lines[0]).toHaveTextContent("LLM provider");
    expect(lines[0]).toHaveTextContent("or");
    expect(lines[1]).toHaveTextContent("Project");
    expect(lines[1].textContent).not.toContain("LLM provider");
  });

  describe("share of the limit", () => {
    const shown = (spent: string) => {
      hoisted.get.data = budget(
        {},
        {
          currentPeriod: {
            periodStart: "2026-11-01",
            spent,
            unpricedRequests: 0,
          },
        },
      );
      renderDetail();
      const text = screen.getByTestId("period-share");
      const bar = screen.getByRole("meter").firstElementChild as HTMLElement;
      return {
        text: getComputedStyle(text).color,
        bar: getComputedStyle(bar).backgroundColor,
      };
    };

    it("is the colour of the bar when under the limit", () => {
      const { text, bar } = shown("12.50");
      expect(text).toBe(bar);
    });

    it("is the colour of the bar when nearing the limit", () => {
      const { text, bar } = shown("45.00");
      expect(text).toBe(bar);
    });

    it("is red with the bar when over the limit", () => {
      const { text, bar } = shown("96.00");
      expect(screen.getByTestId("period-share")).toHaveTextContent("192%");
      expect(text).toBe(bar);
      // Not the colour shown under the limit.
      cleanup();
      expect(text).not.toBe(shown("12.50").text);
    });
  });

  it("names a filter with no value, for every type", () => {
    hoisted.get.data = budget({
      filters: [
        { type: "project" },
        { type: "llmProvider" },
        { type: "agent" },
      ],
    });
    renderDetail();
    for (const t of ["All projects", "All LLM providers", "All agents"])
      expect(screen.getByText(t)).toBeInTheDocument();
    expect(screen.getByLabelText("Budget filters")).toHaveStyle({
      flexDirection: "column",
    });
  });

  it("shows an exempt LLM provider by its name", () => {
    renderDetail();
    expect(
      screen.getByText("LLM provider: OpenAI Production"),
    ).toBeInTheDocument();
  });

  it("shows the warnings and where they go", () => {
    renderDetail();
    expect(screen.getByText("80%")).toBeInTheDocument();
    expect(screen.getByText("finance-alerts")).toBeInTheDocument();
  });

  it("shows a separate-limit budget's breakdown, one line for each value", () => {
    hoisted.get.data = budget({
      limit: {
        amount: "90.00",
        period: "day",
        action: "block",
        blockAt: 100,
        splitBy: { type: "agent" },
      },
      filters: [],
      exemptions: [],
    });
    hoisted.usage.data = {
      periodStart: "2026-11-01",
      usages: [
        {
          usage: { project: "support", agent: "triage" },
          spent: "45.00",
          unpricedRequests: 0,
        },
      ],
    };
    renderDetail();
    expect(screen.getByText("Separate limit per agent")).toBeInTheDocument();
    expect(screen.getByText("Spend breakdown")).toBeInTheDocument();
    expect(screen.getByText("$45.00 of $90.00 · 50%")).toBeInTheDocument();
  });

  it("says the limit is reached, not over by nothing, when a budget that allows is exactly at it", () => {
    hoisted.get.data = budget({
      limit: { amount: "90.00", period: "day", action: "allow", splitBy: { type: "agent" } },
      filters: [],
      exemptions: [],
    });
    hoisted.usage.data = {
      periodStart: "2026-11-01",
      usages: [
        { usage: { project: "support", agent: "triage" }, spent: "90.00", unpricedRequests: 0 },
      ],
    };
    renderDetail();
    expect(screen.getByText("Limit reached")).toBeInTheDocument();
    expect(screen.queryByText(/Over the limit by/)).toBeNull();
  });

  it("pages the spend breakdown on the server, 10 at a time", () => {
    hoisted.get.data = budget({
      limit: {
        amount: "90.00",
        period: "day",
        action: "block",
        blockAt: 100,
        splitBy: { type: "agent" },
      },
      filters: [],
      exemptions: [],
    });
    hoisted.usage.data = {
      periodStart: "2026-11-01",
      total: 23,
      limit: 10,
      offset: 0,
      usages: [
        {
          usage: { project: "support", agent: "triage" },
          spent: "45.00",
          unpricedRequests: 0,
        },
      ],
    };
    renderDetail();
    const call = () =>
      hoisted.useBudgetUsage.mock.calls[
        hoisted.useBudgetUsage.mock.calls.length - 1
      ];
    expect(call()?.[1]).toEqual({ limit: 10, offset: 0 });
    expect(screen.getByText("1–10 of 23")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /next page/i }));
    expect(call()?.[1]).toEqual({ limit: 10, offset: 10 });
  });

  it("warns that an inactive budget counts and blocks nothing, and offers Enable", () => {
    hoisted.get.data = budget({ status: "inactive" });
    renderDetail();
    expect(screen.getByText("Inactive")).toBeInTheDocument();
    expect(
      screen.getByText(
        /Disabled: not counting or blocking until it is enabled/,
      ),
    ).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Enable" })).toBeInTheDocument();
  });

  it("disables a budget by sending the whole kind with its status flipped", async () => {
    renderDetail();
    fireEvent.click(screen.getByRole("button", { name: "Disable" }));
    await waitFor(() => expect(hoisted.update).toHaveBeenCalledTimes(1));
    const call = hoisted.update.mock.calls[0][0];
    expect(call.params).toEqual({
      orgName: "acme",
      budgetName: "ui-test-budget",
    });
    expect(call.body.kind).toBe("Budget");
    expect(call.body.metadata.name).toBe("ui-test-budget");
    expect(call.body.spec.status).toBe("inactive");
    // Nothing else of the spec is lost on the way.
    expect(call.body.spec.limit.amount).toBe("50.00");
    expect(call.body.spec.exemptions).toEqual([
      { type: "llmProvider", id: "openai-production" },
    ]);
    expect(call.body.spec.warnings.channels).toEqual(["finance-alerts"]);
    // The server's status is not sent back.
    expect(call.body.status).toBeUndefined();
  });

  it("enables an inactive budget", async () => {
    hoisted.get.data = budget({ status: "inactive" });
    renderDetail();
    fireEvent.click(screen.getByRole("button", { name: "Enable" }));
    await waitFor(() => expect(hoisted.update).toHaveBeenCalledTimes(1));
    expect(hoisted.update.mock.calls[0][0].body.spec.status).toBe("active");
  });

  it("disables the budget as read again, keeping a change saved since the page loaded", async () => {
    const saved = budget({
      limit: { amount: "75.00", period: "month", action: "block", blockAt: 100 },
    });
    hoisted.get.refetch = vi.fn(() => Promise.resolve({ data: saved, isError: false }));
    renderDetail();
    fireEvent.click(screen.getByRole("button", { name: "Disable" }));
    await waitFor(() => expect(hoisted.update).toHaveBeenCalledTimes(1));
    const body = hoisted.update.mock.calls[0][0].body;
    expect(body.spec.limit.amount).toBe("75.00");
    expect(body.spec.status).toBe("inactive");
  });

  it("sends nothing when the page was read again as another budget", async () => {
    // The page moved to another budget while this one was being read: its document must not be
    // sent to this budget's endpoint.
    const other = budget();
    other.metadata.name = "another-budget";
    const read = Promise.resolve({ data: other, isError: false });
    hoisted.get.refetch = vi.fn(() => read);
    renderDetail();
    fireEvent.click(screen.getByRole("button", { name: "Disable" }));
    await act(async () => {
      await read;
    });
    expect(hoisted.update).not.toHaveBeenCalled();
  });

  it("sends nothing when the budget cannot be read again", async () => {
    const read = Promise.resolve({ data: budget(), isError: true });
    hoisted.get.refetch = vi.fn(() => read);
    renderDetail();
    fireEvent.click(screen.getByRole("button", { name: "Disable" }));
    await act(async () => {
      await read;
    });
    expect(hoisted.get.refetch).toHaveBeenCalledTimes(1);
    expect(hoisted.update).not.toHaveBeenCalled();
  });

  it("goes to the edit page", () => {
    renderDetail();
    fireEvent.click(screen.getByRole("button", { name: "Edit" }));
    expect(screen.getByTestId("where")).toHaveTextContent(
      "/budgets/view/ui-test-budget/edit",
    );
  });

  it("asks before deleting, and returns to the list once it is deleted", () => {
    renderDetail();
    fireEvent.click(screen.getByRole("button", { name: "Delete budget" }));
    expect(hoisted.confirmDelete).toHaveBeenCalledTimes(1);
    const [name, display, onDeleted] = hoisted.confirmDelete.mock.calls[0];
    expect([name, display]).toEqual(["ui-test-budget", "UI test budget"]);
    act(() => onDeleted());
    expect(screen.getByTestId("where")).toHaveTextContent("/budgets");
  });

  it("offers each action only with its own permission", () => {
    hoisted.access = new Set(["cost_read", "budget_update"]);
    const { unmount } = renderDetail();
    expect(screen.getByRole("button", { name: "Edit" })).toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: "Delete budget" }),
    ).not.toBeInTheDocument();
    unmount();

    hoisted.access = new Set(["cost_read", "budget_delete"]);
    const deleting = renderDetail();
    expect(screen.getByRole("button", { name: "Delete budget" })).toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: "Edit" }),
    ).not.toBeInTheDocument();
    deleting.unmount();

    hoisted.access = new Set(["cost_read", "budget_create"]);
    const creating = renderDetail();
    expect(
      screen.queryByRole("button", { name: "Edit" }),
    ).not.toBeInTheDocument();
    creating.unmount();

    hoisted.access = new Set(["cost_read"]);
    renderDetail();
    expect(
      screen.queryByRole("button", { name: "Edit" }),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: "Disable" }),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: "Delete budget" }),
    ).not.toBeInTheDocument();
  });

  it("offers no action on a read-only view", () => {
    renderDetail({ readOnly: true });
    expect(
      screen.queryByRole("button", { name: "Edit" }),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: "Delete budget" }),
    ).not.toBeInTheDocument();
  });

  it("says when there is no budget of that name", () => {
    hoisted.get = {
      data: undefined,
      isLoading: false,
      error: { status: 404, code: "BUDGET_NOT_FOUND" },
      refetch: vi.fn(),
    };
    renderDetail({ budgetName: "gone" });
    expect(screen.getByText("Budget not found")).toBeInTheDocument();
    expect(
      screen.getByText("There is no budget named gone"),
    ).toBeInTheDocument();
    fireEvent.click(
      screen.getAllByRole("button", { name: "Back to budgets" })[0],
    );
    expect(screen.getByTestId("where")).toHaveTextContent("/budgets");
  });

  it("offers Retry when the budget could not be loaded", () => {
    hoisted.get = {
      data: undefined,
      isLoading: false,
      error: new Error("boom"),
      refetch: vi.fn(),
    };
    renderDetail();
    expect(screen.getByText("Couldn't load the budget")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    expect(hoisted.get.refetch).toHaveBeenCalledTimes(1);
  });

  it("says the budget is not available, rather than loading, when the answer has no budget", () => {
    // A settled answer with no data, as when the module was turned off while the page was open.
    hoisted.get = {
      data: undefined,
      isLoading: false,
      error: undefined,
      refetch: vi.fn(),
    };
    renderDetail();
    expect(screen.getByText("Budget not available")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Reload" })).toBeInTheDocument();
    expect(screen.queryByRole("progressbar")).toBeNull();
  });

  it("links the unpriced requests, only to someone who can read costs", () => {
    hoisted.get.data = budget(
      {},
      {
        currentPeriod: {
          periodStart: "2026-11-01",
          spent: "1.00",
          unpricedRequests: 7,
        },
      },
    );
    const { unmount } = renderDetail({ unpricedHref: "/unpriced" });
    expect(screen.getByText("7")).toBeInTheDocument();
    expect(
      screen.getByRole("link", { name: "View requests (last 3 months)" }),
    ).toBeInTheDocument();
    unmount();

    hoisted.access = new Set(["budget_update"]);
    renderDetail({ unpricedHref: "/unpriced" });
    expect(
      screen.queryByRole("link", { name: "View requests (last 3 months)" }),
    ).not.toBeInTheDocument();
  });
});
