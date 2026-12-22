/**
 * Copyright (c) 2025, Choreo Labs LLC. (https://choreolabs.com).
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

import { fireEvent, render, screen, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { ThemeProvider, createTheme } from "@wso2/oxygen-ui";

// api-client reads the runtime config at import time, which a test has no
// app shell to provide, and EnvironmentSelector pulls it in too; stub both at
// the module boundary (same approach as the traces tests).
vi.mock("@agent-management-platform/api-client", () => ({
  useAgentRuntimeLogs: vi.fn(() => ({
    logs: [],
    isLoading: false,
    error: null,
    isRefetching: false,
    refetch: vi.fn(),
    isLoadingOlder: false,
    isLoadingNewer: false,
    loadOlder: vi.fn(),
    loadNewer: vi.fn(),
    hasMoreOlder: false,
    hasMoreNewer: false,
  })),
  isObserverConfigured: vi.fn(() => true),
  useTrack: vi.fn(() => ({ track: vi.fn() })),
  ConsoleAction: { LogQuery: "log_query" },
}));
vi.mock("@agent-management-platform/shared-component", () => ({
  EnvironmentSelector: () => null,
}));

import {
  isObserverConfigured,
  useAgentRuntimeLogs,
  useTrack,
} from "@agent-management-platform/api-client";
import { LogsComponent } from "./index";

const route =
  "/org/org1/project/proj1/agents/agent1/environment/env1/observability/logs";

// Shows the current query string so tests can assert what the page wrote to it.
function LocationProbe() {
  const { search } = useLocation();
  return <div data-testid="search">{search}</div>;
}

function renderWithRouter(initialEntry = route) {
  return render(
    <ThemeProvider theme={createTheme()}>
      <MemoryRouter initialEntries={[initialEntry]} initialIndex={0}>
        <Routes>
          <Route
            path="/org/:orgId/project/:projectId/agents/:agentId/environment/:envId/observability/logs"
            element={
              <>
                <LogsComponent />
                <LocationProbe />
              </>
            }
          />
        </Routes>
      </MemoryRouter>
    </ThemeProvider>
  );
}

describe("LogsComponent", () => {
  beforeEach(() => {
    vi.mocked(isObserverConfigured).mockReturnValue(true);
  });

  it("renders the page title", () => {
    renderWithRouter();
    expect(screen.getByText("Runtime Logs")).toBeInTheDocument();
  });

  it("renders the log level filter", () => {
    renderWithRouter();
    expect(screen.getByText("All Levels")).toBeInTheDocument();
  });

  it("renders refresh and sort controls", () => {
    renderWithRouter();
    expect(screen.getByLabelText("Refresh")).toBeInTheDocument();
    expect(
      screen.getByLabelText(/Sort (ascending|descending)/)
    ).toBeInTheDocument();
  });

  it("explains missing observability instead of rendering controls", () => {
    vi.mocked(isObserverConfigured).mockReturnValue(false);
    renderWithRouter();
    expect(screen.getByText("Observability not configured.")).toBeInTheDocument();
    expect(screen.queryByLabelText("Refresh")).not.toBeInTheDocument();
  });

  const searchParams = () =>
    new URLSearchParams(screen.getByTestId("search").textContent ?? "");

  it("toggles the sort order in the URL", () => {
    renderWithRouter();
    fireEvent.click(screen.getByLabelText("Sort ascending"));
    expect(searchParams().get("sortOrder")).toBe("asc");
    fireEvent.click(screen.getByLabelText("Sort descending"));
    expect(searchParams().get("sortOrder")).toBe("desc");
  });

  it("refetches on refresh", () => {
    renderWithRouter();
    const { refetch } = vi.mocked(useAgentRuntimeLogs).mock.results.at(-1)!.value;
    fireEvent.click(screen.getByLabelText("Refresh"));
    expect(refetch).toHaveBeenCalled();
  });

  it("reads the selected levels from the URL and writes changes back", () => {
    renderWithRouter(`${route}?logLevels=ERROR,WARN`);
    expect(screen.getByText("ERROR, WARN")).toBeInTheDocument();
    expect(vi.mocked(useAgentRuntimeLogs).mock.lastCall?.[1]).toMatchObject({
      logLevels: ["ERROR", "WARN"],
    });

    fireEvent.mouseDown(screen.getByText("ERROR, WARN"));
    const listbox = within(screen.getByRole("listbox"));
    fireEvent.click(listbox.getByText("INFO"));
    expect(searchParams().get("logLevels")).toBe("ERROR,WARN,INFO");
  });

  it("drops the level filter from the URL when the last level is cleared", () => {
    renderWithRouter(`${route}?logLevels=ERROR`);
    fireEvent.mouseDown(screen.getByText("ERROR"));
    fireEvent.click(within(screen.getByRole("listbox")).getByText("ERROR"));
    expect(searchParams().has("logLevels")).toBe(false);
  });

  it("reports a changed query once, not the page's opening query", () => {
    const track = vi.fn();
    vi.mocked(useTrack).mockReturnValue({ track } as unknown as ReturnType<typeof useTrack>);
    renderWithRouter();
    expect(track).not.toHaveBeenCalled();

    fireEvent.mouseDown(screen.getByText("All Levels"));
    fireEvent.click(within(screen.getByRole("listbox")).getByText("ERROR"));
    expect(track).toHaveBeenCalledTimes(1);
    expect(track).toHaveBeenCalledWith("log_query", { time_range: "1h", filter_count: 1 });
  });

  it("writes a search from the logs panel to the URL", () => {
    renderWithRouter();
    fireEvent.change(screen.getByPlaceholderText("Search logs"), {
      target: { value: "timeout" },
    });
    expect(searchParams().get("search")).toBe("timeout");
  });
});
