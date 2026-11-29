/**
 * Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
 *
 * WSO2 LLC. licenses this file to you under the Apache License,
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
import { MemoryRouter, useLocation } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";

const mocks = vi.hoisted(() => ({ canWrite: true }));

vi.mock("@agent-management-platform/api-client", () => ({
  useGetAgent: vi.fn(),
  useGetAgentCard: vi.fn(),
  useListAgentModelConfigs: vi.fn(),
  useListAgentMCPConfigs: vi.fn(),
}));
vi.mock("@agent-management-platform/feature-management", () => ({
  useResourceAccess: () => ({ canWrite: mocks.canWrite }),
}));

import {
  useGetAgent,
  useGetAgentCard,
  useListAgentMCPConfigs,
  useListAgentModelConfigs,
} from "@agent-management-platform/api-client";
import { AgentSetupChecklist } from "./AgentSetupChecklist";
import { AgentApiKeyAction } from "./ViewApiKeyButton";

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
      <AgentSetupChecklist orgId="org" projectId="proj" agentId="agent" envId="dev" />
      <Where />
    </MemoryRouter>,
  );

const renderApiKeyAction = (external = true) =>
  render(
    <MemoryRouter initialEntries={[BASE]}>
      <AgentApiKeyAction
        orgId="org"
        projectId="proj"
        agentId="agent"
        envId="dev"
        external={external}
      />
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

  it("opens the setup drawer from View API key in the title row", () => {
    setup();
    renderChecklist();

    fireEvent.click(screen.getByRole("button", { name: "View API key" }));

    expect(screen.getByTestId("where")).toHaveTextContent(`${BASE}?setup=true`);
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

describe("AgentApiKeyAction", () => {
  it("offers View API key once the agent is set up", () => {
    setup({ models: list(1) });
    renderApiKeyAction();

    fireEvent.click(screen.getByRole("button", { name: "View API key" }));

    expect(screen.getByTestId("where")).toHaveTextContent(`${BASE}?setup=true`);
  });

  it("leaves the button to the checklist while the checklist is showing", () => {
    setup();
    renderApiKeyAction();

    expect(screen.queryByRole("button", { name: "View API key" })).not.toBeInTheDocument();
  });

  it("waits until the setup state is known", () => {
    setup({ models: { data: undefined, isError: false } });
    renderApiKeyAction();

    expect(screen.queryByRole("button", { name: "View API key" })).not.toBeInTheDocument();
  });

  it("is only for externally hosted agents", () => {
    setup({ models: list(1) });
    renderApiKeyAction(false);

    expect(screen.queryByRole("button", { name: "View API key" })).not.toBeInTheDocument();
  });

  it("still offers View API key when a list fails to load", () => {
    setup({ mcps: list(0, true) });
    renderApiKeyAction();
    expect(screen.getByRole("button", { name: "View API key" })).toBeInTheDocument();
  });

  it("offers View API key without write access", () => {
    mocks.canWrite = false;
    setup();
    renderApiKeyAction();
    expect(screen.getByRole("button", { name: "View API key" })).toBeInTheDocument();
  });
});
