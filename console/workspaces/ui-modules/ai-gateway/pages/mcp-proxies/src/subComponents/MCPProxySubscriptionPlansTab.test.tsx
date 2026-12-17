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
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import type { ReactNode } from "react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type {
  MCPProxy,
  ManagedStatus,
  MCPProxyPolicy,
  SubscriptionPlan,
} from "@agent-management-platform/types";
import {
  ATTACH_POLICIES_ENABLED,
  offeredFirst,
  MCPProxySubscriptionPlansTab,
  conditionsKnown,
  isAvailable,
  newlyUnavailable,
  nextExpiry,
  planOptions,
  samePlans,
  shortDate,
  stillMissing,
  togglePlan,
} from "./MCPProxySubscriptionPlansTab";
import { managedLockReason } from "@agent-management-platform/shared-component";

const state = vi.hoisted(() => ({
  canWrite: true,
  canReadPlans: true,
  plans: [] as SubscriptionPlan[],
  isLoading: false,
  error: null as unknown,
}));

vi.mock("@agent-management-platform/views", () => ({
  StateNotice: ({
    title,
    description,
    actions,
  }: {
    title: string;
    description: string;
    actions?: ReactNode;
  }) => (
    <div>
      <p>{title}</p>
      <p>{description}</p>
      {actions}
    </div>
  ),
}));
vi.mock("@agent-management-platform/feature-management", () => ({
  useResourceAccess: () => ({ canRead: true, canWrite: state.canWrite }),
  useFeatureAccess: (key: string) => (key === "subscription_plan_read" ? state.canReadPlans : false),
}));
vi.mock("@agent-management-platform/api-client", () => ({
  useListAllSubscriptionPlans: () => ({
    data: { list: state.plans, count: state.plans.length },
    isLoading: state.isLoading,
    error: state.error,
  }),
  extractServerErrorMessage: (e: unknown) => (e instanceof Error ? e.message : undefined),
}));

const plan = (
  id: string,
  displayName: string,
  extra: Partial<SubscriptionPlan> = {},
): SubscriptionPlan => ({
  id,
  displayName,
  status: "ACTIVE",
  conditions: [],
  deprecated: false,
  ...extra,
});

const proxy = (
  subscriptionPlans?: string[],
  policies: MCPProxyPolicy[] = [],
): MCPProxy =>
  ({
    id: "weather",
    name: "Weather",
    version: "v1",
    subscriptionPlans,
    endpoints: [{ id: "main", policies }, { id: "eu", policies }],
  }) as unknown as MCPProxy;

const toolLimit = [{ type: "tool-call-count", params: {} }] as SubscriptionPlan["conditions"];
const allPolicies: MCPProxyPolicy[] = [
  { name: "subscription-validation", version: "v2" },
  { name: "subscription-tool-ratelimit", version: "v1" },
];

// Attaching is on here, as it will be once ATTACH_POLICIES_ENABLED is; "with attaching off"
// checks the default.
const renderTab = (p: MCPProxy, onSave = vi.fn(), attachPolicies = true) =>
  render(
    <MemoryRouter>
      <MCPProxySubscriptionPlansTab
        attachPolicies={attachPolicies}
        isSaving={false}
        onSave={onSave}
        orgName="default"
        proxy={p}
      />
    </MemoryRouter>,
  );

describe("plan helpers", () => {
  it("offers active plans, and keeps selected ones whatever their status", () => {
    const plans = [
      plan("gold", "Gold"),
      plan("old", "Old", { status: "INACTIVE" }),
      plan("kept", "Kept", { status: "INACTIVE" }),
    ];
    expect(planOptions(plans, ["kept", "gone"]).map((o) => o.id)).toEqual(["gold", "kept", "gone"]);
  });

  it("leaves out a deprecated plan unless it is selected", () => {
    const plans = [
      plan("gold", "Gold"),
      plan("retired", "Retired", { deprecated: true }),
      plan("offered", "Offered", { deprecated: true }),
    ];
    const options = planOptions(plans, ["offered"]);
    expect(options.map((o) => o.id)).toEqual(["gold", "offered"]);
    expect(options.find((o) => o.id === "offered")?.deprecated).toBe(true);
  });

  it("drops a deprecated or inactive plan once it is unticked, and only active plans are available", () => {
    const plans = [
      plan("gold", "Gold"),
      plan("retired", "Retired", { deprecated: true }),
      plan("old", "Old", { status: "INACTIVE" }),
    ];
    expect(planOptions(plans, ["retired", "old"]).map((o) => o.id)).toEqual([
      "gold",
      "retired",
      "old",
    ]);
    expect(planOptions(plans, []).map((o) => o.id)).toEqual(["gold"]);
    const [gold, retired, old] = planOptions(plans, ["retired", "old"]);
    expect([gold, retired, old].map(isAvailable)).toEqual([true, false, false]);
  });

  it("compares and toggles plans", () => {
    expect(samePlans(["a", "b"], ["b", "a"])).toBe(true);
    expect(samePlans([], ["a"])).toBe(false);
    expect(togglePlan(["a"], "b")).toEqual(["a", "b"]);
    expect(togglePlan(["a", "b"], "a")).toEqual(["b"]);
  });
});

/** Unticks an offered plan that can't be offered anew: confirms the dialog, which names why. */
const confirmRemoval = async (card: HTMLElement, why: RegExp) => {
  fireEvent.click(card);
  const dialog = screen.getByRole("dialog", { name: "Remove this plan?" });
  expect(dialog).toHaveTextContent(why);
  expect(dialog).toHaveTextContent("Until you save, Discard brings it back.");
  fireEvent.click(within(dialog).getByRole("button", { name: "Remove" }));
  await waitFor(() =>
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument(),
  );
};

describe("MCPProxySubscriptionPlansTab", () => {
  beforeEach(() => {
    state.canWrite = true;
    state.canReadPlans = true;
    state.isLoading = false;
    state.error = null;
    state.plans = [
      plan("gold", "Gold", {
        description: "For production agents",
        expiryTime: "2030-01-01T00:00:00Z",
        conditions: toolLimit,
      }),
      plan("silver", "Silver", { conditions: toolLimit }),
    ];
  });

  it("shows each plan as a checkbox card: name, expiry date when set, then description", () => {
    renderTab(proxy(["gold"], allPolicies));
    const gold = screen.getByRole("checkbox", { name: "Gold" });
    expect(gold).toHaveAttribute("aria-checked", "true");
    expect(
      within(gold).getByText(`Expires ${shortDate("2030-01-01T00:00:00Z")}`),
    ).toBeInTheDocument();
    expect(within(gold).getByText("For production agents")).toBeInTheDocument();
    const silver = screen.getByRole("checkbox", { name: "Silver" });
    expect(silver).toHaveAttribute("aria-checked", "false");
    expect(within(silver).queryByText(/Expires/)).not.toBeInTheDocument();
  });

  it("marks an offered deprecated plan with a status chip; unticked, it stays greyed out", async () => {
    state.plans = [
      ...state.plans,
      plan("retired", "Retired", { deprecated: true }),
    ];
    renderTab(proxy(["retired"], allPolicies));
    const retired = screen.getByRole("checkbox", { name: "Retired" });
    expect(retired).toHaveAttribute("aria-checked", "true");
    const chip = within(retired)
      .getByText("Deprecated")
      .closest(".MuiChip-root") as HTMLElement;
    expect(chip).toHaveClass("MuiChip-colorError");
    expect(chip.querySelector("svg")).toBeNull();
    await confirmRemoval(
      retired,
      /“Retired” is deprecated\. If you remove it and save, you can’t offer it on this MCP proxy/,
    );
    // Still listed, unticked and unselectable, until the removal is saved.
    const after = screen.getByRole("checkbox", { name: "Retired" });
    expect(after).toHaveAttribute("aria-checked", "false");
    expect(after).toHaveAttribute("aria-disabled", "true");
    fireEvent.click(after);
    expect(after).toHaveAttribute("aria-checked", "false");
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });

  it("keeps a closed plan ticked if its removal is cancelled; Discard undoes a removal", async () => {
    state.plans = [
      ...state.plans,
      plan("retired", "Retired", { deprecated: true }),
    ];
    renderTab(proxy(["retired"], allPolicies), vi.fn(), false);
    fireEvent.click(screen.getByRole("checkbox", { name: "Retired" }));
    fireEvent.click(
      within(
        screen.getByRole("dialog", { name: "Remove this plan?" }),
      ).getByRole("button", {
        name: "Cancel",
      }),
    );
    await waitFor(() =>
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument(),
    );
    expect(screen.getByRole("checkbox", { name: "Retired" })).toHaveAttribute(
      "aria-checked",
      "true",
    );
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();

    await confirmRemoval(
      screen.getByRole("checkbox", { name: "Retired" }),
      /is deprecated/,
    );
    expect(screen.getByRole("button", { name: "Save" })).toBeEnabled();
    fireEvent.click(screen.getByRole("button", { name: "Discard" }));
    const back = screen.getByRole("checkbox", { name: "Retired" });
    expect(back).toHaveAttribute("aria-checked", "true");
    expect(back).toHaveAttribute("aria-disabled", "false");
  });

  it("saves the removal of an offered deprecated plan, after which it leaves the list", async () => {
    state.plans = [
      ...state.plans,
      plan("retired", "Retired", { deprecated: true }),
    ];
    const onSave = vi.fn().mockResolvedValue(undefined);
    const { rerender } = renderTab(
      proxy(["gold", "retired"], allPolicies),
      onSave,
      false,
    );
    await confirmRemoval(
      screen.getByRole("checkbox", { name: "Retired" }),
      /is deprecated/,
    );
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() =>
      expect(onSave).toHaveBeenCalledWith(["gold"], undefined),
    );
    // Saved: the proxy no longer offers it, and it can't be offered anew.
    rerender(
      <MemoryRouter>
        <MCPProxySubscriptionPlansTab
          attachPolicies={false}
          isSaving={false}
          onSave={onSave}
          orgName="default"
          proxy={proxy(["gold"], allPolicies)}
        />
      </MemoryRouter>,
    );
    expect(
      screen.queryByRole("checkbox", { name: "Retired" }),
    ).not.toBeInTheDocument();
  });

  it("saves another plan beside an offered deprecated one, which stays greyed out once unticked", async () => {
    state.plans = [
      ...state.plans,
      plan("retired", "Retired", { deprecated: true }),
    ];
    const onSave = vi.fn().mockResolvedValue(undefined);
    renderTab(proxy(["retired"], allPolicies), onSave);
    const save = screen.getByRole("button", { name: "Save" });
    const retired = screen.getByRole("checkbox", { name: /Retired/ });
    expect(retired).toHaveAttribute("aria-checked", "true");
    expect(retired).toHaveTextContent("Deprecated");

    fireEvent.click(screen.getByRole("checkbox", { name: "Gold" }));
    const dialog = screen.queryByRole("dialog");
    if (dialog) fireEvent.click(within(dialog).getByRole("button", { name: /skip/i }));
    expect(save).toBeEnabled();
    expect(screen.queryByText(/is deprecated/)).not.toBeInTheDocument();

    // Unticked, it stays greyed out until the removal is saved: it can't be offered anew.
    await confirmRemoval(retired, /is deprecated/);
    expect(screen.getByRole("checkbox", { name: /Retired/ })).toHaveAttribute(
      "aria-disabled",
      "true",
    );
  });

  it("with attaching off (the default), shows no warning and offers no attach", async () => {
    expect(ATTACH_POLICIES_ENABLED).toBe(false);
    render(
      <MemoryRouter>
        <MCPProxySubscriptionPlansTab
          isSaving={false}
          onSave={vi.fn()}
          orgName="default"
          proxy={proxy(["gold"])}
        />
      </MemoryRouter>,
    );
    expect(screen.queryByText(/not yet attached/)).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("checkbox", { name: /Silver/ }));
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });

  it("warns when an offered plan's policies are not attached", () => {
    renderTab(proxy(["gold"]));
    expect(
      screen.getByText(/not yet attached the following required policies/),
    ).toBeInTheDocument();
    expect(screen.getByText("subscription-validation v2")).toBeInTheDocument();
    expect(screen.getByText("subscription-tool-ratelimit v1")).toBeInTheDocument();
  });

  it("picking a plan offers its policies; attaching saves them on every endpoint", async () => {
    const onSave = vi.fn().mockResolvedValue(undefined);
    renderTab(proxy([]), onSave);
    fireEvent.click(screen.getByRole("checkbox", { name: "Silver" }));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText("Attach required policies?")).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "Attach policies" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(screen.queryByText(/not yet attached/)).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(onSave).toHaveBeenCalled());
    const [plans, endpoints] = onSave.mock.calls[0];
    expect(plans).toEqual(["silver"]);
    for (const ep of endpoints) {
      expect(ep.policies.map((p: MCPProxyPolicy) => `${p.name} ${p.version}`)).toEqual([
        "subscription-validation v2",
        "subscription-tool-ratelimit v1",
      ]);
    }
  });

  it("offers no attach while a selected plan is missing after a failed refetch", () => {
    // The list kept from before the failed refetch has Silver, not Bronze (which the proxy offers).
    state.plans = [plan("silver", "Silver", { conditions: toolLimit })];
    state.error = new Error("refetch failed");
    renderTab(proxy(["bronze"]));
    fireEvent.click(screen.getByRole("checkbox", { name: "Silver" }));
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Attach" })).not.toBeInTheDocument();
    expect(
      screen.getByText(/couldn.t be loaded, so the policies they need are unknown/),
    ).toBeInTheDocument();
  });

  it("the warning is hidden while the dialog is open and shows after skip", async () => {
    const onSave = vi.fn().mockResolvedValue(undefined);
    renderTab(proxy([]), onSave);
    fireEvent.click(screen.getByRole("checkbox", { name: "Silver" }));
    await screen.findByRole("dialog");
    // No warning behind the dialog while it is open.
    expect(screen.queryByText(/not yet attached/)).not.toBeInTheDocument();
    fireEvent.click(await screen.findByRole("button", { name: "Skip" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(screen.getByText(/not yet attached/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(onSave).toHaveBeenCalledWith(["silver"], undefined));
  });

  it("no popup when the policies are already attached", () => {
    renderTab(proxy([], allPolicies));
    fireEvent.click(screen.getByRole("checkbox", { name: "Silver" }));
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });

  it("shows why a save was refused", async () => {
    const onSave = vi.fn().mockRejectedValue(new Error('subscription plan "silver" is not active'));
    renderTab(proxy([], allPolicies), onSave);
    fireEvent.click(screen.getByRole("checkbox", { name: "Silver" }));
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText(/is not active/)).toBeInTheDocument();
  });

  it("discard puts back the offered plans", () => {
    renderTab(proxy(["gold"], allPolicies));
    fireEvent.click(screen.getByRole("checkbox", { name: "Gold" }));
    fireEvent.click(screen.getByRole("button", { name: "Discard" }));
    expect(screen.getByRole("checkbox", { name: "Gold" })).toHaveAttribute("aria-checked", "true");
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
  });

  it("without write access, shows only the offered plans", () => {
    state.canWrite = false;
    renderTab(proxy(["gold"], allPolicies));
    expect(screen.getByRole("checkbox", { name: "Gold" })).toBeInTheDocument();
    expect(screen.queryByRole("checkbox", { name: "Silver" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Save" })).not.toBeInTheDocument();
  });

  it("lists the offered plans first, and moves a plan up only once it is saved", () => {
    renderTab(proxy(["silver"]), vi.fn(), false);
    const names = () =>
      screen
        .getAllByRole("checkbox")
        .map((c) => c.getAttribute("aria-label") ?? c.textContent);
    const first = names()[0];
    expect(first).toMatch(/Silver/);
    const before = names();
    fireEvent.click(screen.getByRole("checkbox", { name: /Gold/ }));
    expect(names()).toEqual(before);
  });

  it("offeredFirst keeps each group's order", () => {
    const o = (id: string) => ({ id, displayName: id });
    expect(
      offeredFirst([o("a"), o("b"), o("c"), o("d")], ["d", "b"]).map(
        (x) => x.id,
      ),
    ).toEqual(["b", "d", "a", "c"]);
  });

  it("narrows the cards by name, description or id, keeping their order and ticks", () => {
    renderTab(proxy(["gold"], allPolicies), vi.fn(), false);
    const search = screen.getByPlaceholderText("Search plans");
    const cards = () =>
      screen.getAllByRole("checkbox").map((c) => c.getAttribute("aria-label"));
    expect(cards()).toEqual(["Gold", "Silver"]);
    fireEvent.change(search, { target: { value: "SILV" } });
    expect(cards()).toEqual(["Silver"]);
    fireEvent.change(search, { target: { value: "production" } });
    expect(cards()).toEqual(["Gold"]);
    expect(screen.getByRole("checkbox", { name: "Gold" })).toHaveAttribute(
      "aria-checked",
      "true",
    );
    // A tick made while searching is kept once the search is cleared.
    fireEvent.change(search, { target: { value: "silver" } });
    fireEvent.click(screen.getByRole("checkbox", { name: "Silver" }));
    fireEvent.change(search, { target: { value: "" } });
    expect(screen.getByRole("checkbox", { name: "Silver" })).toHaveAttribute(
      "aria-checked",
      "true",
    );
  });

  it("says when no plan matches the search, and clears it", () => {
    renderTab(proxy([], allPolicies), vi.fn(), false);
    fireEvent.change(screen.getByPlaceholderText("Search plans"), {
      target: { value: "nothing" },
    });
    expect(screen.getByText("No plans match your search")).toBeInTheDocument();
    expect(
      screen.queryByText("No active subscription plans"),
    ).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Clear search" }));
    expect(screen.getAllByRole("checkbox")).toHaveLength(2);
  });

  it("shows no search while there is nothing to search", () => {
    state.plans = [];
    renderTab(proxy([]));
    expect(
      screen.queryByPlaceholderText("Search plans"),
    ).not.toBeInTheDocument();
  });

  it("counts the ticked plans out of those listed, and the offered ones when read only", () => {
    renderTab(proxy(["gold"], allPolicies), vi.fn(), false);
    const summary = () => screen.getByTestId("offered-summary");
    expect(summary()).toHaveTextContent("1 of 2 plans offered");
    fireEvent.click(screen.getByRole("checkbox", { name: "Silver" }));
    expect(summary()).toHaveTextContent("2 of 2 plans offered");
    cleanup();
    state.canWrite = false;
    renderTab(proxy(["gold"], allPolicies));
    expect(summary()).toHaveTextContent(/^1 plan offered$/);
  });

  it("explains a Deprecated or Expired chip on hover, but not an Inactive one", async () => {
    const past = new Date(Date.now() - 60 * 60 * 1000).toISOString();
    state.plans = [
      ...state.plans,
      plan("retired", "Retired", { deprecated: true }),
      plan("lapsed", "Lapsed", { expiryTime: past }),
      plan("paused", "Paused", { status: "INACTIVE" }),
    ];
    renderTab(
      proxy(["retired", "lapsed", "paused"], allPolicies),
      vi.fn(),
      false,
    );
    const hover = async (card: string, chip: string) => {
      const el = within(screen.getByRole("checkbox", { name: card })).getByText(
        chip,
      );
      fireEvent.mouseOver(el);
      return el;
    };
    const retired = await hover("Retired", "Deprecated");
    expect(await screen.findByRole("tooltip")).toHaveTextContent(
      "This plan is deprecated. It keeps serving this MCP proxy’s subscribers, but once removed it can’t be offered again.",
    );
    fireEvent.mouseLeave(retired);
    await waitFor(() =>
      expect(screen.queryByRole("tooltip")).not.toBeInTheDocument(),
    );
    const lapsed = await hover("Lapsed", "Expired");
    expect(await screen.findByRole("tooltip")).toHaveTextContent(
      /^This plan has expired\./,
    );
    fireEvent.mouseLeave(lapsed);
    await waitFor(() =>
      expect(screen.queryByRole("tooltip")).not.toBeInTheDocument(),
    );
    await hover("Paused", "Inactive");
    expect(screen.queryByRole("tooltip")).not.toBeInTheDocument();
  });

  it("says when there is nothing to offer", () => {
    state.plans = [];
    renderTab(proxy([]));
    expect(screen.getByText("No active subscription plans")).toBeInTheDocument();
  });

  it("says a read-only viewer the server offers nothing", () => {
    state.plans = [];
    state.canWrite = false;
    renderTab(proxy([]));
    expect(screen.getByText("No plans offered")).toBeInTheDocument();
    expect(
      screen.getByText("This MCP proxy doesn't offer any subscription plans."),
    ).toBeInTheDocument();
  });

  it("shows placeholders while the plans load, and an error when they don't", () => {
    state.isLoading = true;
    const { container, unmount } = renderTab(proxy(["gold"]));
    expect(container.querySelectorAll(".MuiSkeleton-root")).toHaveLength(3);
    unmount();
    state.isLoading = false;
    state.error = new Error("down");
    renderTab(proxy(["gold"]));
    expect(screen.getByText(/Couldn.t load the subscription plans/)).toBeInTheDocument();
  });

  it("shows only the error, not the empty state, when the plans can't be read", () => {
    state.plans = [];
    state.error = new Error("down");
    renderTab(proxy([]));
    expect(
      screen.getByText(/Couldn.t load the subscription plans/),
    ).toBeInTheDocument();
    expect(
      screen.queryByText("No active subscription plans"),
    ).not.toBeInTheDocument();
  });

  it("marks an offered plan that has since been deactivated", () => {
    state.plans = [...state.plans, plan("paused", "Paused", { status: "INACTIVE" })];
    renderTab(proxy(["paused"], allPolicies));
    const paused = screen.getByRole("checkbox", { name: "Paused" });
    expect(within(paused).getByText("Inactive")).toBeInTheDocument();
  });

  it("marks an offered inactive plan Inactive; unticking it warns it needs activating", async () => {
    state.plans = [
      ...state.plans,
      plan("paused", "Paused", { status: "INACTIVE" }),
    ];
    renderTab(proxy(["paused"], allPolicies));
    const paused = screen.getByRole("checkbox", { name: "Paused" });
    expect(
      within(paused).getByText("Inactive").closest(".MuiChip-root"),
    ).toHaveClass("MuiChip-colorWarning");
    await confirmRemoval(
      paused,
      new RegExp(
        "“Paused” is inactive\\. If you remove it and save, you can’t offer it on this " +
          "MCP proxy again unless the plan is activated\\.",
      ),
    );
    expect(screen.getByRole("checkbox", { name: "Paused" })).toHaveAttribute(
      "aria-disabled",
      "true",
    );
  });

  it("treats an expired plan as inactive: not offered anew, Expired, greyed out once unticked", async () => {
    const past = new Date(Date.now() - 60 * 60 * 1000).toISOString();
    state.plans = [
      ...state.plans,
      plan("lapsed", "Lapsed", { expiryTime: past }),
      plan("ended", "Ended", { expiryTime: past }),
    ];
    renderTab(proxy(["lapsed"], allPolicies));
    expect(screen.queryByRole("checkbox", { name: "Ended" })).not.toBeInTheDocument();
    const lapsed = screen.getByRole("checkbox", { name: "Lapsed" });
    expect(
      within(lapsed).getByText("Expired").closest(".MuiChip-root"),
    ).toHaveClass("MuiChip-colorWarning");
    await confirmRemoval(
      lapsed,
      /“Lapsed” has expired\. If you remove it and save, you can’t/,
    );
    expect(screen.getByRole("checkbox", { name: "Lapsed" })).toHaveAttribute(
      "aria-disabled",
      "true",
    );
  });

  it("checks on hover whether a name or description is cut short", () => {
    renderTab(proxy(["gold"], allPolicies));
    const gold = screen.getByRole("checkbox", { name: "Gold" });
    fireEvent.mouseEnter(within(gold).getByText("Gold"));
    fireEvent.mouseEnter(within(gold).getByText("For production agents"));
    expect(gold).toBeInTheDocument();
  });
});

const managedByGateway: ManagedStatus = {
  manager: "ai-gateway",
  managerDisplayName: "AI Gateway",
  managerActive: true,
  sourceLabel: "gw-prod",
  editableFields: ["description"],
};

describe("MCPProxySubscriptionPlansTab of a managed proxy", () => {
  beforeEach(() => {
    state.canWrite = true;
    state.canReadPlans = true;
    state.isLoading = false;
    state.error = null;
    state.plans = [plan("gold", "Gold"), plan("silver", "Silver")];
  });

  it("shows only the offered plans, hides Save and says why", () => {
    renderTab({ ...proxy(["gold"]), managed: managedByGateway });
    fireEvent.click(screen.getByRole("checkbox", { name: "Gold" }));
    expect(screen.getByRole("checkbox", { name: "Gold" })).toHaveAttribute("aria-checked", "true");
    expect(screen.queryByRole("checkbox", { name: "Silver" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Save" })).not.toBeInTheDocument();
    expect(screen.getByText(managedLockReason(managedByGateway))).toBeInTheDocument();
  });

  it("is unchanged without managed", () => {
    renderTab(proxy(["gold"]));
    expect(screen.getByRole("checkbox", { name: "Silver" })).toBeEnabled();
    expect(screen.queryByText(/^Managed by/)).not.toBeInTheDocument();
  });
});

describe("plan expiry", () => {
  it("drops a plan that has expired by the given clock, and names the next expiry", () => {
    const at = Date.parse("2030-01-01T00:00:00Z");
    const plans = [
      plan("gold", "Gold", { expiryTime: "2030-01-01T00:00:00Z" }),
      plan("silver", "Silver", { expiryTime: "2031-01-01T00:00:00Z" }),
    ];
    expect(planOptions(plans, [], at - 1).map((o) => o.id)).toEqual(["gold", "silver"]);
    expect(planOptions(plans, [], at).map((o) => o.id)).toEqual(["silver"]);
    expect(planOptions(plans, ["gold"], at).map((o) => o.id)).toEqual(["gold", "silver"]);
    expect(nextExpiry(plans, at - 1)).toBe(at);
    expect(nextExpiry(plans, at)).toBe(Date.parse("2031-01-01T00:00:00Z"));
    expect(nextExpiry([plan("bronze", "Bronze")], at)).toBeUndefined();
  });

  it("refuses at save a plan ticked here that has expired since, but not one already offered", () => {
    const at = Date.parse("2030-01-01T00:00:00Z");
    const plans = [
      plan("gold", "Gold", { expiryTime: "2030-01-01T00:00:00Z" }),
      plan("silver", "Silver", { expiryTime: "2030-01-01T00:00:00Z" }),
    ];
    const options = planOptions(plans, ["gold", "silver"], at);
    expect(newlyUnavailable(["gold", "silver"], ["silver"], options, at - 1)).toEqual([]);
    expect(newlyUnavailable(["gold", "silver"], ["silver"], options, at).map((o) => o.id)).toEqual(["gold"]);
  });
});

describe("stillMissing", () => {
  it("keeps only the policies the current selection still lacks", () => {
    const missing = [{ name: "token-limit", version: "v1" }];
    expect(stillMissing({ name: "token-limit", version: "v1" }, missing)).toBe(true);
    expect(stillMissing({ name: "token-limit", version: "v2" }, missing)).toBe(false);
    expect(stillMissing({ name: "token-limit", version: "v1" }, [])).toBe(false);
  });
});

describe("conditionsKnown", () => {
  it("is false while a selected plan is missing from the plan list", () => {
    // Cached data from before a failed refetch, without the plan offered since.
    const cached: SubscriptionPlan[] = [
      { id: "gold", displayName: "Gold", status: "ACTIVE", conditions: [] } as unknown as SubscriptionPlan,
    ];
    const options = planOptions(cached, ["gold", "silver"]);
    expect(options.find((o) => o.id === "silver")?.unknown).toBe(true);
    expect(conditionsKnown(["gold", "silver"], options)).toBe(false);
    expect(conditionsKnown(["gold"], options)).toBe(true);
  });
});
