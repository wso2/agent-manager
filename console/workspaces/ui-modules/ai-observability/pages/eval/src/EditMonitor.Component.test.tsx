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

const guard = vi.hoisted(() => ({ dirty: [] as boolean[] }));

// api-client crashes at import time outside a configured app shell.
vi.mock("@agent-management-platform/api-client", () => ({
  useAvailableEventDestinations: vi.fn(),
  useEventsEnabled: vi.fn(),
  useGetMonitor: vi.fn(),
  useUpdateMonitor: vi.fn(),
}));
vi.mock("@agent-management-platform/feature-management", () => ({
  useResourceAccess: () => ({ canRead: true, canWrite: true }),
}));
vi.mock("@agent-management-platform/shared-component", () => ({
  getErrorMessage: (e: unknown) => String(e),
  useUnsavedChangesGuard: (dirty: boolean) => {
    guard.dirty.push(dirty);
    return { allowNavigation: (go: () => void) => go() };
  },
}));
// The evaluator picker, cut down to one button per evaluator and its error.
vi.mock("./subComponents/SelectPresetMonitors", () => ({
  SelectPresetMonitors: (p: {
    selectedEvaluators: MonitorEvaluator[];
    onToggleEvaluator: (ev: MonitorEvaluator) => void;
    error?: string;
  }) => (
    <div>
      {p.error && <p>{p.error}</p>}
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
  useEventsEnabled,
  useGetMonitor,
  useUpdateMonitor,
} from "@agent-management-platform/api-client";
import { EditMonitorComponent } from "./EditMonitor.Component";

const monitorRoutes =
  absoluteRouteMap.children.org.children.projects.children.agents.children.environment
    .children.evaluation.children.monitor;
const PARAMS = { orgId: "default", projectId: "shop", agentId: "bot", envId: "dev", monitorId: "quality" };
const update = vi.fn();
const mocked = <T,>(value: unknown) => value as T;

const MONITOR = {
  id: "m-1",
  name: "quality",
  displayName: "Quality",
  type: "future",
  intervalMinutes: 60,
  samplingRate: 1,
  evaluators: [
    { identifier: "accuracy", displayName: "Accuracy", alertBelow: 0.8 },
    { identifier: "tone", displayName: "Tone" },
  ],
  alertChannels: ["ops-alerts"],
};

function setUp({
  monitor = MONITOR,
  events = true,
}: { monitor?: Record<string, unknown>; events?: boolean } = {}) {
  vi.mocked(useEventsEnabled).mockReturnValue(events);
  vi.mocked(useGetMonitor).mockReturnValue(
    mocked({ data: monitor, isLoading: false, error: null }),
  );
  vi.mocked(useUpdateMonitor).mockReturnValue(
    mocked({ mutate: update, isPending: false, error: null }),
  );
  vi.mocked(useAvailableEventDestinations).mockReturnValue(
    mocked({
      data: {
        destinations: [
          { id: "d-1", handle: "ops-alerts", name: "Ops alerts", kind: "webhook", health: "healthy" },
          { id: "d-2", handle: "pager", name: "Pager", kind: "webhook", health: "healthy" },
        ],
      },
      isLoading: false,
      error: null,
    }),
  );
}

/** Opens the monitor's edit page on its evaluators and alerts. */
function openAlerts() {
  const view = render(
    <ThemeProvider theme={createTheme()}>
      <MemoryRouter initialEntries={[generatePath(monitorRoutes.children.edit.path, PARAMS)]}>
        <Routes>
          <Route path={monitorRoutes.children.edit.path} element={<EditMonitorComponent />} />
          <Route path={monitorRoutes.path} element={<div>monitor list</div>} />
        </Routes>
      </MemoryRouter>
    </ThemeProvider>,
  );
  fireEvent.click(screen.getByRole("button", { name: "Next" }));
  return view;
}

const rule = (name: string) =>
  screen.getByLabelText(`Alert below for ${name} (optional)`) as HTMLInputElement;
const type = (name: string, value: string) => fireEvent.change(rule(name), { target: { value } });
const save = () => fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
const sent = () => update.mock.lastCall?.[0];

describe("EditMonitorComponent alerts", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    guard.dirty.length = 0;
  });

  it("shows each evaluator's saved rule as a percent", () => {
    setUp();
    openAlerts();
    expect(screen.getByText("Alerts")).toBeInTheDocument();
    expect(rule("Accuracy").value).toBe("80");
    expect(rule("Tone").value).toBe("");
    // A channel is stored by its handle and shown by its name.
    expect(screen.getByText("Ops alerts")).toBeInTheDocument();
    expect(vi.mocked(useAvailableEventDestinations)).toHaveBeenCalledWith({
      scope: "agent",
      orgName: "default",
      projName: "shop",
      agentName: "bot",
    });
  });

  it("saves a changed rule inside its evaluator, and leaves unchanged channels out", () => {
    setUp();
    openAlerts();
    type("Tone", "72.5");
    save();
    expect(sent().evaluators).toEqual([
      { identifier: "accuracy", displayName: "Accuracy", alertBelow: 0.8 },
      { identifier: "tone", displayName: "Tone", alertBelow: 0.725 },
    ]);
    expect(sent().alertChannels).toBeUndefined();
  });

  it("keeps a rule for each display name of an evaluator used twice", () => {
    setUp({
      monitor: {
        ...MONITOR,
        evaluators: [
          { identifier: "tone", displayName: "Tone", alertBelow: 0.8 },
          { identifier: "tone", displayName: "Tone strict", alertBelow: 0.9 },
        ],
      },
    });
    openAlerts();
    type("Tone strict", "95");
    save();
    expect(sent().evaluators).toEqual([
      { identifier: "tone", displayName: "Tone", alertBelow: 0.8 },
      { identifier: "tone", displayName: "Tone strict", alertBelow: 0.95 },
    ]);
  });

  it("keeps unsaved edits when the monitor is read again after a run", () => {
    setUp();
    const { rerender } = openAlerts();
    type("Tone", "72.5");
    vi.mocked(useGetMonitor).mockReturnValue(
      mocked({
        data: { ...MONITOR, latestRun: { id: "r-1", status: "success" }, nextRunTime: "2026-12-18T09:30:00Z" },
        isLoading: false,
        error: null,
      }),
    );
    rerender(
      <ThemeProvider theme={createTheme()}>
        <MemoryRouter initialEntries={[generatePath(monitorRoutes.children.edit.path, PARAMS)]}>
          <Routes>
            <Route path={monitorRoutes.children.edit.path} element={<EditMonitorComponent />} />
            <Route path={monitorRoutes.path} element={<div>monitor list</div>} />
          </Routes>
        </MemoryRouter>
      </ThemeProvider>,
    );
    expect(rule("Tone").value).toBe("72.5");
  });

  it("refuses two evaluators with one display name, on the evaluators page", () => {
    setUp({
      monitor: {
        ...MONITOR,
        evaluators: [
          { identifier: "tone", displayName: "Tone" },
          { identifier: "custom-tone", displayName: "Tone" },
        ],
      },
    });
    openAlerts();
    save();
    expect(update).not.toHaveBeenCalled();
    expect(
      screen.getByText('More than one selected evaluator is named "Tone": choose only one of them'),
    ).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Save changes" })).toBeInTheDocument();
  });

  it("clears a rule and the channels", () => {
    setUp();
    openAlerts();
    type("Accuracy", "");
    fireEvent.keyDown(screen.getByLabelText("Notification channels"), { key: "Backspace" });
    save();
    expect(sent().evaluators).toEqual([
      { identifier: "accuracy", displayName: "Accuracy" },
      { identifier: "tone", displayName: "Tone" },
    ]);
    expect(sent().alertChannels).toEqual([]);
  });

  it("refuses a value that is not a percent above 0 and at most 100", () => {
    setUp();
    openAlerts();
    for (const bad of ["150", "0", "abc"]) {
      type("Accuracy", bad);
      expect(screen.getByText("Enter a percent above 0 and at most 100")).toBeInTheDocument();
    }
    save();
    expect(update).not.toHaveBeenCalled();
    // The submit stays on the alerts, with the reason by the button.
    expect(rule("Accuracy")).toBeInTheDocument();
    expect(
      screen.getByText("Alert below for Accuracy: enter a percent above 0 and at most 100"),
    ).toBeInTheDocument();
  });

  it("asks for a channel before a rule is saved", () => {
    setUp({ monitor: { ...MONITOR, evaluators: MONITOR.evaluators.slice(1), alertChannels: [] } });
    openAlerts();
    type("Tone", "70");
    save();
    expect(update).not.toHaveBeenCalled();
    expect(screen.getByText("Choose a notification channel for the alert rules")).toBeInTheDocument();
    const channels = screen.getByLabelText("Notification channels");
    fireEvent.keyDown(channels, { key: "ArrowDown" });
    fireEvent.click(screen.getByRole("option", { name: "Pager" }));
    expect(
      screen.queryByText("Choose a notification channel for the alert rules"),
    ).not.toBeInTheDocument();
    save();
    expect(sent().evaluators).toEqual([{ identifier: "tone", displayName: "Tone", alertBelow: 0.7 }]);
    expect(sent().alertChannels).toEqual(["pager"]);
  });

  it("drops an evaluator's rule with the evaluator", () => {
    setUp();
    openAlerts();
    expect(screen.getByText(/Removing an evaluator removes its rule/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Remove Accuracy" }));
    expect(screen.queryByLabelText("Alert below for Accuracy (optional)")).not.toBeInTheDocument();
    save();
    expect(sent().evaluators).toEqual([{ identifier: "tone", displayName: "Tone" }]);
  });

  it("doesn't count a rule typed and cleared as a change", () => {
    setUp();
    openAlerts();
    type("Tone", "5");
    expect(guard.dirty[guard.dirty.length - 1]).toBe(true);
    type("Tone", "");
    expect(guard.dirty[guard.dirty.length - 1]).toBe(false);
  });

  it("hides the alerts while events are off, and keeps the saved rules", () => {
    setUp({ events: false });
    openAlerts();
    expect(screen.queryByText("Alerts")).not.toBeInTheDocument();
    save();
    expect(sent().evaluators).toEqual(MONITOR.evaluators);
    expect(sent().alertChannels).toBeUndefined();
  });

  it("says what happens to a chosen channel the project's list doesn't show", () => {
    setUp({ monitor: { ...MONITOR, alertChannels: ["ops-alerts", "old-room"] } });
    openAlerts();
    expect(
      screen.getByText(
        "Not in this project's channel list: old-room. Remove it before the channels can be saved.",
      ),
    ).toBeInTheDocument();
    save();
    expect(sent().alertChannels).toBeUndefined();
  });
});
