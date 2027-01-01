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

import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import type { MonitorAlertResponse, MonitorEvaluator } from "@agent-management-platform/types";
import {
  MonitorAlertSettings,
  alertSettingsFromResponse,
  defaultAlertSettings,
  hasAlertSettingsErrors,
  toAlertRequest,
  validateAlertSettings,
} from "./MonitorAlertSettings";

vi.mock("@agent-management-platform/api-client", () => ({
  useAvailableEventDestinations: () => ({
    data: { destinations: [{ id: "d1", name: "Team chat" }] },
    isLoading: false,
    error: null,
  }),
}));

const evaluators = [{ identifier: "quality", displayName: "Quality" }] as MonitorEvaluator[];
const saved: MonitorAlertResponse = {
  enabled: true,
  destinationIds: ["d1"],
  notifyOnFailure: true,
  notifyOnSuccess: false,
  thresholds: [{ evaluator: "Quality", aggregation: "mean", operator: "below", value: 0.7 }],
  consecutiveBreaches: 3,
  reminderIntervalMinutes: 90,
};

describe("monitor alert breach settings", () => {
  it("keeps saved settings when saving again", () => {
    expect(toAlertRequest(alertSettingsFromResponse(saved))).toMatchObject({
      consecutiveBreaches: 3,
      reminderIntervalMinutes: 90,
    });
  });

  it("alerts on the first breach without reminders by default", () => {
    expect(toAlertRequest(defaultAlertSettings())).toMatchObject({
      consecutiveBreaches: 1,
      reminderIntervalMinutes: 0,
    });
  });

  it.each(["", "0", "1.5", "101"])("rejects %j runs in a row", (typed) => {
    const value = { ...alertSettingsFromResponse(saved), consecutiveBreaches: typed };
    expect(hasAlertSettingsErrors(validateAlertSettings(value, evaluators))).toBe(true);
    // Without thresholds the field is hidden and must not block a save.
    const hidden = { ...value, thresholds: [] };
    expect(hasAlertSettingsErrors(validateAlertSettings(hidden, evaluators))).toBe(false);
    expect(toAlertRequest(hidden).consecutiveBreaches).toBe(1);
  });

  it("shows the settings only with thresholds, and a reminder interval that is not an option", () => {
    const onChange = vi.fn();
    const value = alertSettingsFromResponse(saved);
    const { rerender } = render(
      <MonitorAlertSettings
        value={value}
        onChange={onChange}
        evaluators={evaluators}
        showErrors={false}
      />,
    );
    expect(screen.getByText("Every 90 minutes")).toBeTruthy();
    fireEvent.change(screen.getByDisplayValue("3"), { target: { value: "5" } });
    expect(onChange).toHaveBeenCalledWith({ ...value, consecutiveBreaches: "5" });

    rerender(
      <MonitorAlertSettings
        value={{ ...value, thresholds: [] }}
        onChange={onChange}
        evaluators={evaluators}
        showErrors={false}
      />,
    );
    expect(screen.queryByText("Every 90 minutes")).toBeNull();
  });
});
