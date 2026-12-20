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
import { MemoryRouter, useLocation } from "react-router-dom";
import { ThemeProvider, createTheme } from "@wso2/oxygen-ui";
import { beforeEach, describe, expect, it, vi } from "vitest";

const hoisted = vi.hoisted(() => ({
  create: vi.fn(),
  navigate: vi.fn(),
  refetch: vi.fn(),
  budgetsRefetch: vi.fn(),
  pending: false,
  dirty: false,
  allowed: 0,
  budgets: [] as unknown[],
  destinations: {
    data: {
      destinations: [{ name: "Finance alerts", handle: "finance-alerts" }],
    } as unknown,
    isLoading: false,
    error: undefined as unknown,
  },
}));

vi.mock("@agent-management-platform/api-client", () => ({
  isNetworkError: (e: unknown) =>
    (e as { network?: boolean })?.network === true,
  useListAllBudgets: () => ({
    data: { budgets: hoisted.budgets },
    refetch: hoisted.budgetsRefetch,
  }),
  useListEventDestinations: () => ({
    ...hoisted.destinations,
    refetch: hoisted.refetch,
  }),
  useCreateBudget: () => ({
    mutate: hoisted.create,
    isPending: hoisted.pending,
  }),
  useTokenScopes: () => ({
    enforced: true,
    resolved: true,
    scopes: new Set(["acp:events:read"]),
  }),
}));
vi.mock(
  "@agent-management-platform/shared-component",
  async (importOriginal) => ({
    ...(await importOriginal<Record<string, unknown>>()),
    useUnsavedChangesGuard: (isDirty: boolean) => {
      hoisted.dirty = isDirty;
      return {
        allowNavigation: (go: () => void) => {
          hoisted.allowed += 1;
          go();
        },
      };
    },
  }),
);
vi.mock("react-router-dom", async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  useNavigate: () => hoisted.navigate,
}));

import { QuickBudgetDialog } from "./QuickBudgetDialog";

vi.setConfig({ testTimeout: 60_000 });

const Where = () => {
  const l = useLocation();
  return <span data-testid="where">{l.pathname}</span>;
};

const renderDialog = (
  props: Partial<React.ComponentProps<typeof QuickBudgetDialog>> = {},
) => {
  const onClose = vi.fn();
  render(
    <ThemeProvider theme={createTheme()}>
      <MemoryRouter initialEntries={["/org/acme/providers/azure-openai"]}>
        <QuickBudgetDialog
          onClose={onClose}
          orgName="acme"
          start={{ provider: "azure-openai-eu" }}
          kind="LLM provider"
          label="Azure OpenAI EU"
          createHref="/org/acme/budgets/create"
          viewHref={(n) => `/org/acme/budgets/${n}`}
          {...props}
        />
        <Where />
      </MemoryRouter>
    </ThemeProvider>,
  );
  return { onClose };
};

const type = (label: string | RegExp, value: string) =>
  fireEvent.change(screen.getByLabelText(label), { target: { value } });
const create = () =>
  fireEvent.click(screen.getByRole("button", { name: "Create budget" }));

beforeEach(() => {
  hoisted.create.mockClear();
  hoisted.navigate.mockClear();
  hoisted.refetch.mockClear();
  hoisted.budgetsRefetch.mockClear();
  hoisted.pending = false;
  hoisted.dirty = false;
  hoisted.allowed = 0;
  hoisted.budgets = [];
  hoisted.destinations = {
    data: {
      destinations: [{ name: "Finance alerts", handle: "finance-alerts" }],
    },
    isLoading: false,
    error: undefined,
  };
});

describe("QuickBudgetDialog", () => {
  it("shows the entity the budget is for and the defaults", () => {
    renderDialog();
    expect(
      screen.getByText("Add budget for Azure OpenAI EU"),
    ).toBeInTheDocument();
    expect(screen.getByText("LLM provider")).toBeInTheDocument();
    expect(
      screen.getByText("Refuse requests at the limit."),
    ).toBeInTheDocument();
    expect(screen.getByText("USD")).toBeInTheDocument();
    expect(screen.queryByText("Notification channels")).not.toBeInTheDocument();
    expect(
      screen.getByRole("link", { name: /Advanced create/ }),
    ).toHaveAttribute(
      "href",
      "/org/acme/budgets/create?provider=azure-openai-eu",
    );
  });

  it("explains Allow as warn-only", () => {
    renderDialog();
    fireEvent.click(screen.getByRole("button", { name: "Allow" }));
    expect(screen.getByText("Only warns.")).toBeInTheDocument();
  });

  it("asks for a name and an amount before creating", () => {
    renderDialog();
    create();
    expect(screen.getByText("Enter a name.")).toBeInTheDocument();
    expect(screen.getByText("Enter an amount.")).toBeInTheDocument();
    expect(screen.getByText("Fix the highlighted fields.")).toBeInTheDocument();
    expect(hoisted.create).not.toHaveBeenCalled();
  });

  it("rejects an amount with too many decimals", () => {
    renderDialog();
    type(/^Name/, "Finance monthly");
    type(/^Amount/, "12.345");
    create();
    expect(
      screen.getByText("Enter an amount above 0, up to 2 decimals."),
    ).toBeInTheDocument();
  });

  it("asks for the budget list again when the name is taken, so Retry gets a free handle", () => {
    renderDialog();
    type(/^Name/, "Finance monthly");
    type(/^Amount/, "500");
    create();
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
  });

  it("does not create the budget while a typed warning percentage is refused", () => {
    renderDialog();
    type(/^Name/, "Finance monthly");
    type(/^Amount/, "500");
    const box = () => screen.getByLabelText("Warn at");
    fireEvent.change(box(), { target: { value: "12.5" } });
    fireEvent.blur(box());
    create();
    expect(hoisted.create).not.toHaveBeenCalled();
    expect(box()).toHaveValue("12.5");
    expect(
      screen.getByText("Enter a whole percentage from 1 to 1000."),
    ).toBeInTheDocument();
  });

  it("does not open the full form while a typed warning percentage is refused", () => {
    renderDialog();
    const box = () => screen.getByLabelText("Warn at");
    fireEvent.change(box(), { target: { value: "12.5" } });
    fireEvent.blur(box());
    fireEvent.click(screen.getByRole("link", { name: /Advanced create/ }));
    expect(hoisted.navigate).not.toHaveBeenCalled();
    expect(hoisted.allowed).toBe(0);
    expect(box()).toHaveValue("12.5");
  });

  it("ignores edits made while the budget is being created, and takes them again after a failure", () => {
    renderDialog();
    type(/^Name/, "Finance monthly");
    type(/^Amount/, "500");
    create();
    type(/^Amount/, "900");
    expect(screen.getByLabelText(/^Amount/)).toHaveValue("500");
    act(() => hoisted.create.mock.calls[0][1].onError({ status: 500, body: { code: "X", message: "Server error" } }));
    type(/^Amount/, "900");
    expect(screen.getByLabelText(/^Amount/)).toHaveValue("900");
  });

  it("does not send a handle the server just refused again, even while the list is stale", () => {
    renderDialog();
    type(/^Name/, "Finance monthly");
    type(/^Amount/, "500");
    create();
    const first = hoisted.create.mock.calls[0][0].body.metadata.name;
    act(() => hoisted.create.mock.calls[0][1].onError({
        status: 409,
        body: {
          code: "BUDGET_ALREADY_EXISTS",
          message: "Budget already exists",
          additionalData: { field: "metadata.name" },
        },
      }));
    create();
    expect(hoisted.create).toHaveBeenCalledTimes(2);
    expect(hoisted.create.mock.calls[1][0].body.metadata.name).not.toBe(first);
  });

  it("tells assistive technology that Name and Amount are required, without an asterisk", () => {
    renderDialog();
    expect(screen.getByLabelText(/^Name/)).toBeRequired();
    expect(screen.getByLabelText(/^Amount/)).toBeRequired();
    expect(screen.queryByText("*")).toBeNull();
  });

  it("counts a refused warning percentage as unsaved input, and not once it is cleared", () => {
    renderDialog();
    expect(hoisted.dirty).toBe(false);
    const box = () => screen.getByLabelText("Warn at");
    fireEvent.change(box(), { target: { value: "12.5" } });
    fireEvent.blur(box());
    expect(hoisted.dirty).toBe(true);
    fireEvent.change(box(), { target: { value: "" } });
    expect(hoisted.dirty).toBe(false);
  });

  it("takes no text in the Warn at box while the budget is being created", () => {
    renderDialog();
    type(/^Name/, "Finance monthly");
    type(/^Amount/, "500");
    create();
    fireEvent.change(screen.getByLabelText("Warn at"), { target: { value: "80" } });
    expect(screen.getByLabelText("Warn at")).toHaveValue("");
  });

  it("shows progress on the Create button while the budget is being created", () => {
    hoisted.pending = true;
    renderDialog();
    const button = screen.getByRole("button", { name: /Create budget/ });
    expect(button).toBeDisabled();
    expect(within(button).getByRole("progressbar")).toBeInTheDocument();
  });

  it("warns of a name another budget already has, and still creates it", () => {
    hoisted.budgets = [
      {
        metadata: { name: "finance-monthly" },
        spec: { displayName: "Finance monthly" },
      },
    ];
    renderDialog();
    type(/^Name/, "finance Monthly");
    expect(
      screen.getByText("Another budget is also named finance Monthly."),
    ).toBeInTheDocument();
    type(/^Amount/, "500");
    create();
    expect(hoisted.create).toHaveBeenCalledTimes(1);
  });

  it("creates the budget with the entity filter, warnings and channel", () => {
    hoisted.budgets = [
      { metadata: { name: "finance-monthly" }, spec: { displayName: "Other" } },
    ];
    renderDialog();
    type(/^Name/, "Finance monthly");
    type(/^Amount/, "1500");
    const warn = screen.getByLabelText("Warn at");
    fireEvent.change(warn, { target: { value: "80" } });
    fireEvent.keyDown(warn, { key: "Enter" });
    fireEvent.change(screen.getByLabelText("Warn at"), {
      target: { value: "100" },
    });
    fireEvent.keyDown(screen.getByLabelText("Warn at"), { key: "Enter" });
    const channels = screen.getByLabelText("Notification channels");
    fireEvent.mouseDown(channels);
    fireEvent.click(screen.getByRole("option", { name: "Finance alerts" }));
    create();
    expect(hoisted.create).toHaveBeenCalledTimes(1);
    const [vars] = hoisted.create.mock.calls[0];
    expect(vars.params).toEqual({ orgName: "acme" });
    expect(vars.body.metadata.name).toBe("finance-monthly-2");
    expect(vars.body.spec).toMatchObject({
      displayName: "Finance monthly",
      limit: {
        amount: "1500.00",
        period: "month",
        action: "block",
        blockAt: 100,
      },
      filters: [{ type: "llmProvider", id: "azure-openai-eu" }],
      warnings: { thresholds: [80, 100], channels: ["finance-alerts"] },
    });
  });

  it("sends a week allow budget without blockAt", () => {
    renderDialog({ start: {} });
    type(/^Name/, "Marketing weekly");
    type(/^Amount/, "250.5");
    // The select shows the current period, "Monthly", as its value.
    fireEvent.mouseDown(screen.getByText("Monthly"));
    fireEvent.click(screen.getByRole("option", { name: "Weekly" }));
    fireEvent.click(screen.getByRole("button", { name: "Allow" }));
    create();
    const [vars] = hoisted.create.mock.calls[0];
    expect(vars.body.spec.limit).toEqual({
      amount: "250.50",
      period: "week",
      action: "allow",
    });
    expect(vars.body.spec.filters).toEqual([]);
    expect(vars.body.spec.warnings).toBeUndefined();
  });

  it("closes and opens the new budget after it is created", () => {
    const { onClose } = renderDialog();
    type(/^Name/, "Finance monthly");
    type(/^Amount/, "1500");
    create();
    const [, opts] = hoisted.create.mock.calls[0];
    opts.onSuccess({ metadata: { name: "finance-monthly" } });
    expect(onClose).toHaveBeenCalled();
    expect(hoisted.navigate).toHaveBeenCalledWith(
      "/org/acme/budgets/finance-monthly",
    );
  });

  it("shows a server error on the field it names", async () => {
    renderDialog();
    type(/^Name/, "Finance monthly");
    type(/^Amount/, "1500");
    create();
    const [, opts] = hoisted.create.mock.calls[0];
    opts.onError({
      body: {
        message: "Amount exceeds the organization limit.",
        additionalData: { field: "spec.limit.amount" },
      },
    });
    await waitFor(() =>
      expect(screen.getByLabelText(/^Amount/)).toHaveAccessibleDescription(
        "Amount exceeds the organization limit.",
      ),
    );
  });

  it("shows an error for a field the dialog lacks above the buttons", async () => {
    renderDialog();
    type(/^Name/, "Finance monthly");
    type(/^Amount/, "1500");
    create();
    const [, opts] = hoisted.create.mock.calls[0];
    opts.onError({ network: true });
    expect(
      await screen.findByText("Couldn't reach the server. Try again."),
    ).toBeInTheDocument();
    type(/^Name/, "Finance monthly 2");
    await waitFor(() =>
      expect(
        screen.queryByText("Couldn't reach the server. Try again."),
      ).not.toBeInTheDocument(),
    );
  });

  it("closes with Cancel and the close button", () => {
    const { onClose } = renderDialog();
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    fireEvent.click(screen.getByRole("button", { name: "Close" }));
    expect(onClose).toHaveBeenCalledTimes(2);
  });

  it("keeps typed input when Escape is pressed", () => {
    const { onClose } = renderDialog();
    fireEvent.keyDown(screen.getByRole("dialog"), { key: "Escape" });
    expect(onClose).toHaveBeenCalledTimes(1);
    type(/^Name/, "Finance monthly");
    fireEvent.keyDown(screen.getByRole("dialog"), { key: "Escape" });
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it("disables the buttons while the budget is being created", () => {
    hoisted.pending = true;
    renderDialog();
    expect(screen.getByRole("button", { name: "Cancel" })).toBeDisabled();
    expect(
      screen.getByRole("button", { name: "Create budget" }),
    ).toBeDisabled();
  });

  it("builds the project and agent filters from the start", () => {
    renderDialog({
      start: { project: "online-shop", agent: "online-shop/support-bot" },
      kind: "Agent",
      label: "support-bot",
    });
    expect(
      screen.getByRole("link", { name: /Advanced create/ }),
    ).toHaveAttribute(
      "href",
      "/org/acme/budgets/create?project=online-shop&agent=online-shop%2Fsupport-bot",
    );
    type(/^Name/, "Support bot");
    type(/^Amount/, "75");
    create();
    expect(hoisted.create.mock.calls[0][0].body.spec.filters).toHaveLength(2);
  });

  it("offers a retry when notification channels fail to load", () => {
    hoisted.destinations = {
      data: undefined,
      isLoading: false,
      error: new Error("boom"),
    };
    renderDialog();
    const warn = screen.getByLabelText("Warn at");
    fireEvent.change(warn, { target: { value: "90" } });
    fireEvent.keyDown(warn, { key: "Enter" });
    fireEvent.mouseDown(screen.getByLabelText("Notification channels"));
    fireEvent.mouseDown(screen.getByRole("button", { name: "Retry" }));
    expect(hoisted.refetch).toHaveBeenCalled();
  });
});

describe("QuickBudgetDialog while the budget is being created", () => {
  it("cannot be closed or carried over to the full form", () => {
    hoisted.pending = true;
    const { onClose } = renderDialog();
    expect(screen.getByRole("button", { name: "Close" })).toBeDisabled();
    fireEvent.keyDown(screen.getByRole("dialog"), { key: "Escape" });
    expect(onClose).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("link", { name: /Advanced create/ }));
    expect(screen.getByTestId("where")).toHaveTextContent("/org/acme/providers/azure-openai");
    expect(hoisted.navigate).not.toHaveBeenCalled();
    expect(hoisted.allowed).toBe(0);
  });
});

describe("QuickBudgetDialog typed input", () => {
  it("guards what was typed, and only that, against leaving the page", () => {
    renderDialog();
    expect(hoisted.dirty).toBe(false);
    type(/^Amount/, "10");
    expect(hoisted.dirty).toBe(true);
  });

  it("opens the new budget past the guard", () => {
    renderDialog();
    type(/^Name/, "Finance monthly");
    type(/^Amount/, "1500");
    create();
    hoisted.create.mock.calls[0][1].onSuccess({ metadata: { name: "finance-monthly" } });
    expect(hoisted.allowed).toBe(1);
    expect(hoisted.navigate).toHaveBeenCalledWith("/org/acme/budgets/finance-monthly");
  });

  it("takes the draft to the full form past the guard", () => {
    renderDialog();
    type(/^Name/, "Finance monthly");
    fireEvent.click(screen.getByRole("link", { name: /Advanced create/ }));
    expect(hoisted.allowed).toBe(1);
    const [to, options] = hoisted.navigate.mock.calls[0];
    expect(to).toContain("/org/acme/budgets/create");
    expect(options.state.draft.displayName).toBe("Finance monthly");
  });

  it("drops the channels with the last warning, which hides their picker", async () => {
    renderDialog();
    type(/^Name/, "Finance monthly");
    type(/^Amount/, "1500");
    const warn = screen.getByLabelText("Warn at");
    fireEvent.change(warn, { target: { value: "80" } });
    fireEvent.keyDown(warn, { key: "Enter" });
    fireEvent.mouseDown(screen.getByLabelText("Notification channels"));
    fireEvent.click(await screen.findByRole("option", { name: "Finance alerts" }));
    fireEvent.keyDown(screen.getByLabelText("Notification channels"), { key: "Escape" });
    fireEvent.click(
      within(screen.getByRole("button", { name: "80%" })).getByTestId("CancelIcon"),
    );
    create();
    expect(hoisted.create).toHaveBeenCalledTimes(1);
    expect(hoisted.create.mock.calls[0][0].body.spec.warnings).toBeUndefined();
  });
});
