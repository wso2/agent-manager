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
import type { TraceOverview } from "@agent-management-platform/types";

// api-client and shared-component crash at import time outside an app shell.
vi.mock("@agent-management-platform/api-client", () => ({
  useListAgentDeployments: vi.fn(() => ({ data: undefined })),
  useTraceList: vi.fn(),
  useRuntimeConfig: vi.fn(() => ({ data: { modules: ["ai-gateway"] } })),
}));
vi.mock("@agent-management-platform/shared-component", () => ({
  NESTED_CARD_SX: {},
  DonutIcon: () => null,
  getDonutColorForPercent: () => "success",
  useAgentSetupState: vi.fn(() => ({ status: "done", isA2A: false })),
  SectionHeader: ({ title, viewAllHref }: { title?: string; viewAllHref?: string }) => (
    <div>
      {title && <h2>{title}</h2>}
      {viewAllHref && <a href={viewAllHref}>View all</a>}
    </div>
  ),
}));
vi.mock("@wso2/oxygen-ui-charts-react", () => ({ AreaChart: () => null }));

import { useRuntimeConfig, useTraceList } from "@agent-management-platform/api-client";
import { useAgentSetupState } from "@agent-management-platform/shared-component";
import { EnvObservabilitySection } from "./EnvObservabilitySection";

const trace = (traceId: string, extra: Partial<TraceOverview> = {}): TraceOverview => ({
  traceId,
  rootSpanId: `${traceId}-root`,
  rootSpanName: "agent",
  startTime: "2026-10-01T10:00:00Z",
  endTime: "2026-10-01T10:00:01Z",
  durationInNanos: 1_000_000_000,
  spanCount: 3,
  ...extra,
});

/** Renders the section over traces and returns the Success Rate value. */
function successRate(traces: TraceOverview[]) {
  vi.mocked(useTraceList).mockReturnValue({
    traceList: { traces, totalCount: traces.length },
    isLoading: false,
  } as unknown as ReturnType<typeof useTraceList>);
  render(
    <ThemeProvider theme={createTheme()}>
      <EnvObservabilitySection orgId="o" projectId="p" agentId="a" envId="dev" external />
    </ThemeProvider>,
  );
  return screen.getByText("Success rate").nextElementSibling?.textContent;
}

beforeEach(() => vi.clearAllMocks());

describe("EnvObservabilitySection success rate", () => {
  it("shows no rate when no trace reports a status", () => {
    expect(successRate([trace("t1"), trace("t2")])).toBe("—");
  });

  it("counts the traces that report a status", () => {
    expect(
      successRate([
        trace("t1", { status: { errorCount: 0 } }),
        trace("t2", { status: { errorCount: 2 } }),
        trace("t3"),
      ]),
    ).toBe("50.0%");
  });
});

describe("EnvObservabilitySection without traces", () => {
  it("says the last 24 hours are empty instead of showing empty metrics", () => {
    vi.mocked(useTraceList).mockReturnValue({
      traceList: { traces: [], totalCount: 0 },
      isLoading: false,
    } as unknown as ReturnType<typeof useTraceList>);
    render(
      <ThemeProvider theme={createTheme()}>
        <EnvObservabilitySection orgId="o" projectId="p" agentId="a" envId="dev" external />
      </ThemeProvider>,
    );
    expect(screen.getByText("No traces in the last 24 hours")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "View all" })).toBeInTheDocument();
    expect(screen.queryByText("Success rate")).not.toBeInTheDocument();
  });

  it("shows a load error, not an empty window, when the traces fail to load", () => {
    vi.mocked(useTraceList).mockReturnValue({
      traceList: undefined,
      isLoading: false,
      isError: true,
    } as unknown as ReturnType<typeof useTraceList>);
    render(
      <ThemeProvider theme={createTheme()}>
        <EnvObservabilitySection orgId="o" projectId="p" agentId="a" envId="dev" external />
      </ThemeProvider>,
    );
    expect(screen.getByRole("alert")).toHaveTextContent("Couldn't load traces");
    expect(screen.queryByText("No traces in the last 24 hours")).not.toBeInTheDocument();
  });

  it("shows the empty notice when AI Gateway is off, though setup never settles", () => {
    vi.mocked(useAgentSetupState).mockReturnValueOnce({ status: "loading", isA2A: false });
    vi.mocked(useRuntimeConfig).mockReturnValueOnce({
      data: { modules: ["observability"] },
    } as unknown as ReturnType<typeof useRuntimeConfig>);
    vi.mocked(useTraceList).mockReturnValue({
      traceList: { traces: [], totalCount: 0 },
      isLoading: false,
    } as unknown as ReturnType<typeof useTraceList>);
    render(
      <ThemeProvider theme={createTheme()}>
        <EnvObservabilitySection orgId="o" projectId="p" agentId="a" envId="dev" external />
      </ThemeProvider>,
    );
    expect(screen.getByText("No traces in the last 24 hours")).toBeInTheDocument();
  });

  describe("layout around the setup checklist", () => {
    const renderWithTraces = (status: "loading" | "needed" | "done", isLoading = false) => {
      vi.mocked(useAgentSetupState).mockReturnValue({ status, isA2A: false });
      vi.mocked(useTraceList).mockReturnValue({
        traceList: isLoading ? undefined : { traces: [trace("t1")], totalCount: 1 },
        isLoading,
      } as unknown as ReturnType<typeof useTraceList>);
      const theme = createTheme();
      const { container } = render(
        <ThemeProvider theme={theme}>
          <EnvObservabilitySection orgId="o" projectId="p" agentId="a" envId="dev" external />
        </ThemeProvider>,
      );
      const card = screen.getByRole("heading", { name: "Traces" }).closest(".MuiCard-root");
      return { container, card, gap: theme.spacing(1.5) };
    };

    it("keeps its gap to the agent map's placeholder while the setup state loads", () => {
      const { container, card, gap } = renderWithTraces("loading", true);
      // No divider under a checklist that isn't there yet.
      expect(container.firstElementChild?.tagName).not.toBe("HR");
      expect(card).toHaveStyle({ marginBottom: gap });
    });

    it("sits under a divider, flush, once the checklist shows", () => {
      const { container, card } = renderWithTraces("needed");
      expect(container.firstElementChild?.tagName).toBe("HR");
      expect(card).toHaveStyle({ marginBottom: "0px" });
    });

    it("keeps its gap when there is no checklist", () => {
      const { container, card, gap } = renderWithTraces("done");
      expect(container.firstElementChild?.tagName).not.toBe("HR");
      expect(card).toHaveStyle({ marginBottom: gap });
    });
  });

  it("holds back the empty notice while the checklist may still show", () => {
    vi.mocked(useAgentSetupState).mockReturnValueOnce({ status: "loading", isA2A: false });
    vi.mocked(useTraceList).mockReturnValue({
      traceList: { traces: [], totalCount: 0 },
      isLoading: false,
    } as unknown as ReturnType<typeof useTraceList>);
    const { container } = render(
      <ThemeProvider theme={createTheme()}>
        <EnvObservabilitySection orgId="o" projectId="p" agentId="a" envId="dev" external />
      </ThemeProvider>,
    );
    expect(container).toBeEmptyDOMElement();
  });

  it("shows nothing while the agent's setup checklist is up", () => {
    vi.mocked(useAgentSetupState).mockReturnValueOnce({ status: "needed", isA2A: false });
    vi.mocked(useTraceList).mockReturnValue({
      traceList: { traces: [], totalCount: 0 },
      isLoading: false,
    } as unknown as ReturnType<typeof useTraceList>);
    const { container } = render(
      <ThemeProvider theme={createTheme()}>
        <EnvObservabilitySection orgId="o" projectId="p" agentId="a" envId="dev" external />
      </ThemeProvider>,
    );
    expect(container).toBeEmptyDOMElement();
  });
});
