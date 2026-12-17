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
import { describe, expect, it, vi } from "vitest";
import { ThemeProvider, createTheme } from "@wso2/oxygen-ui";
import { MemoryRouter } from "react-router-dom";
import { TraceSummary, TraceTitleMeta } from "./TraceSummary";
import type { MonitorScore } from "./TraceScores";

const wrap = (node: React.ReactNode) =>
  render(
    <MemoryRouter>
      <ThemeProvider theme={createTheme()}>{node}</ThemeProvider>
    </MemoryRouter>,
  );

const score = (evaluatorName: string, value: number): MonitorScore => ({
  evaluatorName,
  level: "trace",
  score: value,
  runId: "r-1",
  monitor: "Quality",
  createdAt: "2026-12-16T10:00:00Z",
});

describe("TraceTitleMeta", () => {
  it("shows the conversation, which filters the list to it, then the trace ID", () => {
    const onConversationSelect = vi.fn();
    const { container } = wrap(
      <TraceTitleMeta
        traceId="t-1"
        conversationId="conv-42"
        onConversationSelect={onConversationSelect}
      />,
    );
    expect(container).toHaveTextContent("conv-42/t-1");
    fireEvent.click(screen.getByRole("button", { name: "Filter by conversation conv-42" }));
    expect(onConversationSelect).toHaveBeenCalledWith("conv-42");
    expect(screen.getByRole("button", { name: "Copy trace ID" })).toBeInTheDocument();
  });

  it("shows only the trace ID when the trace has no conversation", () => {
    const { container } = wrap(<TraceTitleMeta traceId="t-1" />);
    expect(container).toHaveTextContent(/^t-1$/);
    expect(screen.queryByRole("button", { name: /Filter by conversation/ })).toBeNull();
  });
});

describe("TraceSummary without monitors", () => {
  it("links to creating a monitor when the agent has none and the trace has no scores", () => {
    wrap(<TraceSummary scores={[]} hasNoMonitors createMonitorPath="/monitor/create" />);
    expect(screen.getByRole("note", { name: "No monitors" })).toHaveTextContent(
      "Evaluate this agent with a monitor",
    );
    expect(screen.getByRole("link", { name: "Create monitor" })).toHaveAttribute(
      "href",
      "/monitor/create",
    );
  });

  it("offers no link to a viewer who may not create monitors", () => {
    wrap(<TraceSummary scores={[]} hasNoMonitors />);
    expect(screen.getByRole("note", { name: "No monitors" })).toHaveTextContent(
      "Ask someone who manages monitors",
    );
    expect(screen.queryByRole("link", { name: "Create monitor" })).toBeNull();
  });

  it("shows the trace's scores in one row instead, even when its monitor is gone", () => {
    wrap(
      <TraceSummary
        scores={[score("Trace latency", 0.94), score("Token efficiency", 1)]}
        hasNoMonitors
        createMonitorPath="/monitor/create"
      />,
    );
    expect(screen.queryByRole("note", { name: "No monitors" })).toBeNull();
    expect(screen.getAllByRole("listitem")).toHaveLength(2);
    expect(screen.getByRole("list", { name: "Trace scores" })).toHaveStyle({ display: "flex" });
  });

  it("shows nothing about monitors while the agent has them", () => {
    wrap(<TraceSummary scores={[]} createMonitorPath="/monitor/create" />);
    expect(screen.queryByRole("note", { name: "No monitors" })).toBeNull();
  });
});
