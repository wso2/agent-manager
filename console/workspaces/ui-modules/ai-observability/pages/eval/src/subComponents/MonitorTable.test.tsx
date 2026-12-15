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
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ThemeProvider, createTheme } from "@wso2/oxygen-ui";
import { MemoryRouter, Route, Routes } from "react-router-dom";

// api-client crashes at import time outside a configured app shell.
vi.mock("@agent-management-platform/api-client", () => ({
  useListMonitors: vi.fn(),
  useDeleteMonitor: () => ({ mutate: vi.fn() }),
  useStartMonitor: () => ({ mutate: vi.fn(), isPending: false }),
  useStopMonitor: () => ({ mutate: vi.fn(), isPending: false }),
}));
vi.mock("@agent-management-platform/feature-management", () => ({
  useFeatureAccess: vi.fn(),
  useResourceAccess: vi.fn(),
}));
vi.mock("@agent-management-platform/shared-component", () => ({
  useConfirmationDialog: () => ({ addConfirmation: vi.fn() }),
}));

import { useListMonitors } from "@agent-management-platform/api-client";
import {
  useFeatureAccess,
  useResourceAccess,
} from "@agent-management-platform/feature-management";
import { MonitorTable } from "./MonitorTable";

function grant({ write, execute }: { write: boolean; execute: boolean }) {
  vi.mocked(useResourceAccess).mockReturnValue({
    canRead: true,
    canWrite: write,
  } as unknown as ReturnType<typeof useResourceAccess>);
  vi.mocked(useFeatureAccess).mockImplementation(
    (feature: string) => feature === "monitor_execute" && execute,
  );
}

const renderTable = () =>
  render(
    <ThemeProvider theme={createTheme()}>
      <MemoryRouter initialEntries={["/org/default/project/p1/agents/a1/environment/dev"]}>
        <Routes>
          <Route
            path="/org/:orgId/project/:projectId/agents/:agentId/environment/:envId"
            element={<MonitorTable />}
          />
        </Routes>
      </MemoryRouter>
    </ThemeProvider>,
  );

describe("MonitorTable permission gates", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.mocked(useListMonitors).mockReturnValue({
      data: {
        monitors: [
          {
            id: "m1",
            name: "quality",
            displayName: "Quality",
            type: "future",
            status: "Active",
            evaluators: [{ identifier: "answer-relevancy" }],
          },
        ],
      },
      isLoading: false,
      error: null,
    } as unknown as ReturnType<typeof useListMonitors>);
  });

  it("hides every action for a reader", () => {
    grant({ write: false, execute: false });
    renderTable();
    expect(screen.getByText("Quality")).toBeInTheDocument();
    expect(screen.queryByText("Actions")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Stop monitor" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Edit monitor Quality" })).not.toBeInTheDocument();
  });

  it("shows start and stop, but not edit or delete, with execute only", () => {
    grant({ write: false, execute: true });
    renderTable();
    expect(screen.getByRole("button", { name: "Stop monitor" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Edit monitor Quality" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Delete monitor Quality" })).not.toBeInTheDocument();
  });

  it("shows edit, duplicate and delete, but not start and stop, with write only", () => {
    grant({ write: true, execute: false });
    renderTable();
    expect(screen.getByRole("button", { name: "Edit monitor Quality" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Duplicate monitor Quality" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Delete monitor Quality" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Stop monitor" })).not.toBeInTheDocument();
  });
});
