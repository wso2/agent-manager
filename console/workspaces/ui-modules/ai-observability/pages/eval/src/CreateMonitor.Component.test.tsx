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
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ThemeProvider, createTheme } from "@wso2/oxygen-ui";
import { MemoryRouter, Route, Routes, generatePath } from "react-router-dom";
import {
  absoluteRouteMap,
  type MonitorEvaluator,
} from "@agent-management-platform/types";

// api-client crashes at import time outside a configured app shell.
vi.mock("@agent-management-platform/api-client", () => ({
  useAvailableEventDestinations: vi.fn(),
  useCreateMonitor: vi.fn(),
  useEventsEnabled: vi.fn(),
  useGetMonitor: vi.fn(),
}));
vi.mock("@agent-management-platform/feature-management", () => ({
  useResourceAccess: () => ({ canRead: true, canWrite: true }),
}));
vi.mock("@agent-management-platform/shared-component", () => ({
  getErrorMessage: (e: unknown) => String(e),
  useUnsavedChangesGuard: () => ({ allowNavigation: (go: () => void) => go() }),
}));
// The evaluator picker, cut down to one button per evaluator.
vi.mock("./subComponents/SelectPresetMonitors", () => ({
  SelectPresetMonitors: (p: {
    selectedEvaluators: MonitorEvaluator[];
    onToggleEvaluator: (ev: MonitorEvaluator) => void;
  }) => (
    <div>
      {[
        { identifier: "accuracy", displayName: "Accuracy" },
        { identifier: "tone", displayName: "Tone" },
      ].map((ev) => {
        const selected = p.selectedEvaluators.some((s) => s.identifier === ev.identifier);
        return (
          <button key={ev.identifier} type="button" onClick={() => p.onToggleEvaluator(ev)}>
            {`${selected ? "Remove" : "Add"} ${ev.displayName}`}
          </button>
        );
      })}
    </div>
  ),
}));

import {
  useAvailableEventDestinations,
  useCreateMonitor,
  useEventsEnabled,
  useGetMonitor,
} from "@agent-management-platform/api-client";
import { CreateMonitorComponent } from "./CreateMonitor.Component";

const monitorRoutes =
  absoluteRouteMap.children.org.children.projects.children.agents.children.environment
    .children.evaluation.children.monitor;
const PARAMS = { orgId: "default", projectId: "shop", agentId: "bot", envId: "dev" };
const create = vi.fn();
const mocked = <T,>(value: unknown) => value as T;

function setUp(source?: Record<string, unknown>) {
  vi.mocked(useEventsEnabled).mockReturnValue(true);
  vi.mocked(useCreateMonitor).mockReturnValue(
    mocked({ mutate: create, isPending: false, error: null }),
  );
  vi.mocked(useGetMonitor).mockReturnValue(
    mocked({ data: source, isLoading: false, error: null }),
  );
  vi.mocked(useAvailableEventDestinations).mockReturnValue(
    mocked({
      data: {
        destinations: [
          { id: "d-1", handle: "ops-alerts", name: "Ops alerts", kind: "webhook", health: "healthy" },
        ],
      },
      isLoading: false,
      error: null,
    }),
  );
}

function renderPage(search = "") {
  render(
    <ThemeProvider theme={createTheme()}>
      <MemoryRouter
        initialEntries={[generatePath(monitorRoutes.children.create.path, PARAMS) + search]}
      >
        <Routes>
          <Route path={monitorRoutes.children.create.path} element={<CreateMonitorComponent />} />
          <Route path={monitorRoutes.path} element={<div>monitor list</div>} />
        </Routes>
      </MemoryRouter>
    </ThemeProvider>,
  );
}

const rule = (name: string) =>
  screen.getByLabelText(`Alert below for ${name} (optional)`) as HTMLInputElement;
const sent = () => create.mock.lastCall?.[0];

describe("CreateMonitorComponent alerts", () => {
  beforeEach(() => vi.clearAllMocks());

  it("saves a new monitor with a rule and its channel", () => {
    setUp();
    renderPage();
    fireEvent.change(screen.getByLabelText("Monitor Title"), { target: { value: "Quality check" } });
    fireEvent.click(screen.getByRole("button", { name: "Next" }));
    fireEvent.click(screen.getByRole("button", { name: "Add Accuracy" }));
    fireEvent.keyDown(screen.getByLabelText("Notification channels"), { key: "ArrowDown" });
    fireEvent.click(screen.getByRole("option", { name: "Ops alerts" }));
    fireEvent.change(rule("Accuracy"), { target: { value: "70" } });
    fireEvent.click(screen.getByRole("button", { name: "Create monitor" }));
    expect(sent()).toMatchObject({
      name: "quality-check",
      evaluators: [{ identifier: "accuracy", displayName: "Accuracy", alertBelow: 0.7 }],
      alertChannels: ["ops-alerts"],
    });
  });

  it("copies the rules and channels into a duplicate", () => {
    setUp({
      name: "quality",
      displayName: "Quality",
      type: "future",
      intervalMinutes: 60,
      samplingRate: 1,
      evaluators: [{ identifier: "tone", displayName: "Tone", alertBelow: 0.123457 }],
      alertChannels: ["ops-alerts"],
    });
    renderPage("?duplicateFrom=quality");
    fireEvent.click(screen.getByRole("button", { name: "Next" }));
    expect(rule("Tone").value).toBe("12.3457");
    fireEvent.click(screen.getByRole("button", { name: "Create monitor" }));
    expect(sent()).toMatchObject({
      name: "quality-copy",
      evaluators: [
        { identifier: "tone", displayName: "Tone", alertBelow: expect.closeTo(0.123457, 9) },
      ],
      alertChannels: ["ops-alerts"],
    });
  });
});
