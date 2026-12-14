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

import type { ComponentType } from "react";
import { render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { SetupAgentStepsPanelProps } from "@agent-management-platform/shared-component";

const state = vi.hoisted(() => ({
  // Generated keys by "<agent>/<environment>".
  tokens: {} as Record<string, string>,
  // The panels modules contribute, and the mount points the drawer asked for.
  panels: [] as { moduleName: string; component: ComponentType<SetupAgentStepsPanelProps> }[],
  mountPoints: [] as string[],
  tokenStepMounts: 0,
}));

vi.mock("@agent-management-platform/api-client", () => ({
  ConsoleAction: {},
  useTrack: () => ({ track: vi.fn() }),
  isSpanKeyNoAnswer: () => false,
  extractServerErrorMessage: () => undefined,
  useSpanKey: (
    params: { agentName: string },
    _body: unknown,
    _enabled: boolean,
    environment?: string,
  ) => {
    const token = state.tokens[`${params.agentName}/${environment ?? ""}`];
    return {
      data: token ? { token } : undefined,
      error: null,
      isFetching: false,
      refetch: vi.fn(),
    };
  },
}));

vi.mock("@agent-management-platform/feature-management", () => ({
  useFeatureAccess: () => true,
}));

vi.mock("@agent-management-platform/views", async (importOriginal) => ({
  ...(await importOriginal<object>()),
  useExternalComponentModulesByMountPoint: (mountPoint: string) => {
    state.mountPoints.push(mountPoint);
    return state.panels.map((p) => ({ ...p, mountPoint, kind: "component" }));
  },
}));

vi.mock("./TokenGenerationStep", async (importOriginal) => {
  const actual = await importOriginal<typeof import("./TokenGenerationStep")>();
  const { useEffect } = await import("react");
  return {
    TokenGenerationStep: (props: Parameters<typeof actual.TokenGenerationStep>[0]) => {
      useEffect(() => {
        state.tokenStepMounts++;
      }, []);
      return <actual.TokenGenerationStep {...props} />;
    },
  };
});

import { PLUGIN_MOUNT_POINTS } from "@agent-management-platform/types";
import { SetupAgentDrawer } from "./SetupAgentDrawer";

// A module's steps, showing what the drawer gave them.
const ModuleSteps = (p: SetupAgentStepsPanelProps) => (
  <div data-testid="module-steps">
    {`steps for ${p.orgName}/${p.projName}/${p.agentName}/${p.environment}: key=${p.apiKey ?? "none"} first=${p.firstStep}`}
  </div>
);

const drawer = (agentName = "agent", environment = "dev") => (
  <SetupAgentDrawer
    open
    onClose={() => {}}
    orgName="org"
    projName="proj"
    agentName={agentName}
    environment={environment}
  />
);

const text = () => document.body.textContent ?? "";

afterEach(() => {
  state.tokens = {};
  state.panels = [];
  state.mountPoints = [];
  state.tokenStepMounts = 0;
  localStorage.clear();
  sessionStorage.clear();
});

describe("SetupAgentDrawer", () => {
  it("offers only the agent's API key while no module contributes steps", () => {
    render(drawer());

    expect(screen.getByText("Generate API Key")).toBeInTheDocument();
    expect(screen.getByText("Generate an API key for this agent.")).toBeInTheDocument();
    expect(screen.queryByTestId("module-steps")).not.toBeInTheDocument();
    expect(text()).not.toMatch(/trace|OTEL|amp-instrument/i);
    expect(state.mountPoints).toContain(PLUGIN_MOUNT_POINTS.setupAgentSteps);
  });

  it("shows the modules' steps after the key step, for the agent and environment, from step 2", () => {
    state.panels = [{ moduleName: "a-module", component: ModuleSteps }];
    render(drawer());

    const steps = screen.getByTestId("module-steps");
    expect(steps).toHaveTextContent("steps for org/proj/agent/dev: key=none first=2");
    const keyStep = screen.getByText("Generate API Key");
    expect(keyStep.compareDocumentPosition(steps) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  it("keeps the key step mounted when a module's steps turn up", () => {
    const { rerender } = render(drawer());
    state.panels = [{ moduleName: "a-module", component: ModuleSteps }];
    rerender(drawer());

    expect(screen.getByTestId("module-steps")).toBeInTheDocument();
    expect(state.tokenStepMounts).toBe(1);
  });

  it("hands a generated key only to its agent and environment's steps, and never stores it", () => {
    state.panels = [{ moduleName: "a-module", component: ModuleSteps }];
    state.tokens = { "agent/dev": "key-of-agent-dev" };
    const { rerender } = render(drawer("agent", "dev"));

    expect(screen.getByTestId("module-steps")).toHaveTextContent("key=key-of-agent-dev");
    for (const storage of [localStorage, sessionStorage]) {
      for (let i = 0; i < storage.length; i++) {
        const name = storage.key(i) ?? "";
        expect(`${name}=${storage.getItem(name)}`).not.toContain("key-of-agent-dev");
      }
    }

    rerender(drawer("agent", "prod"));
    expect(text()).not.toContain("key-of-agent-dev");
    expect(screen.getByTestId("module-steps")).toHaveTextContent("steps for org/proj/agent/prod: key=none");

    rerender(drawer("other-agent", "dev"));
    expect(text()).not.toContain("key-of-agent-dev");
    expect(screen.getByTestId("module-steps")).toHaveTextContent("steps for org/proj/other-agent/dev: key=none");
  });
});
