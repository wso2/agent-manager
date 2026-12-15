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
import { MemoryRouter, useLocation } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";

const mocks = vi.hoisted(() => ({
  canWrite: true,
  actionProps: undefined as undefined | Record<string, unknown>,
}));

vi.mock("@agent-management-platform/api-client", () => ({
  useGetAgent: vi.fn(),
  useGetAgentCard: vi.fn(),
  useListAgentModelConfigs: vi.fn(),
  useListAgentMCPConfigs: vi.fn(),
}));
vi.mock("@agent-management-platform/feature-management", () => ({
  useResourceAccess: () => ({ canWrite: mocks.canWrite }),
}));
// Contributed actions are tested in shared-component and their modules; here, what the
// checklist asks for and where it puts them.
vi.mock("@agent-management-platform/shared-component", async (importOriginal) => ({
  ...(await importOriginal<object>()),
  useAgentOverviewActions: (props: Record<string, unknown>) => {
    mocks.actionProps = props;
    return <button type="button">Module action</button>;
  },
}));

import {
  useGetAgent,
  useGetAgentCard,
  useListAgentMCPConfigs,
  useListAgentModelConfigs,
} from "@agent-management-platform/api-client";
import { AgentSetupChecklist } from "./AgentSetupChecklist";

const BASE = "/org/org/project/proj/agents/agent";

const list = (count: number, isError = false) =>
  ({ data: isError ? undefined : { configs: [], pagination: { count } }, isError }) as never;

const setup = ({
  a2a = true,
  models = list(0),
  mcps = list(0),
  card = { data: null, isLoading: false, isError: false },
}: {
  a2a?: boolean;
  models?: unknown;
  mcps?: unknown;
  card?: unknown;
} = {}) => {
  vi.mocked(useGetAgent).mockReturnValue({
    data: { agentType: { type: "agent-api", subType: a2a ? "a2a-agent" : "chat-api" } },
  } as never);
  vi.mocked(useListAgentModelConfigs).mockReturnValue(models as never);
  vi.mocked(useListAgentMCPConfigs).mockReturnValue(mcps as never);
  vi.mocked(useGetAgentCard).mockReturnValue(card as never);
};

const Where = () => {
  const location = useLocation();
  return <div data-testid="where">{`${location.pathname}${location.search}`}</div>;
};

const renderChecklist = () =>
  render(
    <MemoryRouter initialEntries={[BASE]}>
      <AgentSetupChecklist orgId="org" projectId="proj" agentId="agent" envId="dev" external />
      <Where />
    </MemoryRouter>,
  );

beforeEach(() => {
  vi.clearAllMocks();
  mocks.canWrite = true;
});

describe("AgentSetupChecklist", () => {
  it("offers LLM, tools and A2A steps while nothing is configured", () => {
    setup();
    renderChecklist();

    expect(screen.getByText("Set up your agent")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Add LLM" })).toHaveAttribute(
      "href",
      `${BASE}/configure/llm-providers/add`,
    );
    expect(screen.getByText("Optional")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Add MCP server" })).toHaveAttribute(
      "href",
      `${BASE}/configure?tab=tools`,
    );
    expect(screen.getByRole("link", { name: "Open A2A" })).toHaveAttribute(
      "href",
      `${BASE}/configure?tab=a2a&env=dev`,
    );
  });

  it("puts the modules' overview actions in the title row, as text buttons", () => {
    setup();
    renderChecklist();

    expect(screen.getByRole("button", { name: "Module action" })).toBeInTheDocument();
    expect(mocks.actionProps).toEqual({
      orgId: "org", projectId: "proj", agentId: "agent", envId: "dev", external: true,
      variant: "text",
    });
  });

  it("leaves out the A2A step for an agent that does not serve A2A", () => {
    setup({ a2a: false });
    renderChecklist();

    expect(screen.getByRole("link", { name: "Add LLM" })).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Open A2A" })).not.toBeInTheDocument();
  });

  it.each([
    ["an LLM configuration", { models: list(1) }],
    ["an MCP server", { mcps: list(2) }],
    ["an agent card", { card: { data: { card: {} }, isLoading: false, isError: false } }],
  ])("is gone once the agent has %s", (_name, override) => {
    setup(override);
    renderChecklist();

    expect(screen.queryByText("Set up your agent")).not.toBeInTheDocument();
  });

  it("shows nothing while the lists are still loading", () => {
    setup({ models: { data: undefined, isError: false } });
    renderChecklist();

    expect(screen.queryByText("Set up your agent")).not.toBeInTheDocument();
  });

  it("shows nothing when a list failed to load, since that is not proof of an empty agent", () => {
    setup({ mcps: list(0, true) });
    renderChecklist();

    expect(screen.queryByText("Set up your agent")).not.toBeInTheDocument();
  });

  it("shows nothing without write access", () => {
    mocks.canWrite = false;
    setup();
    renderChecklist();

    expect(screen.queryByText("Set up your agent")).not.toBeInTheDocument();
  });
});
