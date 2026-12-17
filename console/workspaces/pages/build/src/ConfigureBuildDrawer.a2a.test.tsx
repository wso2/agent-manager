/**
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs licenses this file to you under the Apache License,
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

import { render, screen, fireEvent, waitFor } from "@testing-library/react";
import { describe, it, expect, vi, beforeEach } from "vitest";
import { MemoryRouter } from "react-router-dom";
import type { AgentResponse } from "@agent-management-platform/types";

// The drawer's api-client import reaches for a configured app shell at import
// time, so stub the module boundary and observe the mutation directly.
vi.mock("@agent-management-platform/api-client", () => ({
  useUpdateAgentBuildParameters: vi.fn(),
  useListGitSecrets: vi.fn(() => ({ data: undefined, isLoading: false })),
}));

import { useUpdateAgentBuildParameters } from "@agent-management-platform/api-client";
import { ConfigureBuildDrawer } from "./ConfigureBuildDrawer";

const mutate = vi.fn();

const makeAgent = (overrides: Partial<AgentResponse> = {}): AgentResponse => ({
  name: "my-agent",
  displayName: "My Agent",
  description: "",
  createdAt: "2026-01-01T00:00:00Z",
  projectName: "proj",
  provisioning: {
    type: "internal",
    repository: {
      url: "https://github.com/acme/agent",
      branch: "main",
      appPath: "/",
    },
  },
  agentType: { type: "agent-api", subType: "chat-api" },
  build: {
    type: "buildpack",
    buildpack: { language: "python", languageVersion: "3.11", runCommand: "python main.py" },
  },
  ...overrides,
});

const renderDrawer = (agent: AgentResponse) =>
  render(
    <MemoryRouter>
      <ConfigureBuildDrawer
        open
        onClose={vi.fn()}
        agent={agent}
        orgId="org"
        projectId="proj"
      />
    </MemoryRouter>,
  );

const submittedBody = () => mutate.mock.calls[0][0].body;

describe("ConfigureBuildDrawer A2A interface", () => {
  beforeEach(() => {
    mutate.mockClear();
    vi.mocked(useUpdateAgentBuildParameters).mockReturnValue({
      mutate,
      isPending: false,
    } as unknown as ReturnType<typeof useUpdateAgentBuildParameters>);
  });

  it("preselects A2A for an agent already built as one", async () => {
    renderDrawer(
      makeAgent({
        agentType: { type: "agent-api", subType: "a2a-agent" },
        inputInterface: { type: "HTTP", port: 9099 },
      }),
    );

    fireEvent.click(screen.getByRole("button", { name: "Update build configuration" }));

    await waitFor(() => expect(mutate).toHaveBeenCalled());
    expect(submittedBody().agentType.subType).toBe("a2a-agent");
    expect(submittedBody().inputInterface).toEqual({ type: "HTTP", port: 9099 });
  });

  // An A2A agent is provisioned without the REST api-configuration trait and is
  // published to the gateway as a kind: Agent, so the service refuses to move an
  // agent across that line. The drawer must not offer the crossing either.
  it("offers no A2A option to an agent built as a chat agent", () => {
    renderDrawer(makeAgent());

    expect(screen.getByText("Chat agent")).toBeInTheDocument();
    expect(screen.getByText("Custom API agent")).toBeInTheDocument();
    expect(screen.queryByText("A2A agent")).not.toBeInTheDocument();
  });

  it("offers an A2A agent no way back to chat or custom API", () => {
    renderDrawer(
      makeAgent({
        agentType: { type: "agent-api", subType: "a2a-agent" },
        inputInterface: { type: "HTTP", port: 9099 },
      }),
    );

    expect(screen.getByText("A2A agent")).toBeInTheDocument();
    expect(screen.queryByText("Chat agent")).not.toBeInTheDocument();
    expect(screen.queryByText("Custom API agent")).not.toBeInTheDocument();
  });

  // An agent created before subtypes were recorded carries none. It is not A2A,
  // so it keeps the two REST choices and is offered no promotion.
  it("treats an agent with no recorded subtype as a REST agent", () => {
    renderDrawer(makeAgent({ agentType: undefined }));

    expect(screen.getByText("Chat agent")).toBeInTheDocument();
    expect(screen.getByText("Custom API agent")).toBeInTheDocument();
    expect(screen.queryByText("A2A agent")).not.toBeInTheDocument();
  });

  it("keeps a custom API agent's schema and base path when it stays custom", async () => {
    renderDrawer(
      makeAgent({
        agentType: { type: "agent-api", subType: "custom-api" },
        inputInterface: {
          type: "HTTP",
          port: 8080,
          basePath: "/api/v1",
          schema: { path: "/openapi.yaml" },
        },
      }),
    );

    fireEvent.click(screen.getByRole("button", { name: "Update build configuration" }));

    await waitFor(() => expect(mutate).toHaveBeenCalled());
    expect(submittedBody().agentType.subType).toBe("custom-api");
    expect(submittedBody().inputInterface).toEqual({
      type: "HTTP",
      port: 8080,
      basePath: "/api/v1",
      schema: { path: "/openapi.yaml" },
    });
  });

  // Saving re-sends the whole interface, and a missing base path clears it, so the
  // drawer must send back the base path the agent was built with.
  it("keeps an A2A agent's base path when it is saved unchanged", async () => {
    renderDrawer(
      makeAgent({
        agentType: { type: "agent-api", subType: "a2a-agent" },
        inputInterface: { type: "HTTP", port: 9099, basePath: "/v1" },
      }),
    );

    expect(screen.getByLabelText("Base Path (optional)")).toHaveValue("/v1");
    fireEvent.click(screen.getByRole("button", { name: "Update build configuration" }));

    await waitFor(() => expect(mutate).toHaveBeenCalled());
    expect(submittedBody().inputInterface).toEqual({ type: "HTTP", port: 9099, basePath: "/v1" });
  });

  // The selected card still fires onSelect, and a reset there would clear the saved base path.
  it("keeps an A2A agent's base path when its selected card is clicked again", async () => {
    renderDrawer(
      makeAgent({
        agentType: { type: "agent-api", subType: "a2a-agent" },
        inputInterface: { type: "HTTP", port: 9099, basePath: "/v1" },
      }),
    );

    fireEvent.click(screen.getByText("A2A agent"));
    expect(screen.getByLabelText("Base Path (optional)")).toHaveValue("/v1");
    fireEvent.click(screen.getByRole("button", { name: "Update build configuration" }));

    await waitFor(() => expect(mutate).toHaveBeenCalled());
    expect(submittedBody().inputInterface).toEqual({ type: "HTTP", port: 9099, basePath: "/v1" });
  });

  it("sends no base path once an A2A agent's is cleared", async () => {
    renderDrawer(
      makeAgent({
        agentType: { type: "agent-api", subType: "a2a-agent" },
        inputInterface: { type: "HTTP", port: 9099, basePath: "/v1" },
      }),
    );

    fireEvent.change(screen.getByLabelText("Base Path (optional)"), { target: { value: "" } });
    fireEvent.click(screen.getByRole("button", { name: "Update build configuration" }));

    await waitFor(() => expect(mutate).toHaveBeenCalled());
    expect(submittedBody().inputInterface).toEqual({ type: "HTTP", port: 9099 });
  });

  it("shows where the gateway publishes an A2A agent's transports", () => {
    renderDrawer(
      makeAgent({
        agentType: { type: "agent-api", subType: "a2a-agent" },
        inputInterface: { type: "HTTP", port: 9099 },
      }),
    );

    expect(screen.getByText(/JSON-RPC at/).textContent).toContain("/rpc");
    fireEvent.change(screen.getByLabelText("Base Path (optional)"), { target: { value: "/v1" } });
    expect(screen.getByText(/Both A2A transports at/).textContent).toContain("/v1");
  });

  it("refuses a base path the gateway would refuse", async () => {
    renderDrawer(
      makeAgent({
        agentType: { type: "agent-api", subType: "a2a-agent" },
        inputInterface: { type: "HTTP", port: 9099 },
      }),
    );

    fireEvent.change(screen.getByLabelText("Base Path (optional)"), { target: { value: "//v1" } });
    fireEvent.click(screen.getByRole("button", { name: "Update build configuration" }));

    // The custom API section's (collapsed) Base Path field shares the error.
    expect(
      await screen.findAllByText("Base path must not end with / or contain empty or '.' segments"),
    ).not.toHaveLength(0);
    expect(mutate).not.toHaveBeenCalled();
  });
});
