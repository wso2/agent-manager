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
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { ThemeProvider, createTheme } from "@wso2/oxygen-ui";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { Budget } from "@agent-management-platform/types";

const hoisted = vi.hoisted(() => ({
  existing: {
    data: undefined as unknown,
    isLoading: false,
    error: undefined as unknown,
    refetch: vi.fn(),
  },
  create: vi.fn(),
  update: vi.fn(),
  pending: false,
  budgetsRefetch: vi.fn(),
  budgets: [] as unknown[],
  apiKeys: { keys: [], isLoading: false } as unknown,
  dirty: false,
  providers: [] as unknown[],
  destinations: [
    { name: "Finance alerts", handle: "finance-alerts" },
    { name: "Cost owners email", handle: "cost-owners-email" },
  ],
  scopes: [] as string[],
}));

vi.mock("@agent-management-platform/api-client", () => ({
  ConsoleAction: {},
  isNetworkError: () => false,
  useTrack: () => ({ track: vi.fn() }),
  useGetBudget: () => hoisted.existing,
  useListAllBudgets: () => ({
    data: { budgets: hoisted.budgets },
    refetch: hoisted.budgetsRefetch,
  }),
  useListAllLLMProviders: () => ({ data: { providers: hoisted.providers } }),
  useListAllProjects: () => ({ data: { list: [] } }),
  useListOrgAgents: () => ({ data: { agents: [] } }),
  useListEventDestinations: () => ({
    data: { destinations: hoisted.destinations },
    isLoading: false,
    error: undefined,
    refetch: vi.fn(),
  }),
  useListLLMProvidersAPIKeys: () => hoisted.apiKeys,
  useTokenScopes: () => ({
    enforced: true,
    resolved: true,
    scopes: new Set(hoisted.scopes),
  }),
  useCreateBudget: () => ({ mutate: hoisted.create, isPending: hoisted.pending }),
  useUpdateBudget: () => ({ mutate: hoisted.update, isPending: hoisted.pending }),
}));
vi.mock(
  "@agent-management-platform/shared-component",
  async (importOriginal) => ({
    ...(await importOriginal<Record<string, unknown>>()),
    // The unsaved-changes guard needs a data router; the form is what is under test.
    useUnsavedChangesGuard: (isDirty: boolean) => {
      hoisted.dirty = isDirty;
      return { allowNavigation: (go: () => void) => go() };
    },
  }),
);

import { BudgetWizard } from "./BudgetForm";

// The wizard is driven one field at a time, which is slow on a busy runner.
vi.setConfig({ testTimeout: 60_000 });

const renderWizard = (
  props: Partial<React.ComponentProps<typeof BudgetWizard>> = {},
) => {
  const onSaved = vi.fn();
  render(
    <ThemeProvider theme={createTheme()}>
      <MemoryRouter>
        <BudgetWizard
          orgName="acme"
          backHref="/budgets"
          backLabel="Back to budgets"
          onSaved={onSaved}
          {...props}
        />
      </MemoryRouter>
    </ThemeProvider>,
  );
  return { onSaved };
};

const type = (label: string | RegExp, value: string) =>
  fireEvent.change(screen.getByLabelText(label), { target: { value } });

/** Opens a select by its label: the label sits on the field, the menu opens from its button. */
const openSelect = (label: string) => {
  const el = screen.getByLabelText(label);
  const field = (el.closest(".MuiFormControl-root") ??
    el.parentElement) as HTMLElement;
  const box =
    el.getAttribute("role") === "combobox"
      ? el
      : (field.querySelector('[role="combobox"]') as HTMLElement);
  fireEvent.mouseDown(box);
};

const next = () =>
  fireEvent.click(screen.getByRole("button", { name: /^Next/ }));

beforeEach(() => {
  // jsdom has no layout: the form scrolls a field in error into view.
  window.scrollTo = vi.fn();
  Element.prototype.scrollIntoView = vi.fn();
  hoisted.create.mockClear();
  hoisted.pending = false;
  hoisted.scopes = ["acp:events:read"];
  hoisted.update.mockClear();
  hoisted.apiKeys = { keys: [], isLoading: false };
  hoisted.providers = [
    { id: "openai-production", uuid: "u1", name: "OpenAI Production" },
  ];
  hoisted.existing = {
    data: undefined,
    isLoading: false,
    error: undefined,
    refetch: vi.fn(),
  };
});

describe("BudgetWizard (create)", () => {
  it("starts on Details, as step 1 of 2", () => {
    renderWizard();
    expect(
      screen.getByRole("heading", { name: "Create budget" }),
    ).toBeInTheDocument();
    expect(screen.getByText("Step 1 of 2 · Details")).toBeInTheDocument();
    expect(screen.getByLabelText("Name")).toBeInTheDocument();
    expect(screen.getByLabelText("Description (optional)")).toBeInTheDocument();
  });

  it("does not go on without a name", () => {
    renderWizard();
    next();
    expect(screen.getByText("Step 1 of 2 · Details")).toBeInTheDocument();
    expect(screen.getByLabelText("Name")).toHaveAttribute(
      "aria-invalid",
      "true",
    );
  });

  it("goes to the limit page once there is a name, and back again", () => {
    renderWizard();
    type("Name", "UI test budget");
    next();
    expect(
      screen.getByText("Step 2 of 2 · Applies to and limit"),
    ).toBeInTheDocument();
    expect(screen.getByLabelText("Amount")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /Previous/ }));
    expect(screen.getByText("Step 1 of 2 · Details")).toBeInTheDocument();
    expect(screen.getByLabelText("Name")).toHaveValue("UI test budget");
  });

  it("asks for an amount above zero before it creates", () => {
    renderWizard();
    type("Name", "UI test budget");
    next();
    fireEvent.click(screen.getByRole("button", { name: "Create budget" }));
    expect(hoisted.create).not.toHaveBeenCalled();
    expect(screen.getByLabelText("Amount")).toHaveAttribute(
      "aria-invalid",
      "true",
    );
  });

  it("creates a blocking monthly budget, naming it after what was typed", () => {
    const { onSaved } = renderWizard();
    type("Name", "UI test budget");
    next();
    type("Amount", "50");
    fireEvent.click(screen.getByRole("button", { name: "Create budget" }));

    expect(hoisted.create).toHaveBeenCalledTimes(1);
    const { params, body } = hoisted.create.mock.calls[0][0];
    expect(params).toEqual({ orgName: "acme" });
    expect(body.kind).toBe("Budget");
    expect(body.metadata.name).toBe("ui-test-budget");
    expect(body.spec.displayName).toBe("UI test budget");
    expect(body.spec.limit).toMatchObject({
      amount: "50.00",
      period: "month",
      action: "block",
      blockAt: 100,
    });
    expect(body.spec.filters).toEqual([]);

    // Once the server answers, the form hands the saved name on.
    hoisted.create.mock.calls[0][1].onSuccess({
      metadata: { name: "ui-test-budget" },
    });
    expect(onSaved).toHaveBeenCalledWith("ui-test-budget");
  });

  it("takes the handle from the name until one is typed", () => {
    renderWizard();
    type("Name", "UI test budget");
    expect(screen.getByLabelText("Handle (Optional)")).toHaveValue("ui-test-budget");
    expect(screen.getByLabelText("Handle (Optional)")).toHaveAttribute("readonly");
    fireEvent.click(screen.getByRole("button", { name: "Edit handle" }));
    type("Handle (Optional)", "Team Spend");
    type("Name", "Renamed budget");
    expect(screen.getByLabelText("Handle (Optional)")).toHaveValue("team-spend");
    next();
    type("Amount", "50");
    fireEvent.click(screen.getByRole("button", { name: "Create budget" }));
    const { body } = hoisted.create.mock.calls[0][0];
    expect(body.metadata.name).toBe("team-spend");
    expect(body.spec.displayName).toBe("Renamed budget");
  });

  it("generates the handle again when a typed one is cleared", () => {
    renderWizard();
    type("Name", "UI test budget");
    fireEvent.click(screen.getByRole("button", { name: "Edit handle" }));
    type("Handle (Optional)", "");
    expect(screen.getByLabelText("Handle (Optional)")).toHaveValue("");
    next();
    type("Amount", "50");
    fireEvent.click(screen.getByRole("button", { name: "Create budget" }));
    expect(hoisted.create.mock.calls[0][0].body.metadata.name).toBe(
      "ui-test-budget",
    );
  });

  it("does not go on with a handle the server would refuse", () => {
    renderWizard();
    type("Name", "UI test budget");
    fireEvent.click(screen.getByRole("button", { name: "Edit handle" }));
    type("Handle (Optional)", "team-");
    next();
    expect(screen.getByLabelText("Handle (Optional)")).toHaveAttribute(
      "aria-invalid",
      "true",
    );
    expect(screen.queryByLabelText("Amount")).not.toBeInTheDocument();
  });

  it("says when each reset period resets", () => {
    renderWizard();
    type("Name", "Periods");
    next();
    const line = () => screen.getByTestId("period-reset");
    expect(line().textContent).toBe(
      "Resets on the 1st of each month at 00:00 UTC.",
    );
    fireEvent.click(screen.getByRole("button", { name: "Weekly" }));
    expect(line().textContent).toBe("Resets every Monday at 00:00 UTC.");
    fireEvent.click(screen.getByRole("button", { name: "Daily" }));
    expect(line().textContent).toBe("Resets every day at 00:00 UTC.");
  });

  it("an Allow budget has no block share", () => {
    renderWizard();
    type("Name", "Watcher");
    next();
    expect(screen.getByLabelText("Block at")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("radio", { name: /Allow requests/ }));
    expect(screen.queryByLabelText("Block at")).not.toBeInTheDocument();
    type("Amount", "20");
    fireEvent.click(screen.getByRole("button", { name: "Create budget" }));
    const { body } = hoisted.create.mock.calls[0][0];
    expect(body.spec.limit.action).toBe("allow");
    expect(body.spec.limit.blockAt).toBeUndefined();
  });

  it("takes the weekly or the daily period", () => {
    renderWizard();
    type("Name", "Daily cap");
    next();
    type("Amount", "3");
    fireEvent.click(screen.getByRole("button", { name: "Daily" }));
    fireEvent.click(screen.getByRole("button", { name: "Create budget" }));
    expect(hoisted.create.mock.calls[0][0].body.spec.limit.period).toBe("day");
  });

  it("keeps several CEL expressions as alternatives in one filter", () => {
    renderWizard();
    type("Name", "Two paths");
    next();
    type("Amount", "50");
    fireEvent.click(screen.getByText("Add filter"));
    // The label sits on the type's field; the menu opens from the combobox inside it.
    expect(
      within(screen.getByLabelText("Filter 1 type")).getByRole("combobox"),
    ).toBeInTheDocument();
    openSelect("Filter 1 type");
    fireEvent.click(screen.getByRole("option", { name: "Custom attribute" }));
    const box = () =>
      screen.getByRole("combobox", { name: "Filter 1 expressions" });
    for (const expr of [
      "request.Path.startsWith('/lt-mini/')",
      "request.Path.startsWith('/lt-claude/')",
    ]) {
      fireEvent.change(box(), { target: { value: expr } });
      fireEvent.keyDown(box(), { key: "Enter" });
    }
    fireEvent.click(screen.getByRole("button", { name: "Create budget" }));

    const { body } = hoisted.create.mock.calls[0][0];
    expect(body.spec.filters).toHaveLength(1);
    expect(body.spec.filters[0]).toEqual({
      type: "attribute",
      expression:
        "(request.Path.startsWith('/lt-mini/')) || (request.Path.startsWith('/lt-claude/'))",
    });
  });

  it("wants a notification channel when there are warnings", async () => {
    renderWizard();
    type("Name", "With alerts");
    next();
    type("Amount", "50");
    fireEvent.click(screen.getByText("Alerts and exemptions"));
    const warn = screen.getByLabelText("Warn at");
    fireEvent.change(warn, { target: { value: "80" } });
    fireEvent.keyDown(warn, { key: "Enter" });
    fireEvent.click(screen.getByRole("button", { name: "Create budget" }));
    expect(hoisted.create).not.toHaveBeenCalled();
    expect(
      await screen.findByText(/Choose where warnings go/),
    ).toBeInTheDocument();
  });

  it("takes a warning and the channel it goes to", async () => {
    renderWizard();
    type("Name", "With alerts");
    next();
    type("Amount", "50");
    fireEvent.click(screen.getByText("Alerts and exemptions"));
    const warn = screen.getByLabelText("Warn at");
    fireEvent.change(warn, { target: { value: "80" } });
    fireEvent.keyDown(warn, { key: "Enter" });
    fireEvent.mouseDown(screen.getByLabelText("Notification channels"));
    fireEvent.click(
      await screen.findByRole("option", { name: "Finance alerts" }),
    );
    fireEvent.click(screen.getByRole("button", { name: "Create budget" }));
    await waitFor(() => expect(hoisted.create).toHaveBeenCalledTimes(1));
    expect(hoisted.create.mock.calls[0][0].body.spec.warnings).toEqual({
      thresholds: [80],
      channels: ["finance-alerts"],
    });
  });

  it("adds no channel without events:read, and says why", () => {
    hoisted.scopes = [];
    renderWizard();
    type("Name", "With alerts");
    next();
    fireEvent.click(screen.getByText("Alerts and exemptions"));
    expect(screen.getByRole("alert")).toHaveTextContent(
      "Needs permission to view notification channels.",
    );
    fireEvent.mouseDown(screen.getByLabelText("Notification channels"));
    expect(screen.queryByRole("option")).not.toBeInTheDocument();
  });

  it("shows no permission warning with events:read", () => {
    renderWizard();
    type("Name", "With alerts");
    next();
    fireEvent.click(screen.getByText("Alerts and exemptions"));
    expect(
      screen.queryByText("Needs permission to view notification channels."),
    ).not.toBeInTheDocument();
  });

  it("offers every type for an exemption, an LLM provider among them", async () => {
    renderWizard();
    type("Name", "With exemption");
    next();
    fireEvent.click(screen.getByText("Alerts and exemptions"));
    fireEvent.click(screen.getByText("Add exemption"));
    for (const t of [
      "LLM provider",
      "Project",
      "Agent",
      "API key",
      "Custom attribute",
    ]) {
      expect(
        await screen.findByRole("menuitem", { name: t }),
      ).toBeInTheDocument();
    }
    fireEvent.click(screen.getByRole("menuitem", { name: "LLM provider" }));
    expect(
      await screen.findByLabelText("Exemption 1 type"),
    ).toBeInTheDocument();
  });
});

describe("BudgetWizard (edit)", () => {
  const stored: Budget = {
    apiVersion: "acp.choreolabs.com/v1",
    kind: "Budget",
    metadata: { name: "org-monthly", labels: ["finance"] },
    spec: {
      displayName: "Organization monthly ceiling",
      description: "Keeps spend within the allocation",
      status: "active",
      limit: {
        amount: "1500.00",
        period: "month",
        action: "block",
        blockAt: 95,
      },
      filters: [],
      exemptions: [],
      warnings: { thresholds: [75, 90], channels: ["finance-alerts"] },
    },
    status: {
      createdAt: "2026-11-01T00:00:00Z",
      updatedAt: "2026-11-01T00:00:00Z",
    },
  };

  it("opens with the stored values", async () => {
    hoisted.existing.data = stored;
    renderWizard({ budgetName: "org-monthly" });
    expect(
      screen.getByRole("heading", {
        name: /Edit Organization monthly ceiling/,
      }),
    ).toBeInTheDocument();
    expect(await screen.findByLabelText("Name")).toHaveValue(
      "Organization monthly ceiling",
    );
    expect(screen.getByLabelText("Description (optional)")).toHaveValue(
      "Keeps spend within the allocation",
    );
  });

  it("shows the handle, which cannot be changed", async () => {
    hoisted.existing.data = stored;
    renderWizard({ budgetName: "org-monthly" });
    expect(await screen.findByLabelText("Handle")).toHaveValue("org-monthly");
    expect(screen.getByLabelText("Handle")).toBeDisabled();
    expect(
      screen.queryByRole("button", { name: "Edit handle" }),
    ).not.toBeInTheDocument();
  });

  it("still says when the period resets, and that it is fixed", async () => {
    hoisted.existing.data = stored;
    renderWizard({ budgetName: "org-monthly" });
    await screen.findByLabelText("Name");
    expect(screen.getByTestId("period-reset").textContent).toBe(
      "Resets on the 1st of each month at 00:00 UTC. Fixed once created.",
    );
  });

  it("keeps the channels a budget already has without events:read", async () => {
    hoisted.scopes = [];
    hoisted.existing.data = stored;
    renderWizard({ budgetName: "org-monthly" });
    type("Description (optional)", "Changed in a test");
    fireEvent.click(
      await screen.findByRole("button", { name: /Save changes/ }),
    );
    await waitFor(() => expect(hoisted.update).toHaveBeenCalledTimes(1));
    expect(hoisted.update.mock.calls[0][0].body.spec.warnings.channels).toEqual(
      ["finance-alerts"],
    );
  });

  it("shows a stored channel by its name, or by its handle when the list has none", async () => {
    hoisted.existing.data = {
      ...stored,
      spec: {
        ...stored.spec,
        warnings: {
          thresholds: [75],
          channels: ["finance-alerts", "retired-channel"],
        },
      },
    };
    renderWizard({ budgetName: "org-monthly" });
    expect(await screen.findByText("Finance alerts")).toBeInTheDocument();
    expect(screen.getByText("retired-channel")).toBeInTheDocument();
  });

  it("saves through update, with the budget's own name, not a new one", async () => {
    hoisted.existing.data = stored;
    const { onSaved } = renderWizard({ budgetName: "org-monthly" });
    type("Description (optional)", "Changed in a test");
    fireEvent.click(
      await screen.findByRole("button", { name: /Save changes/ }),
    );
    await waitFor(() => expect(hoisted.update).toHaveBeenCalledTimes(1));
    const { params, body } = hoisted.update.mock.calls[0][0];
    expect(params).toEqual({ orgName: "acme", budgetName: "org-monthly" });
    expect(body.metadata.name).toBe("org-monthly");
    expect(body.spec.description).toBe("Changed in a test");
    expect(body.spec.limit.blockAt).toBe(95);
    expect(hoisted.create).not.toHaveBeenCalled();
    hoisted.update.mock.calls[0][1].onSuccess({});
    expect(onSaved).toHaveBeenCalledWith("org-monthly");
  });

  it("points a server error at the row of the stored filter", async () => {
    hoisted.existing.data = {
      ...stored,
      spec: {
        ...stored.spec,
        filters: [
          { type: "apiKey", id: "key-1" },
          { type: "attribute", expression: "request.Path == '/a'" },
          { type: "apiKey", id: "key-2" },
        ],
      },
    };
    renderWizard({ budgetName: "org-monthly" });
    fireEvent.click(
      await screen.findByRole("button", { name: /Save changes/ }),
    );
    await waitFor(() => expect(hoisted.update).toHaveBeenCalledTimes(1));
    act(() =>
      hoisted.update.mock.calls[0][1].onError({
        body: {
          message: "Invalid expression",
          additionalData: { field: "spec.filters[1].expression" },
        },
      }),
    );
    expect(
      screen.getByRole("combobox", { name: "Filter 2 expressions" }),
    ).toHaveAttribute("aria-invalid", "true");
  });

  it("counts text typed and not yet entered as an unsaved change", async () => {
    hoisted.existing.data = {
      ...stored,
      spec: {
        ...stored.spec,
        exemptions: [
          { type: "attribute", expression: "request.Path == '/health'" },
        ],
      },
    };
    renderWizard({ budgetName: "org-monthly" });
    await screen.findByLabelText("Name");
    expect(hoisted.dirty).toBe(false);
    const box = screen.getByRole("combobox", {
      name: "Exemption 1 expressions",
    });
    fireEvent.change(box, { target: { value: "request.Path == '/x'" } });
    expect(hoisted.dirty).toBe(true);
    fireEvent.change(box, { target: { value: "" } });
    expect(hoisted.dirty).toBe(false);
  });

  it("shows a named spinner while the budget loads", () => {
    hoisted.existing = {
      data: undefined,
      isLoading: true,
      error: undefined,
      refetch: vi.fn(),
    };
    renderWizard({ budgetName: "org-monthly" });
    expect(
      screen.getByRole("progressbar", { name: "Loading budget" }),
    ).toBeInTheDocument();
  });

  it("says when there is no budget of that name", () => {
    hoisted.existing = {
      data: undefined,
      isLoading: false,
      error: { status: 404 },
      refetch: vi.fn(),
    };
    renderWizard({ budgetName: "gone" });
    expect(
      screen.getByText("There is no budget named gone"),
    ).toBeInTheDocument();
  });

  it("offers Retry when the budget could not be loaded", () => {
    hoisted.existing = {
      data: undefined,
      isLoading: false,
      error: new Error("boom"),
      refetch: vi.fn(),
    };
    renderWizard({ budgetName: "org-monthly" });
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    expect(hoisted.existing.refetch).toHaveBeenCalledTimes(1);
  });
});

describe("BudgetWizard (imported from a gateway)", () => {
  const imported: Budget = {
    apiVersion: "acp.choreolabs.com/v1",
    kind: "Budget",
    metadata: { name: "team-a", labels: ["finance"] },
    spec: {
      displayName: "Team A",
      description: "From the gateway",
      status: "active",
      limit: { amount: "500.00", period: "month", action: "block", blockAt: 90 },
      filters: [{ type: "project", id: "p1" }],
      exemptions: [{ type: "llmProvider", id: "openai-production" }],
      warnings: { thresholds: [80], channels: ["finance-alerts"] },
    },
    status: {
      createdAt: "2026-11-01T00:00:00Z",
      updatedAt: "2026-11-01T00:00:00Z",
      managed: {
        manager: "ai-gateway",
        managerDisplayName: "AI Gateway",
        managerActive: true,
        sourceLabel: "gw-1",
        editableFields: ["spec.displayName", "spec.description", "spec.warnings"],
      },
      gateways: [{ name: "gw-1", removed: false }],
    },
  };

  it("enables only display name, description and warnings when managed", async () => {
    hoisted.existing.data = imported;
    renderWizard({ budgetName: "team-a" });
    expect(await screen.findByLabelText("Name")).toBeEnabled();
    expect(screen.getByLabelText("Description (optional)")).toBeEnabled();
    expect(screen.getByLabelText("Notification channels")).toBeEnabled();
    expect(screen.getByLabelText("Labels")).toBeDisabled();
    expect(screen.getByLabelText("Amount")).toBeDisabled();
    expect(screen.getByLabelText("Block at")).toBeDisabled();
    expect(screen.getByRole("radio", { name: /Allow requests/ })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Add exemption" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Remove exemption 1" })).toBeDisabled();
    expect(
      screen.getByText(/Only the display name, description and\s+warnings can be changed here/),
    ).toBeInTheDocument();
  });

  it("saves an imported budget's display name", async () => {
    hoisted.existing.data = imported;
    renderWizard({ budgetName: "team-a" });
    type("Name", "Team A renamed");
    fireEvent.click(await screen.findByRole("button", { name: /Save changes/ }));
    await waitFor(() => expect(hoisted.update).toHaveBeenCalledTimes(1));
    const { body } = hoisted.update.mock.calls[0][0];
    expect(body.spec.displayName).toBe("Team A renamed");
    expect(body.spec.limit).toEqual(imported.spec.limit);
    expect(body.spec.filters).toEqual(imported.spec.filters);
    expect(body.spec.exemptions).toEqual(imported.spec.exemptions);
    expect(body.metadata.labels).toEqual(["finance"]);
  });

  const wizard = () => (
    <ThemeProvider theme={createTheme()}>
      <MemoryRouter>
        <BudgetWizard
          orgName="acme"
          budgetName="team-a"
          backHref="/budgets"
          backLabel="Back to budgets"
          onSaved={vi.fn()}
        />
      </MemoryRouter>
    </ThemeProvider>
  );

  it("sends the gateway's fields as last read when a gateway changed them during the edit", async () => {
    hoisted.existing.data = imported;
    const view = render(wizard());
    type("Description (optional)", "Mine");
    const changed: Budget = {
      ...imported,
      metadata: { name: "team-a", labels: ["ops"] },
      spec: {
        ...imported.spec,
        limit: { ...imported.spec.limit, amount: "400.00" },
        exemptions: [{ type: "project", id: "p2" }],
      },
    };
    hoisted.existing = { ...hoisted.existing, data: changed };
    view.rerender(wizard());
    expect(screen.getByLabelText("Description (optional)")).toHaveValue("Mine");
    expect(screen.getByLabelText("Amount")).toHaveValue("400.00");

    fireEvent.click(await screen.findByRole("button", { name: /Save changes/ }));

    await waitFor(() => expect(hoisted.update).toHaveBeenCalledTimes(1));
    const { body } = hoisted.update.mock.calls[0][0];
    expect(body.spec.description).toBe("Mine");
    expect(body.spec.limit).toEqual(changed.spec.limit);
    expect(body.spec.exemptions).toEqual(changed.spec.exemptions);
    expect(body.metadata.labels).toEqual(["ops"]);
  });

  // Saves the description and has it refused, as a gateway changed the budget; returns what
  // finishes the reload.
  const refusedSave = async () => {
    let finish: (result: { isError: boolean }) => void = () => {};
    hoisted.existing.refetch = vi.fn(
      () => new Promise<{ isError: boolean }>((resolve) => (finish = resolve)),
    );
    hoisted.existing.data = imported;
    renderWizard({ budgetName: "team-a" });
    type("Description (optional)", "Mine");
    fireEvent.click(await screen.findByRole("button", { name: /Save changes/ }));
    await waitFor(() => expect(hoisted.update).toHaveBeenCalledTimes(1));
    act(() =>
      hoisted.update.mock.calls[0][1].onError({
        status: 403,
        body: {
          code: "ARTIFACT_READ_ONLY",
          message: "spec.limit.amount is set on the budget's gateways and cannot be changed here",
          additionalData: { field: "spec.limit.amount" },
        },
      }),
    );
    expect(hoisted.existing.refetch).toHaveBeenCalledTimes(1);
    return (result: { isError: boolean }) => act(async () => finish(result));
  };

  it("reads the budget again, then asks to save again, when a gateway changed it", async () => {
    const finish = await refusedSave();
    expect(
      screen.queryByText(/changed on its gateway since you opened it/),
    ).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: /Save changes/ })).toBeDisabled();

    await finish({ isError: false });

    expect(
      screen.getByText(/It has been reloaded; save again/),
    ).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /Save changes/ })).toBeEnabled();
    expect(screen.getByLabelText("Amount")).not.toHaveAttribute("aria-invalid", "true");
    expect(screen.getByLabelText("Description (optional)")).toHaveValue("Mine");
  });

  it("says so when reading the budget again fails", async () => {
    const finish = await refusedSave();

    await finish({ isError: true });

    expect(screen.getByText(/Reload the page, then save again/)).toBeInTheDocument();
    expect(screen.queryByText(/It has been reloaded/)).not.toBeInTheDocument();
  });

  it("saves a gateway budget whose split adds an All row past the filter limit", async () => {
    hoisted.existing.data = {
      ...imported,
      spec: {
        ...imported.spec,
        limit: { ...imported.spec.limit, splitBy: { type: "agent" } },
        filters: Array.from({ length: 20 }, (_, i) => ({ type: "project" as const, id: `p${i}` })),
      },
    };
    renderWizard({ budgetName: "team-a" });
    type("Description (optional)", "Mine");

    fireEvent.click(await screen.findByRole("button", { name: /Save changes/ }));

    await waitFor(() => expect(hoisted.update).toHaveBeenCalledTimes(1));
    expect(hoisted.update.mock.calls[0][0].body.spec.filters).toHaveLength(20);
  });
});

describe("BudgetWizard input that must not be lost", () => {
  const toLimit = () => {
    renderWizard();
    type("Name", "Careful input");
    next();
    type("Amount", "50");
  };
  const enter = (el: HTMLElement, value: string) => {
    fireEvent.change(el, { target: { value } });
    fireEvent.keyDown(el, { key: "Enter" });
  };

  it("refuses a percentage that is not whole instead of reading 12.5 as 125", () => {
    toLimit();
    fireEvent.click(screen.getByText("Alerts and exemptions"));
    enter(screen.getByLabelText("Warn at"), "12.5");
    expect(screen.queryByText("125%")).not.toBeInTheDocument();
    expect(screen.getByLabelText("Warn at")).toHaveValue("12.5");
    expect(screen.getByLabelText("Warn at")).toHaveAttribute("aria-invalid", "true");
  });

  it("still accepts a percentage typed with its sign", () => {
    toLimit();
    fireEvent.click(screen.getByText("Alerts and exemptions"));
    enter(screen.getByLabelText("Warn at"), "85%");
    expect(screen.getByText("85%")).toBeInTheDocument();
  });

  it("does not create the budget while a typed warning percentage is refused, and keeps the text", () => {
    toLimit();
    fireEvent.click(screen.getByText("Alerts and exemptions"));
    const box = () => screen.getByLabelText("Warn at");
    fireEvent.change(box(), { target: { value: "12.5" } });
    fireEvent.blur(box());
    fireEvent.click(screen.getByRole("button", { name: "Create budget" }));
    expect(hoisted.create).not.toHaveBeenCalled();
    expect(box()).toHaveValue("12.5");
    expect(
      screen.getByText("Enter a whole percentage from 1 to 1000."),
    ).toBeInTheDocument();
  });

  it("creates the budget once the refused warning percentage is cleared", () => {
    toLimit();
    fireEvent.click(screen.getByText("Alerts and exemptions"));
    const box = () => screen.getByLabelText("Warn at");
    fireEvent.change(box(), { target: { value: "12.5" } });
    fireEvent.blur(box());
    fireEvent.change(box(), { target: { value: "" } });
    fireEvent.click(screen.getByRole("button", { name: "Create budget" }));
    expect(hoisted.create).toHaveBeenCalledTimes(1);
  });

  it("keeps a refused warning percentage and its reason when the step is left and come back", () => {
    toLimit();
    const open = () => {
      if (!screen.queryByLabelText("Warn at"))
        fireEvent.click(screen.getByText("Alerts and exemptions"));
    };
    open();
    fireEvent.change(screen.getByLabelText("Warn at"), { target: { value: "12.5" } });
    fireEvent.blur(screen.getByLabelText("Warn at"));
    fireEvent.click(screen.getByRole("button", { name: "Previous" }));
    next();
    open();
    expect(screen.getByLabelText("Warn at")).toHaveValue("12.5");
    expect(
      screen.getByText("Enter a whole percentage from 1 to 1000."),
    ).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Create budget" }));
    expect(hoisted.create).not.toHaveBeenCalled();
  });

  it("does not go on from Details while a typed label is refused, and goes on once it is cleared", () => {
    renderWizard();
    type("Name", "Careful input");
    const box = () => screen.getByLabelText("Labels");
    fireEvent.change(box(), { target: { value: "bad!" } });
    fireEvent.blur(box());
    next();
    expect(screen.queryByLabelText("Amount")).toBeNull();
    expect(box()).toHaveValue("bad!");
    expect(
      screen.getByText("Use one word: letters, digits, '.', '_' or '-'."),
    ).toBeInTheDocument();
    fireEvent.change(box(), { target: { value: "" } });
    next();
    expect(screen.getByLabelText("Amount")).toBeInTheDocument();
  });

  it("ignores edits made while the budget is being created, and takes them again after a failure", () => {
    toLimit();
    fireEvent.click(screen.getByRole("button", { name: "Create budget" }));
    expect(hoisted.create).toHaveBeenCalledTimes(1);
    type("Amount", "99");
    expect(screen.getByLabelText("Amount")).toHaveValue("50");
    act(() => hoisted.create.mock.calls[0][1].onError({ status: 500, body: { code: "X", message: "Server error" } }));
    type("Amount", "99");
    expect(screen.getByLabelText("Amount")).toHaveValue("99");
  });

  it("does not send a handle the server just refused again, even while the list is stale", () => {
    toLimit();
    fireEvent.click(screen.getByRole("button", { name: "Create budget" }));
    const first = hoisted.create.mock.calls[0][0].body.metadata.name;
    act(() => hoisted.create.mock.calls[0][1].onError({
        status: 409,
        body: {
          code: "BUDGET_ALREADY_EXISTS",
          message: "Budget already exists",
          additionalData: { field: "metadata.name" },
        },
      }));
    // The wizard goes back to the name, where the refusal shows; the user goes on again.
    next();
    fireEvent.click(screen.getByRole("button", { name: "Create budget" }));
    expect(hoisted.create).toHaveBeenCalledTimes(2);
    expect(hoisted.create.mock.calls[1][0].body.metadata.name).not.toBe(first);
  });

  it("counts a refused label or warning percentage as unsaved input, and not once it is cleared", () => {
    renderWizard();
    expect(hoisted.dirty).toBe(false);
    const labels = () => screen.getByLabelText("Labels");
    fireEvent.change(labels(), { target: { value: "bad!" } });
    fireEvent.blur(labels());
    expect(hoisted.dirty).toBe(true);
    fireEvent.change(labels(), { target: { value: "" } });
    expect(hoisted.dirty).toBe(false);
    type("Name", "Careful input");
    next();
    fireEvent.click(screen.getByText("Alerts and exemptions"));
    const warn = () => screen.getByLabelText("Warn at");
    fireEvent.change(warn(), { target: { value: "12.5" } });
    fireEvent.blur(warn());
    expect(hoisted.dirty).toBe(true);
    // With the name emptied again, the refused text alone is what counts.
    fireEvent.click(screen.getByRole("button", { name: "Previous" }));
    type("Name", "");
    expect(hoisted.dirty).toBe(true);
  });

  it("takes no text in the Warn at box while the budget is being created", () => {
    toLimit();
    fireEvent.click(screen.getByText("Alerts and exemptions"));
    fireEvent.click(screen.getByRole("button", { name: "Create budget" }));
    fireEvent.change(screen.getByLabelText("Warn at"), { target: { value: "80" } });
    expect(screen.getByLabelText("Warn at")).toHaveValue("");
  });

  it("shows progress on the Create button while the budget is being created", () => {
    toLimit();
    // The request is under way; a change makes the form read that again.
    hoisted.pending = true;
    type("Amount", "51");
    const button = screen.getByRole("button", { name: /Create budget/ });
    expect(button).toBeDisabled();
    expect(within(button).getByRole("progressbar")).toBeInTheDocument();
  });

  it("shows an example in the Block at field", () => {
    toLimit();
    expect(screen.getByLabelText("Block at")).toHaveAttribute("placeholder", "e.g. 100");
  });

  it("keeps the exemptions when an added filter counts the same traffic", () => {
    toLimit();
    fireEvent.click(screen.getByText("Alerts and exemptions"));
    fireEvent.click(screen.getByText("Add exemption"));
    fireEvent.click(screen.getByRole("menuitem", { name: "Custom attribute" }));
    enter(screen.getByRole("combobox", { name: "Exemption 1 expressions" }), "request.Path == '/sandbox'");
    expect(screen.getByText("request.Path == '/sandbox'")).toBeInTheDocument();
    fireEvent.click(screen.getByText("Add filter"));
    expect(screen.getByText("request.Path == '/sandbox'")).toBeInTheDocument();
  });

  it("does not create the budget while a typed expression is refused, and keeps the text", () => {
    toLimit();
    fireEvent.click(screen.getByText("Add filter"));
    openSelect("Filter 1 type");
    fireEvent.click(screen.getByRole("option", { name: "Custom attribute" }));
    const box = () => screen.getByRole("combobox", { name: "Filter 1 expressions" });
    enter(box(), "request.Path.startsWith('/a/')");
    const tooLong = "x".repeat(1100);
    fireEvent.change(box(), { target: { value: tooLong } });
    fireEvent.blur(box());
    fireEvent.click(screen.getByRole("button", { name: "Create budget" }));
    expect(hoisted.create).not.toHaveBeenCalled();
    expect(box()).toHaveValue(tooLong);
  });

  it("stays on the step, keeping a refused typed expression, when Previous is pressed", () => {
    toLimit();
    fireEvent.click(screen.getByText("Add filter"));
    openSelect("Filter 1 type");
    fireEvent.click(screen.getByRole("option", { name: "Custom attribute" }));
    const box = () => screen.getByRole("combobox", { name: "Filter 1 expressions" });
    const tooLong = "x".repeat(1100);
    fireEvent.change(box(), { target: { value: tooLong } });
    fireEvent.blur(box());
    fireEvent.click(screen.getByRole("button", { name: "Previous" }));
    expect(box()).toHaveValue(tooLong);
  });
});

describe("BudgetWizard review follow-ups", () => {
  const toLimit = () => {
    renderWizard();
    type("Name", "Follow ups");
    next();
    type("Amount", "50");
  };
  const warnAt = (value: string) => {
    toLimit();
    fireEvent.click(screen.getByText("Alerts and exemptions"));
    const box = screen.getByLabelText("Warn at");
    fireEvent.change(box, { target: { value } });
    fireEvent.keyDown(box, { key: "Enter" });
    return box;
  };

  it("refuses a percentage with a sign inside it instead of reading 1%2 as 12", () => {
    const box = warnAt("1%2");
    expect(screen.queryByText("12%")).not.toBeInTheDocument();
    expect(box).toHaveValue("1%2");
    expect(box).toHaveAttribute("aria-invalid", "true");
  });

  it("accepts a percentage with spaces around it", () => {
    warnAt(" 85% ");
    expect(screen.getByText("85%")).toBeInTheDocument();
  });

  it("says that some API keys could not be loaded even when others are listed", () => {
    const retry = vi.fn();
    hoisted.apiKeys = {
      keys: [{ providerId: "u1", key: { name: "team-alpha-key" } }],
      isLoading: false,
      failed: true,
      retry,
    };
    toLimit();
    fireEvent.click(screen.getByText("Add filter"));
    openSelect("Filter 1 type");
    fireEvent.click(screen.getByRole("option", { name: "API key" }));
    expect(screen.getByText("Couldn't load API keys.")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    expect(retry).toHaveBeenCalledTimes(1);
  });
});

describe("BudgetWizard (edit) when the budget is loaded again", () => {
  const stored = (spent: string, description: string): Budget => ({
    apiVersion: "acp.choreolabs.com/v1",
    kind: "Budget",
    metadata: { name: "org-monthly" },
    spec: {
      displayName: "Organization monthly",
      description,
      status: "active",
      limit: { amount: "1500.00", period: "month", action: "block", blockAt: 95 },
      filters: [],
      exemptions: [],
    },
    status: {
      currentPeriod: { periodStart: "2026-11-01", spent, unpricedRequests: 0 },
      createdAt: "2026-11-01T00:00:00Z",
      updatedAt: "2026-11-01T00:00:00Z",
    },
  });
  const wizard = () => (
    <ThemeProvider theme={createTheme()}>
      <MemoryRouter>
        <BudgetWizard
          orgName="acme"
          budgetName="org-monthly"
          backHref="/budgets"
          backLabel="Back to budgets"
          onSaved={vi.fn()}
        />
      </MemoryRouter>
    </ThemeProvider>
  );
  const description = () => screen.getByLabelText("Description (optional)");

  it("keeps what is being typed when spend moves", () => {
    hoisted.existing.data = stored("1.00", "As loaded");
    const view = render(wizard());
    type("Description (optional)", "My unsaved words");
    hoisted.existing = { ...hoisted.existing, data: stored("2.00", "As loaded") };
    view.rerender(wizard());
    expect(description()).toHaveValue("My unsaved words");
  });

  it("keeps text typed into an expression box and not yet entered", () => {
    const withExemption = stored("1.00", "As loaded");
    withExemption.spec.exemptions = [
      { type: "attribute", expression: "request.Path == '/health'" },
    ];
    hoisted.existing.data = withExemption;
    const view = render(wizard());
    const box = () =>
      screen.getByRole("combobox", { name: "Exemption 1 expressions" });
    fireEvent.change(box(), { target: { value: "request.Path == '/x'" } });
    // Someone else removed the exemption in the meantime.
    hoisted.existing = { ...hoisted.existing, data: stored("2.00", "As loaded") };
    view.rerender(wizard());
    expect(box()).toHaveValue("request.Path == '/x'");
  });

  it("keeps the form and what was typed when loading the budget again fails", () => {
    hoisted.existing.data = stored("1.00", "As loaded");
    const view = render(wizard());
    type("Description (optional)", "My unsaved words");
    hoisted.existing = { ...hoisted.existing, error: new Error("offline") };
    view.rerender(wizard());
    expect(description()).toHaveValue("My unsaved words");
  });

  it("shows another person's change while nothing has been typed", () => {
    hoisted.existing.data = stored("1.00", "As loaded");
    const view = render(wizard());
    hoisted.existing = { ...hoisted.existing, data: stored("1.00", "Changed elsewhere") };
    view.rerender(wizard());
    expect(description()).toHaveValue("Changed elsewhere");
  });
});

describe("BudgetWizard second review round", () => {
  const toLimit = () => {
    renderWizard();
    type("Name", "Second round");
    next();
    type("Amount", "50");
  };
  const extras = () =>
    fireEvent.click(screen.getByText("Alerts and exemptions"));
  const addExemption = (kind: string) => {
    fireEvent.click(screen.getByText("Add exemption"));
    fireEvent.click(screen.getByRole("menuitem", { name: kind }));
  };
  const expressions = (n: number) =>
    screen.getByRole("combobox", { name: `Exemption ${n} expressions` });
  const change = (el: HTMLElement, value: string) =>
    fireEvent.change(el, { target: { value } });
  const enter = (el: HTMLElement, value: string) => {
    change(el, value);
    fireEvent.keyDown(el, { key: "Enter" });
  };

  it("leaves the exemption rows alone when Remove is pressed while the budget is being created", () => {
    toLimit();
    extras();
    addExemption("Team");
    enter(expressions(1), "request.Path == '/a'");
    addExemption("User");
    enter(expressions(2), "request.Path == '/b'");
    fireEvent.click(screen.getByRole("button", { name: "Create budget" }));
    change(expressions(2), "typed while saving");
    fireEvent.click(screen.getByRole("button", { name: "Remove exemption 1" }));
    expect(expressions(1)).toHaveValue("");
    expect(expressions(2)).toHaveValue("typed while saving");
  });

  it("leaves the filter rows alone when Remove is pressed while the budget is being created", () => {
    toLimit();
    const box = (n: number) => screen.getByRole("combobox", { name: `Filter ${n} expressions` });
    for (const n of [1, 2]) {
      fireEvent.click(screen.getByText("Add filter"));
      openSelect(`Filter ${n} type`);
      fireEvent.click(screen.getByRole("option", { name: "Custom attribute" }));
      enter(box(n), `request.Path == '/${n}'`);
    }
    fireEvent.click(screen.getByRole("button", { name: "Create budget" }));
    change(box(2), "typed while saving");
    fireEvent.click(screen.getByRole("button", { name: "Remove filter 1" }));
    expect(box(1)).toHaveValue("");
    expect(box(2)).toHaveValue("typed while saving");
  });

  it("does not hand a removed row's pending text to the row that takes its place", () => {
    toLimit();
    extras();
    addExemption("Team");
    addExemption("User");
    change(expressions(1), "x".repeat(1100));
    fireEvent.blur(expressions(1));
    fireEvent.click(screen.getByRole("button", { name: "Remove exemption 1" }));
    expect(expressions(1)).toHaveValue("");
  });

  it("limits the description by characters, so emoji are not cut at half the length", () => {
    renderWizard();
    const field = screen.getByLabelText("Description (optional)");
    // The browser's own maxlength counts UTF-16 units; the field must not carry one.
    expect(field).not.toHaveAttribute("maxlength");
    type("Description (optional)", "😀".repeat(600));
    expect([...(field as HTMLTextAreaElement).value]).toHaveLength(600);
    type("Description (optional)", "a".repeat(1100));
    expect((field as HTMLTextAreaElement).value).toHaveLength(1023);
  });

  it("warns of a name another budget has, and still saves it under a free handle", () => {
    hoisted.budgets = [{ metadata: { name: "payments" }, spec: { displayName: "Payments" } }];
    try {
      renderWizard();
      type("Name", "payments");
      expect(screen.getByText("Another budget is also named payments.")).toBeInTheDocument();
      next();
      type("Amount", "50");
      fireEvent.click(screen.getByRole("button", { name: "Create budget" }));
      expect(hoisted.create).toHaveBeenCalledTimes(1);
      const sent = hoisted.create.mock.calls[0][0].body.metadata.name;
      expect(sent).toMatch(/^payments/);
      expect(sent).not.toBe("payments");
    } finally {
      hoisted.budgets = [];
    }
  });

  it("asks for the budget list again when the name is taken, so the next try gets a free handle", () => {
    toLimit();
    hoisted.budgetsRefetch.mockClear();
    fireEvent.click(screen.getByRole("button", { name: "Create budget" }));
    act(() =>
      hoisted.create.mock.calls[0][1].onError({
        status: 409,
        body: {
          code: "BUDGET_ALREADY_EXISTS",
          message: "Budget already exists",
          additionalData: { field: "metadata.name" },
        },
      }),
    );
    expect(hoisted.budgetsRefetch).toHaveBeenCalledTimes(1);
    expect(screen.getByText("Budget already exists")).toBeInTheDocument();
  });

  it("does not ask for the list again on another failure", () => {
    toLimit();
    hoisted.budgetsRefetch.mockClear();
    fireEvent.click(screen.getByRole("button", { name: "Create budget" }));
    act(() =>
      hoisted.create.mock.calls[0][1].onError({
        status: 400,
        body: {
          code: "VALIDATION_ERROR",
          message: "Amount is invalid",
          additionalData: { field: "spec.limit.amount" },
        },
      }),
    );
    expect(hoisted.budgetsRefetch).not.toHaveBeenCalled();
  });

  it("marks the row the server names when Save added a typed expression", () => {
    toLimit();
    extras();
    addExemption("Team");
    enter(expressions(1), "request.Path == '/a'");
    addExemption("User");
    enter(expressions(2), "request.Path == '/b'");
    change(expressions(1), "request.Path == '/typed'");
    fireEvent.click(screen.getByRole("button", { name: "Create budget" }));
    act(() =>
      hoisted.create.mock.calls[0][1].onError({
        body: {
          message: "Invalid expression",
          additionalData: { field: "spec.exemptions[2].expression" },
        },
      }),
    );
    expect(expressions(2)).toHaveAttribute("aria-invalid", "true");
  });

  it("adds a warning percentage typed and not entered when the box is left", () => {
    toLimit();
    extras();
    const box = screen.getByLabelText("Warn at");
    change(box, "80");
    fireEvent.blur(box);
    expect(screen.getByText("80%")).toBeInTheDocument();
  });

  it("adds a label typed and not entered when the box is left", () => {
    renderWizard();
    const box = screen.getByLabelText("Labels");
    change(box, "finance");
    fireEvent.blur(box);
    expect(screen.getByRole("button", { name: "finance" })).toBeInTheDocument();
  });

  it("lets two long expressions share an exemption row, which sends them apart", () => {
    toLimit();
    extras();
    addExemption("Custom attribute");
    enter(expressions(1), "a".repeat(600));
    enter(expressions(1), "b".repeat(600));
    expect(screen.getByText("b".repeat(600))).toBeInTheDocument();
  });

  it("names each value picker by its row", () => {
    toLimit();
    fireEvent.click(screen.getByText("Add filter"));
    expect(
      screen.getByRole("combobox", { name: "Filter 1 values" }),
    ).toBeInTheDocument();
  });

  it("offers an API key name two providers share once, naming both", async () => {
    hoisted.providers = [
      { id: "openai-production", uuid: "u1", name: "OpenAI Production" },
      { id: "anthropic", uuid: "u2", name: "Anthropic" },
    ];
    hoisted.apiKeys = {
      keys: [
        { providerId: "u1", key: { name: "finance" } },
        { providerId: "u2", key: { name: "finance" } },
      ],
      isLoading: false,
    };
    toLimit();
    fireEvent.click(screen.getByText("Add filter"));
    openSelect("Filter 1 type");
    fireEvent.click(screen.getByRole("option", { name: "API key" }));
    fireEvent.mouseDown(screen.getByRole("combobox", { name: "Filter 1 values" }));
    expect(
      await screen.findByRole("option", {
        name: "OpenAI Production, Anthropic / finance",
      }),
    ).toBeInTheDocument();
    expect(screen.getAllByRole("option", { name: /finance/ })).toHaveLength(1);
  });
});

describe("BudgetWizard typed conditions when others are removed", () => {
  const toLimit = () => {
    renderWizard();
    type("Name", "Removals");
    next();
    type("Amount", "50");
  };
  const extras = () =>
    fireEvent.click(screen.getByText("Alerts and exemptions"));
  const addExemption = (kind: string) => {
    fireEvent.click(screen.getByText("Add exemption"));
    fireEvent.click(screen.getByRole("menuitem", { name: kind }));
  };
  const exemption = (n: number) =>
    screen.getByRole("combobox", { name: `Exemption ${n} expressions` });
  const filter = (n: number) =>
    screen.getByRole("combobox", { name: `Filter ${n} expressions` });
  const change = (el: HTMLElement, value: string) =>
    fireEvent.change(el, { target: { value } });
  const enter = (el: HTMLElement, value: string) => {
    change(el, value);
    fireEvent.keyDown(el, { key: "Enter" });
  };
  const removeChip = (label: string) =>
    fireEvent.click(
      within(screen.getByRole("button", { name: label })).getByTestId(
        "CancelIcon",
      ),
    );
  const create = () =>
    fireEvent.click(screen.getByRole("button", { name: "Create budget" }));
  const tooLong = /at most 1024 characters\./;

  it("keeps the reason a typed condition is refused for when another condition of the row is removed", () => {
    toLimit();
    extras();
    addExemption("Custom attribute");
    enter(exemption(1), "request.Path == '/a'");
    change(exemption(1), "x".repeat(1100));
    fireEvent.blur(exemption(1));
    expect(screen.getByText(tooLong)).toBeInTheDocument();

    removeChip("request.Path == '/a'");

    expect(screen.getByText(tooLong)).toBeInTheDocument();
    expect(exemption(1)).toHaveAttribute("aria-invalid", "true");
    create();
    expect(hoisted.create).not.toHaveBeenCalled();
    expect(exemption(1)).toHaveFocus();
    expect(exemption(1)).toHaveValue("x".repeat(1100));
  });

  it("drops the reason, and adds the text, when removing a condition makes it fit", () => {
    toLimit();
    fireEvent.click(screen.getByText("Add filter"));
    openSelect("Filter 1 type");
    fireEvent.click(screen.getByRole("option", { name: "Custom attribute" }));
    enter(filter(1), "a".repeat(600));
    change(filter(1), "b".repeat(600));
    fireEvent.blur(filter(1));
    expect(screen.getByText(/together/)).toBeInTheDocument();

    removeChip("a".repeat(600));

    expect(screen.queryByText(/together/)).not.toBeInTheDocument();
    create();
    expect(hoisted.create).toHaveBeenCalledTimes(1);
    expect(JSON.stringify(hoisted.create.mock.calls[0][0].body.spec.filters)).toContain(
      "b".repeat(600),
    );
  });

  it("keeps what is typed in the other exemption rows when one is removed", () => {
    toLimit();
    extras();
    addExemption("Team");
    addExemption("User");
    addExemption("Custom attribute");
    change(exemption(1), "request.Path == '/a'");
    change(exemption(3), "request.Path == '/c'");

    fireEvent.click(screen.getByRole("button", { name: "Remove exemption 2" }));

    expect(exemption(1)).toHaveValue("request.Path == '/a'");
    expect(exemption(2)).toHaveValue("request.Path == '/c'");
  });

  it("keeps what is typed in the other filter rows when one is removed", () => {
    toLimit();
    for (const [n, kind] of [[1, "Team"], [2, "User"], [3, "Custom attribute"]] as const) {
      fireEvent.click(screen.getByText("Add filter"));
      openSelect(`Filter ${n} type`);
      fireEvent.click(screen.getByRole("option", { name: kind }));
    }
    change(filter(1), "request.Path == '/a'");
    change(filter(3), "request.Path == '/c'");

    fireEvent.click(screen.getByRole("button", { name: "Remove filter 2" }));

    expect(filter(1)).toHaveValue("request.Path == '/a'");
    expect(filter(2)).toHaveValue("request.Path == '/c'");
  });

  it("saves the text of the row that stays and not the text of the row that went", () => {
    toLimit();
    extras();
    addExemption("Team");
    addExemption("User");
    change(exemption(1), "request.Path == '/a'");
    change(exemption(2), "request.Path == '/b'");

    fireEvent.click(screen.getByRole("button", { name: "Remove exemption 2" }));
    create();

    expect(hoisted.create).toHaveBeenCalledTimes(1);
    const sent = JSON.stringify(hoisted.create.mock.calls[0][0].body.spec.exemptions);
    expect(sent).toContain("/a'");
    expect(sent).not.toContain("/b'");
  });
});
