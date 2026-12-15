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

import { fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";
import type { ListingPlanOption } from "../listing";
import { ListingPlansTab } from "./ListingPlansTab";

vi.mock("@agent-management-platform/views", () => ({
  StateNotice: ({
    title,
    description,
    actions,
  }: {
    title: string;
    description: string;
    actions?: React.ReactNode;
  }) => (
    <div>
      <p>{title}</p>
      <p>{description}</p>
      {actions}
    </div>
  ),
}));

const options: ListingPlanOption[] = [
  { id: "gold", displayName: "Gold", usable: true },
  { id: "silver", displayName: "Silver", usable: true },
  { id: "old", displayName: "Old", usable: false, problem: "Deprecated" },
];

const renderTab = (
  props: Partial<React.ComponentProps<typeof ListingPlansTab>>,
) =>
  render(
    <MemoryRouter>
      <ListingPlansTab options={options} selected={[]} {...props} />
    </MemoryRouter>,
  );

describe("ListingPlansTab", () => {
  it("ticks and unticks plans", () => {
    const onChange = vi.fn();
    renderTab({ selected: ["gold"], onChange });
    expect(screen.getByRole("checkbox", { name: "Gold" })).toHaveAttribute(
      "aria-checked",
      "true",
    );
    fireEvent.click(screen.getByRole("checkbox", { name: "Silver" }));
    expect(onChange).toHaveBeenLastCalledWith(["gold", "silver"]);
    fireEvent.click(screen.getByRole("checkbox", { name: "Gold" }));
    expect(onChange).toHaveBeenLastCalledWith([]);
  });

  it("lets a retired plan be unticked, never ticked", () => {
    const onChange = vi.fn();
    const { unmount } = renderTab({ selected: ["gold"], onChange });
    expect(screen.getByRole("checkbox", { name: "Old" })).toHaveAttribute("aria-disabled", "true");
    expect(screen.getByText(/of 2 plans selected/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("checkbox", { name: "Old" }));
    expect(onChange).not.toHaveBeenCalled();
    unmount();
    renderTab({ selected: ["gold", "old"], onChange });
    expect(screen.getByText(/^Old is deprecated, .* must be cleared/)).toBeInTheDocument();
    expect(screen.getByText(/of 3 plans selected/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("checkbox", { name: "Old" }));
    expect(onChange).toHaveBeenLastCalledWith(["gold"]);
  });

  it("says on the published version why a plan can't be offered any more", () => {
    renderTab({ selected: ["old"] });
    expect(screen.getByRole("checkbox", { name: "Old" })).toBeInTheDocument();
    expect(screen.getByText("Deprecated")).toBeInTheDocument();
  });

  it("counts the picked plans, selects or clears every usable one, and shows what each plan is", () => {
    const onChange = vi.fn();
    const described: ListingPlanOption[] = [
      { ...options[0], description: "For partners", expiryTime: "2999-01-01T00:00:00Z" },
      options[1],
      options[2],
    ];
    const { unmount } = renderTab({ options: described, selected: ["gold"], onChange });
    expect(screen.getByText(/of 2 plans selected/)).toBeInTheDocument();
    expect(screen.getByText("For partners")).toBeInTheDocument();
    expect(screen.getByText(/^Expires /)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Select all" }));
    expect(onChange).toHaveBeenLastCalledWith(["gold", "silver"]);
    unmount();
    renderTab({ options: described, selected: ["gold", "silver"], onChange });
    fireEvent.click(screen.getByRole("button", { name: "Clear all" }));
    expect(onChange).toHaveBeenLastCalledWith([]);
  });

  it("warns when the draft drops a plan the live listing offers, and lists saved plans first", () => {
    renderTab({ selected: ["gold"], onChange: vi.fn(), livePlans: [options[1]], savedPlans: ["silver"] });
    expect(
      screen.getByText(/The live listing offers Silver, which this draft does not select/),
    ).toBeInTheDocument();
    expect(screen.getAllByRole("checkbox").map((c) => c.getAttribute("aria-label"))).toEqual(["Silver", "Gold", "Old"]);
  });

  it("warns when the proxy no longer offers a live plan, also with no plan left to pick", () => {
    const gone: ListingPlanOption = {
      id: "gone", displayName: "Gone", usable: false, problem: "Not offered", notOffered: true,
    };
    const { unmount } = renderTab({ selected: ["gold"], onChange: vi.fn(), livePlans: [gone] });
    expect(screen.getByText(/The live listing offers Gone/)).toBeInTheDocument();
    unmount();
    renderTab({ options: [], selected: [], onChange: vi.fn(), livePlans: [gone] });
    expect(screen.getByText(/The live listing offers Gone/)).toBeInTheDocument();
    expect(screen.getByText("This MCP proxy offers no subscription plans")).toBeInTheDocument();
  });

  it("doesn't warn about a live plan that was deleted", () => {
    const deleted: ListingPlanOption = {
      id: "gone", displayName: "gone", usable: false, problem: "Deleted",
    };
    renderTab({ selected: ["gold"], onChange: vi.fn(), livePlans: [deleted] });
    expect(screen.queryByText(/The live listing offers/)).not.toBeInTheDocument();
  });

  it("lists a published plan that is inactive first, also when it is deprecated", () => {
    const both = { ...options[2], id: "both", displayName: "Both", inactive: true };
    renderTab({ options: [...options, both], selected: ["gold", "old", "both"] });
    expect(
      screen.getAllByRole("checkbox").map((c) => c.getAttribute("aria-label")),
    ).toEqual(["Both", "Gold", "Old"]);
  });

  it("names a ticked plan the live listing offers but a publish would refuse", () => {
    renderTab({ selected: ["old"], onChange: vi.fn(), livePlans: [options[2]] });
    expect(screen.getByText(/^Old is deprecated, .* must be cleared/)).toBeInTheDocument();
  });

  it("points to the proxy's plans when it offers none", () => {
    renderTab({
      options: [],
      onChange: vi.fn(),
      serverPlansHref: "/mcp/x?tab=subscription-plans",
    });
    expect(
      screen.getByText("This MCP proxy offers no subscription plans"),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("link", { name: "Go to the proxy's plans" }),
    ).toHaveAttribute("href", "/mcp/x?tab=subscription-plans");
  });

  it("shows only the listing's plans when read only", () => {
    renderTab({ selected: ["silver"] });
    expect(
      screen.queryByRole("checkbox", { name: "Gold" }),
    ).not.toBeInTheDocument();
    expect(screen.getByRole("checkbox", { name: "Silver" })).toHaveAttribute(
      "aria-disabled",
      "true",
    );
    expect(screen.getByText(/plan published/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Select all" })).not.toBeInTheDocument();
    renderTab({ selected: [] });
    expect(screen.getByText("This listing has no subscription plans")).toBeInTheDocument();
  });
});
