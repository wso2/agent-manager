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

import { render, screen } from "@testing-library/react";
import { ThemeProvider, createTheme } from "@wso2/oxygen-ui";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { CostByGroup } from "@agent-management-platform/types";

vi.setConfig({ testTimeout: 60_000 });

const hoisted = vi.hoisted(() => ({
  state: { data: undefined as unknown, isLoading: false, error: undefined as unknown },
  useCosts: vi.fn(),
}));

vi.mock("@agent-management-platform/api-client", () => ({
  useCosts: (...args: unknown[]) => {
    hoisted.useCosts(...args);
    return hoisted.state;
  },
}));
vi.mock("@agent-management-platform/shared-component", () => ({
  NESTED_CARD_SX: {},
  OverviewCardHeader: (p: { title: string; actionHref?: string }) => (
    <a href={p.actionHref}>{p.title}</a>
  ),
}));

import { AgentOverviewCostPanel } from "./AgentOverviewCostPanel";

const months = (costs: [string, string, string]): CostByGroup =>
  ({
    id: "acme",
    cost: "0",
    unpricedRequests: { missingPrice: 0, usageUnavailable: 0 },
    monthly: [
      { month: "2026-10", cost: costs[0] },
      { month: "2026-11", cost: costs[1] },
      { month: "2026-12", cost: costs[2] },
    ],
  }) as unknown as CostByGroup;

const renderPanel = () =>
  render(
    <ThemeProvider theme={createTheme()}>
      <MemoryRouter>
        <AgentOverviewCostPanel orgId="acme" projectId="shop" agentId="bot" envId="dev" />
      </MemoryRouter>
    </ThemeProvider>,
  );

beforeEach(() => {
  hoisted.useCosts.mockClear();
  hoisted.state = {
    data: { costByGroup: [months(["12.10", "11.20", "13.50"])] },
    isLoading: false,
    error: undefined,
  };
});

describe("AgentOverviewCostPanel", () => {
  it("shows this month, last month and the three months, for the agent", () => {
    renderPanel();
    expect(hoisted.useCosts).toHaveBeenCalledWith(
      { orgName: "acme" },
      { groupBy: "organization", filter: ["agent:shop/bot"] },
    );
    expect(screen.getByText("This month so far").nextElementSibling).toHaveTextContent("$13.50");
    expect(screen.getByText("Last month").nextElementSibling).toHaveTextContent("$11.20");
    expect(screen.getByText("Past 3 months").nextElementSibling).toHaveTextContent("$36.80");
    // A part month can't be compared fairly with a whole one.
    expect(screen.queryByText(/vs last month/)).not.toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Cost" })).toHaveAttribute(
      "href",
      "/org/acme/project/shop/agents/bot/cost-management",
    );
  });

  it("says when the cost can't be loaded", () => {
    hoisted.state = { data: undefined, isLoading: false, error: new Error("down") };
    renderPanel();
    expect(screen.getByText(/Couldn.t load cost/)).toBeInTheDocument();
  });
});
