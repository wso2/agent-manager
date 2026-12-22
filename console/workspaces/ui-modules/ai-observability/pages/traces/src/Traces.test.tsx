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

import { useEffect } from "react";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { format } from "date-fns";
import { ThemeProvider, createTheme } from "@wso2/oxygen-ui";
import type {
  TraceExportResponse,
  TraceFilters,
  TraceOverview,
} from "@agent-management-platform/types";

// api-client crashes at import time outside a configured app shell, and
// EnvironmentSelector pulls it in; stub both at the module boundary.
vi.mock("@agent-management-platform/api-client", () => ({
  useTraceList: vi.fn(),
  useExportTraces: vi.fn(() => ({ mutateAsync: vi.fn(), isPending: false })),
  useGetOrganization: vi.fn(() => ({
    data: { name: "ns", handle: "ns" },
    isPending: false,
    isSuccess: true,
  })),
  useGetAgent: vi.fn(() => ({ data: { uuid: "agent-uuid" }, isPending: false, isSuccess: true })),
  useListEnvironments: vi.fn(() => ({
    data: [{ name: "dev" }],
    isPending: false,
    isSuccess: true,
  })),
  isObserverConfigured: vi.fn(() => true),
  useAgentSetup: vi.fn(() => ({ data: undefined })),
  useTrack: vi.fn(() => ({ track: vi.fn() })),
  ConsoleAction: { TraceOpened: "trace_opened", DownloadArtifact: "download_artifact" },
  useTrace: vi.fn(() => ({ data: undefined, isLoading: true, isTruncated: false })),
  useSpanDetail: vi.fn(() => ({ data: undefined, isLoading: false })),
  useListMonitors: vi.fn(() => ({ data: undefined })),
}));
vi.mock("@agent-management-platform/feature-management", () => ({
  useFeatureAccess: vi.fn(() => false),
}));
vi.mock("@agent-management-platform/shared-component", () => ({
  EnvironmentSelector: () => null,
  copyToClipboard: vi.fn(() => Promise.resolve(true)),
}));

import {
  useAgentSetup,
  useExportTraces,
  useListMonitors,
  useTrace,
  useTraceList,
} from "@agent-management-platform/api-client";
import { useFeatureAccess } from "@agent-management-platform/feature-management";
import { copyToClipboard } from "@agent-management-platform/shared-component";
import { TracesComponent } from "./Traces.Component";
import {
  appliedFilters,
  customError,
  isDraftValid,
  latencyInputValue,
  parseCountInput,
  parseLatencyInput,
  parseTraceFilters,
  traceFilterChips,
  withTraceFilters,
} from "./traceFilters";
import { parseTraceColumns } from "./traceColumns";
import { DEFAULT_TRACE_TIME, formatCustomRange } from "./traceTime";

const mockUseTraceList = vi.mocked(useTraceList);

const makeTrace = (
  traceId: string,
  errorCount = 0,
  extra: Partial<TraceOverview> = {},
): TraceOverview => ({
  traceId,
  rootSpanId: `${traceId}-root`,
  rootSpanName: `root ${traceId}`,
  rootSpanKind: "agent",
  startTime: "2026-10-01T10:00:00Z",
  endTime: "2026-10-01T10:00:05Z",
  durationInNanos: 5_000_000_000,
  spanCount: 12,
  status: { errorCount },
  ...extra,
} as TraceOverview);

// The filtered list keeps only t-err; the unfiltered list holds both.
const ALL = [
  makeTrace("t-err", 1, {
    conversationId: "conv-1",
    models: ["gpt-4o"],
    tools: ["get_weather", "search"],
    failedTools: ["search"],
    mcpServers: ["github-mcp-server"],
  }),
  makeTrace("t-ok", 0, { models: [], tools: [], failedTools: [], mcpServers: [] }),
];
// Older than the default hour, so only a custom window holds it.
const OLD = makeTrace("t-old");
const listCache = new Map<string, unknown>();
/** Cached list data; status=error and conversationId narrow it, and a custom window adds t-old. */
const listFor = (filters: TraceFilters = {}, customStart?: string) => {
  const key = JSON.stringify([filters, !!customStart]);
  if (!listCache.has(key)) {
    let traces = customStart ? [...ALL, OLD] : ALL;
    if (filters.status === "error") traces = traces.filter((t) => t.status?.errorCount);
    if (filters.conversationId) {
      traces = traces.filter((t) => t.conversationId === filters.conversationId);
    }
    listCache.set(key, {
      traces,
      totalCount: traces.length,
      fetchedRange: { startTime: "2026-10-01T09:00:00Z", endTime: "2026-10-01T11:00:00Z" },
    });
  }
  return listCache.get(key);
};

const lastFilters = () => mockUseTraceList.mock.lastCall?.[9]?.filters;

// Each URL search the page showed, in order, so tests can count updates.
const searchHistory: string[] = [];

// Hook fields a test can override, such as hasMore.
let hookOverrides: Record<string, unknown> = {};
const loadMore = vi.fn();

// jsdom has no IntersectionObserver; tests capture each observer and trigger it by hand.
const observers: { callback: IntersectionObserverCallback; targets: Element[]; live: boolean }[] =
  [];
class FakeIntersectionObserver {
  private record: (typeof observers)[number];
  constructor(callback: IntersectionObserverCallback) {
    this.record = { callback, targets: [], live: true };
    observers.push(this.record);
  }
  observe(target: Element) {
    this.record.targets.push(target);
  }
  unobserve() {}
  disconnect() {
    this.record.live = false;
  }
  takeRecords() {
    return [];
  }
}
vi.stubGlobal("IntersectionObserver", FakeIntersectionObserver);

// Reports every observed sentinel as in view.
const scrollToSentinel = () =>
  act(() => {
    for (const o of observers.filter((x) => x.live)) {
      const entries = o.targets.map((target) => ({ isIntersecting: true, target }));
      o.callback(entries as unknown as IntersectionObserverEntry[], {} as IntersectionObserver);
    }
  });

beforeEach(() => {
  vi.clearAllMocks();
  listCache.clear();
  observers.length = 0;
  searchHistory.length = 0;
  hookOverrides = {};
  mockUseTraceList.mockImplementation((...args) => ({
    data: listFor(args[9]?.filters, args[7]),
    isLoading: false,
    refetch: vi.fn(),
    isRefetching: false,
    loadMore,
    isLoadingMore: false,
    hasMore: false,
    ...hookOverrides,
  }) as unknown as ReturnType<typeof useTraceList>);
});

/** Renders the current URL search so tests can read it, and records each one. */
function SearchProbe() {
  const location = useLocation();
  useEffect(() => {
    searchHistory.push(location.search);
  }, [location]);
  return <div data-testid="search">{location.search}</div>;
}
const currentParams = () => new URLSearchParams(screen.getByTestId("search").textContent ?? "");

/** The traces page at the given search string. */
const pageTree = (search: string) => (
    <ThemeProvider theme={createTheme()}>
      <MemoryRouter initialEntries={[`/org/o/project/p/agents/a/environment/dev/traces${search}`]}>
        <Routes>
          <Route
            path="/org/:orgId/project/:projectId/agents/:agentId/environment/:envId/traces"
            element={
              <>
                <TracesComponent />
                <SearchProbe />
              </>
            }
          />
        </Routes>
      </MemoryRouter>
    </ThemeProvider>
);

/** Renders the traces page; rerenderPage re-reads hookOverrides, as a hook state change would. */
const renderPage = (search = "") => {
  const view = render(pageTree(search));
  return { ...view, rerenderPage: () => view.rerender(pageTree(search)) };
};

// hidden: an open trace drawer marks the page behind it aria-hidden.
const filtersButton = () => screen.getByRole("button", { name: "Filters", hidden: true });
const openFilters = () => fireEvent.click(filtersButton());
const queryDrawer = () => screen.queryByRole("complementary", { name: "Filters" });
const drawer = () => screen.getByRole("complementary", { name: "Filters" });
const pillGroup = (label: string) => within(drawer()).getByRole("group", { name: label });
const pill = (group: string, name: string) =>
  within(pillGroup(group)).getByRole("button", { name });
const pickPill = (group: string, name: string) => fireEvent.click(pill(group, name));
const pillLabels = (group: string) =>
  within(pillGroup(group)).getAllByRole("button").map((b) => b.textContent);
const pressedPill = (group: string) =>
  within(pillGroup(group))
    .getAllByRole("button")
    .filter((b) => b.getAttribute("aria-pressed") === "true")
    .map((b) => b.textContent);
const drawerField = (name: string) => within(drawer()).getByRole("textbox", { name });
const typeInto = (name: string, value: string) =>
  fireEvent.change(drawerField(name), { target: { value } });
const applyButton = () => within(drawer()).getByRole("button", { name: "Filter" });
const applyFilters = () => fireEvent.click(applyButton());
const toolFailedBox = () =>
  within(drawer()).getByRole("checkbox", { name: "Only traces where a tool call failed" });
// Chips carry their full label as the title.
const chip = (label: string) => screen.queryByTitle(label);
const clearAllButton = () => screen.queryByRole("button", { name: "Clear all" });

describe("trace list load errors", () => {
  it("shows why the list didn't load, not an empty list, and keeps rows an earlier load gave", () => {
    hookOverrides = { data: { traces: [], totalCount: 0 }, error: new Error("the trace store didn't answer") };
    const { rerenderPage } = renderPage();
    expect(screen.getByText("Couldn't load the traces")).toBeInTheDocument();
    expect(screen.getByText("the trace store didn't answer")).toBeInTheDocument();
    expect(screen.queryByText("No traces found!")).not.toBeInTheDocument();

    hookOverrides = { error: new Error("the trace store didn't answer") };
    rerenderPage();
    expect(screen.queryByText("Couldn't load the traces")).not.toBeInTheDocument();
    expect(screen.getByText("t-ok")).toBeInTheDocument();
  });
});

describe("shared plane that isn't connected", () => {
  const setup = (data?: { plane: string; connected?: boolean }) =>
    vi.mocked(useAgentSetup).mockImplementation(
      () => ({ data }) as unknown as ReturnType<typeof useAgentSetup>,
    );
  afterEach(() => setup());

  it("keeps the page and warns that its traces may not be kept", () => {
    setup({ plane: "shared", connected: false });
    const { rerenderPage } = renderPage();
    const warning = /The shared plane's observability-controller hasn't connected to ACP/;
    expect(screen.getByText(warning)).toBeInTheDocument();
    expect(screen.getByText("t-ok")).toBeInTheDocument();

    setup({ plane: "shared", connected: true });
    rerenderPage();
    expect(screen.queryByText(warning)).not.toBeInTheDocument();
  });
});

describe("trace score filter", () => {
  it("reads the score params, drops bad ones, and writes them back", () => {
    const parsed = parseTraceFilters(new URLSearchParams(
      "minScore=0.5&maxScore=0.9&evaluator=%20Helpfulness%20&scoreLevel=span",
    ));
    expect(parsed).toEqual({
      minScore: 0.5, maxScore: 0.9, evaluator: "Helpfulness", scoreLevel: "span",
    });
    expect(withTraceFilters(new URLSearchParams(), parsed).toString()).toBe(
      "minScore=0.5&maxScore=0.9&evaluator=Helpfulness&scoreLevel=span",
    );
    for (const bad of ["minScore=2", "minScore=abc", "minScore=-0.1", "scoreLevel=other"]) {
      expect(parseTraceFilters(new URLSearchParams(bad))).toEqual({});
    }
    expect(parseTraceFilters(new URLSearchParams("minScore=0.8&maxScore=0.2"))).toEqual({
      minScore: 0.8,
    });
  });

  it("shows the score fields as one chip that clears them all", () => {
    const chips = traceFilterChips({ minScore: 0.5, evaluator: "Helpfulness", scoreLevel: "span" });
    expect(chips).toHaveLength(1);
    expect(chips[0].label).toBe("Score: ≥ 50%, Helpfulness, any span");
    expect(chips[0].alsoClears).toEqual(["maxScore", "evaluator", "scoreLevel"]);
  });
});

describe("trace scores on the page", () => {
  /** Grants the given access keys, and only those. */
  const grant = (...keys: string[]) =>
    vi.mocked(useFeatureAccess).mockImplementation((key) => keys.includes(key));
  const SCORED = makeTrace("t-scored", 0, {
    scores: {
      mean: 0.8,
      count: 1,
      skippedCount: 0,
      evaluators: [{ monitorId: "m-1", evaluatorName: "Helpfulness", level: "trace", mean: 0.8, count: 1, skippedCount: 0 }],
    },
  });

  afterEach(() => {
    vi.mocked(useFeatureAccess).mockImplementation(() => false);
    vi.mocked(useListMonitors).mockImplementation(
      () => ({ data: undefined }) as unknown as ReturnType<typeof useListMonitors>,
    );
  });

  it("drops a score filter in the address for a user who may not read scores", () => {
    renderPage("?timeRange=1h&minScore=0.5&evaluator=Helpfulness");
    expect(lastFilters()).toEqual({});
    expect(mockUseTraceList.mock.lastCall?.[9]?.includeScores).toBe(false);
    expect(screen.queryByTitle(/^Score:/)).not.toBeInTheDocument();
    expect(screen.queryByRole("columnheader", { name: "Score" })).not.toBeInTheDocument();
    openFilters();
    expect(within(drawer()).queryByRole("group", { name: "Score at least" })).not.toBeInTheDocument();
  });

  it("keeps the score filter, asks for scores and shows the Score column with score_read", () => {
    grant("score_read");
    hookOverrides = {
      data: {
        traces: [SCORED],
        totalCount: 1,
        fetchedRange: { startTime: "2026-10-01T09:00:00Z", endTime: "2026-10-01T11:00:00Z" },
      },
    };
    renderPage("?timeRange=1h&minScore=0.5&evaluator=Helpfulness");
    expect(lastFilters()).toEqual({ minScore: 0.5, evaluator: "Helpfulness" });
    expect(mockUseTraceList.mock.lastCall?.[9]?.includeScores).toBe(true);
    expect(chip("Score: ≥ 50%, Helpfulness")).toBeInTheDocument();
    expect(screen.getByRole("columnheader", { name: "Score" })).toBeInTheDocument();
    expect(within(screen.getByText("t-scored").closest("tr")!).getByText("80%")).toBeInTheDocument();
  });

  it("offers the evaluators of the agent's monitors, and writes the picked filter to the URL", () => {
    grant("score_read", "monitor_read");
    vi.mocked(useListMonitors).mockImplementation(
      () =>
        ({
          data: { monitors: [{ evaluators: [{ identifier: "h", displayName: "Helpfulness" }] }] },
        }) as unknown as ReturnType<typeof useListMonitors>,
    );
    renderPage("?timeRange=1h");
    openFilters();
    expect(pillLabels("Evaluator")).toEqual(["Any", "Helpfulness"]);
    pickPill("Score at least", "≥ 70%");
    pickPill("Evaluator", "Helpfulness");
    pickPill("Scores of", "Any span");
    applyFilters();
    expect(currentParams().get("minScore")).toBe("0.7");
    expect(currentParams().get("evaluator")).toBe("Helpfulness");
    expect(currentParams().get("scoreLevel")).toBe("span");
  });

  it("blocks Filter while the lowest score is above the highest", () => {
    grant("score_read");
    renderPage("?timeRange=1h");
    openFilters();
    pickPill("Score at least", "≥ 90%");
    pickPill("Score at most", "≤ 30%");
    expect(within(drawer()).getByText("The lowest score is above the highest")).toBeInTheDocument();
    expect(applyButton()).toBeDisabled();
  });

  it("clears every score field with the Score chip's ×", () => {
    grant("score_read");
    renderPage("?timeRange=1h&minScore=0.5&maxScore=0.9&evaluator=Helpfulness&scoreLevel=span");
    fireEvent.click(screen.getByRole("button", { name: /^Remove Score:/ }));
    for (const key of ["minScore", "maxScore", "evaluator", "scoreLevel"]) {
      expect(currentParams().has(key)).toBe(false);
    }
  });
});

describe("trace filter URL parsing", () => {
  it("keeps valid params and drops ones the API would reject", () => {
    expect(
      parseTraceFilters(
        new URLSearchParams(
          "status=error&minDurationMs=5000&minTokens=5k&minSpanCount=-1&model=%20gpt-4o%20&conversationId=",
        ),
      ),
    ).toEqual({ status: "error", minDurationMs: 5000, model: "gpt-4o" });
    expect(parseTraceFilters(new URLSearchParams("status=failed&minTokens=0"))).toEqual({
      minTokens: 0,
    });
    const atLimit = "a".repeat(256);
    expect(
      parseTraceFilters(new URLSearchParams({ model: atLimit, conversationId: `${atLimit}b` })),
    ).toEqual({ model: atLimit });
  });

  it("labels chips for people", () => {
    expect(
      traceFilterChips({ minDurationMs: 5000, minTokens: 10000, minSpanCount: 20 }).map(
        (c) => c.label,
      ),
    ).toEqual(["Latency ≥ 5s", "Tokens ≥ 10k", "Steps ≥ 20"]);
  });

  it("splits each chip into a name and a value", () => {
    expect(
      traceFilterChips({
        status: "error",
        minDurationMs: 5000,
        model: "gpt-4o",
        tool: "reset_password",
      }).map((c) => [c.name, c.value]),
    ).toEqual([
      ["Status", "Error"],
      ["Latency", "≥ 5s"],
      ["Model", "gpt-4o"],
      ["Tool", "reset_password"],
    ]);
    expect(traceFilterChips({ toolError: true }).map((c) => [c.name, c.value])).toEqual([
      ["Tool", "any failed"],
    ]);
  });

  it("shows the year in a custom chip only outside this year", () => {
    const year = new Date().getFullYear();
    const at = (y: number, h: number) => new Date(y, 11, 3, h, 0).toISOString();
    expect(formatCustomRange(at(year, 10), at(year, 11))).not.toContain(String(year));
    expect(formatCustomRange(at(year - 1, 10), at(year - 1, 11))).toContain(String(year - 1));
  });

  it("puts the time chip after status, fixed only at the default hour", () => {
    expect(
      traceFilterChips({ status: "ok", model: "gpt-4o" }, { preset: "6h" }).map((c) => c.label),
    ).toEqual(["Status: Success", "Time: Last 6 hours", "Model: gpt-4o"]);
    expect(traceFilterChips({}, { preset: "6h" })[0].fixed).toBe(false);
    expect(traceFilterChips({}, DEFAULT_TRACE_TIME)[0]).toMatchObject({
      label: "Time: Last 1 hour",
      fixed: true,
    });
  });
});

describe("custom threshold parsing", () => {
  it("reads latency as seconds and stores whole ms", () => {
    expect(parseLatencyInput("2.5")).toBe(2500);
    expect(parseLatencyInput(" 30 ")).toBe(30000);
    expect(parseLatencyInput(".5")).toBe(500);
    expect(parseLatencyInput("0")).toBe(0);
    for (const bad of ["", "-1", "5k", "1e3", "2.5s", "1,5"]) {
      expect(parseLatencyInput(bad)).toBeUndefined();
    }
  });

  it("reads tokens and steps as whole non-negative numbers", () => {
    expect(parseCountInput("7500")).toBe(7500);
    expect(parseCountInput("0")).toBe(0);
    for (const bad of ["", "-1", "5k", "1e3", "2.5"]) {
      expect(parseCountInput(bad)).toBeUndefined();
    }
  });

  it("prefills a custom field in the field's unit", () => {
    expect(latencyInputValue(2500)).toBe("2.5");
  });

  it("applies a draft with custom values parsed, text trimmed and status kept", () => {
    expect(
      appliedFilters({
        filters: {
          status: "error",
          minDurationMs: 1000,
          model: " gpt-4o ",
          conversationId: "  ",
          toolError: false,
        },
        custom: { minDurationMs: "2.5" },
        time: DEFAULT_TRACE_TIME,
      }),
    ).toEqual({ status: "error", minDurationMs: 2500, model: "gpt-4o" });
  });

  it("marks a custom value the field can't read as invalid", () => {
    const draft = { filters: {}, custom: { minDurationMs: "5k" }, time: DEFAULT_TRACE_TIME };
    expect(customError(draft, "minDurationMs")).toBe("Enter seconds, like 2.5");
    expect(isDraftValid(draft, DEFAULT_TRACE_TIME)).toBe(false);
    expect(isDraftValid({ ...draft, custom: { minDurationMs: "2.5" } }, DEFAULT_TRACE_TIME))
      .toBe(true);
  });
});

describe("TracesComponent filters", () => {
  it("reproduces a pasted URL's filters in the request, the chips and the panel", () => {
    renderPage("?timeRange=1h&status=error&minDurationMs=5000&model=gpt-4o&minTokens=abc");

    expect(lastFilters()).toEqual({ status: "error", minDurationMs: 5000, model: "gpt-4o" });
    expect(chip("Status: Error")).toBeInTheDocument();
    expect(chip("Latency ≥ 5s")).toBeInTheDocument();
    expect(chip("Model: gpt-4o")).toBeInTheDocument();
    expect(screen.queryByTitle(/^Tokens ≥/)).not.toBeInTheDocument();
    openFilters();
    expect(pressedPill("Status")).toEqual(["Errors"]);
  });

  it("writes a picked filter to the URL under the API param name", () => {
    renderPage("?timeRange=1h&limit=20");

    openFilters();
    pickPill("Latency at least", "10s");
    pickPill("Tokens at least", "5k");
    applyFilters();

    const params = currentParams();
    expect(params.get("minDurationMs")).toBe("10000");
    expect(params.get("minTokens")).toBe("5000");
    expect(params.get("timeRange")).toBe("1h");
    expect(params.get("limit")).toBe("20");
    expect(lastFilters()).toEqual({ minDurationMs: 10000, minTokens: 5000 });
  });

  it("applies text filters on Enter or Filter, not per keystroke", () => {
    renderPage();

    openFilters();
    typeInto("Model", "gpt-4o");
    expect(currentParams().get("model")).toBeNull();
    fireEvent.keyDown(drawerField("Model"), { key: "Enter" });
    expect(currentParams().get("model")).toBe("gpt-4o");
    expect(queryDrawer()).not.toBeInTheDocument();

    openFilters();
    typeInto("Conversation ID", " conv-1 ");
    expect(currentParams().get("conversationId")).toBeNull();
    applyFilters();
    expect(currentParams().get("conversationId")).toBe("conv-1");
  });

  it("caps the text filters at the API's 256 characters", () => {
    renderPage();

    openFilters();
    for (const name of ["Model", "Tool called", "MCP server", "Conversation ID"]) {
      expect(drawerField(name)).toHaveAttribute("maxLength", "256");
    }
  });

  it("removes only the chip's filter, and Clear all removes the rest", () => {
    renderPage("?timeRange=1h&status=error&minSpanCount=20&model=gpt-4o");

    fireEvent.click(screen.getByLabelText("Remove Steps ≥ 20"));
    let params = currentParams();
    expect(params.get("minSpanCount")).toBeNull();
    expect(params.get("status")).toBe("error");
    expect(params.get("model")).toBe("gpt-4o");

    fireEvent.click(screen.getByRole("button", { name: "Clear all" }));
    params = currentParams();
    expect(params.get("status")).toBeNull();
    expect(params.get("model")).toBeNull();
    expect(params.get("timeRange")).toBe("1h");
    expect(lastFilters()).toEqual({});
  });

  it("hides Clear all with a single active filter, status included", () => {
    const { unmount } = renderPage("?status=ok");
    expect(chip("Status: Success")).toBeInTheDocument();
    expect(clearAllButton()).not.toBeInTheDocument();
    unmount();

    renderPage("?model=gpt-4o");
    expect(clearAllButton()).not.toBeInTheDocument();
  });

  it("keeps the trace drawer open when its trace is still in the filtered list", () => {
    renderPage("?selectedTrace=t-err");
    // The drawer's summary links the trace's conversation too; both filter alike.
    const links = screen.getAllByRole("button", {
      name: "Filter by conversation conv-1",
      hidden: true,
    });
    expect(links).toHaveLength(2);
    fireEvent.click(links[1]);
    expect(currentParams().get("conversationId")).toBe("conv-1");
    expect(currentParams().get("selectedTrace")).toBe("t-err");
  });

  it("closes the trace drawer when a filter drops its trace", () => {
    renderPage("?selectedTrace=t-ok");
    fireEvent.click(
      screen.getByRole("button", { name: "Filter by conversation conv-1", hidden: true }),
    );
    expect(currentParams().get("conversationId")).toBe("conv-1");
    expect(currentParams().get("selectedTrace")).toBeNull();
  });

  it("writes status=error from Errors, and All removes it", () => {
    renderPage("?timeRange=1h");

    openFilters();
    expect(pressedPill("Status")).toEqual(["All"]);
    pickPill("Status", "Errors");
    applyFilters();
    expect(currentParams().get("status")).toBe("error");
    expect(lastFilters()).toEqual({ status: "error" });
    openFilters();
    pickPill("Status", "Success");
    applyFilters();
    expect(currentParams().get("status")).toBe("ok");
    openFilters();
    pickPill("Status", "All");
    applyFilters();
    expect(currentParams().toString()).toBe("timeRange=1h");
    expect(lastFilters()).toEqual({});
  });

  it("applies drawer picks only on Filter, in one URL update, then closes and shows chips", () => {
    renderPage("?timeRange=1h");

    openFilters();
    expect(filtersButton()).toHaveAttribute("aria-expanded", "true");
    pickPill("Latency at least", "5s");
    typeInto("Model", "gpt-4o");
    expect(currentParams().toString()).toBe("timeRange=1h");
    expect(lastFilters()).toEqual({});

    const updates = searchHistory.length;
    applyFilters();
    expect(searchHistory.length).toBe(updates + 1);
    const params = currentParams();
    expect(params.get("minDurationMs")).toBe("5000");
    expect(params.get("model")).toBe("gpt-4o");
    expect(queryDrawer()).not.toBeInTheDocument();
    expect(filtersButton()).toHaveAttribute("aria-expanded", "false");
    expect(chip("Latency ≥ 5s")).toBeInTheDocument();
    expect(chip("Model: gpt-4o")).toBeInTheDocument();
  });

  it("writes nothing when the applied draft equals the URL's filters", () => {
    renderPage("?timeRange=1h&minDurationMs=5000");

    openFilters();
    const updates = searchHistory.length;
    applyFilters();
    expect(searchHistory.length).toBe(updates);
    expect(queryDrawer()).not.toBeInTheDocument();
  });

  it("discards the draft on the close button and on Escape", () => {
    renderPage("?timeRange=1h");

    openFilters();
    pickPill("Latency at least", "5s");
    pickPill("Status", "Errors");
    pickPill("Time range", "6 hours");
    fireEvent.click(within(drawer()).getByRole("button", { name: "Close filters" }));
    expect(queryDrawer()).not.toBeInTheDocument();
    expect(filtersButton()).toHaveFocus();
    expect(currentParams().toString()).toBe("timeRange=1h");
    openFilters();
    expect(pressedPill("Latency at least")).toEqual(["Any"]);
    expect(pressedPill("Status")).toEqual(["All"]);
    expect(pressedPill("Time range")).toEqual(["1 hour"]);

    typeInto("Model", "gpt-4o");
    pickPill("Status", "Success");
    fireEvent.keyDown(drawerField("Model"), { key: "Escape" });
    expect(queryDrawer()).not.toBeInTheDocument();
    expect(filtersButton()).toHaveFocus();
    expect(currentParams().toString()).toBe("timeRange=1h");
    openFilters();
    expect(drawerField("Model")).toHaveValue("");
    expect(pressedPill("Status")).toEqual(["All"]);
  });

  it("resets the draft to All and 1 hour with no filters, applying nothing until Filter", () => {
    const search = "timeRange=6h&status=error&minDurationMs=5000&model=gpt-4o&toolError=true";
    renderPage(`?${search}`);

    openFilters();
    fireEvent.click(within(drawer()).getByRole("button", { name: "Reset" }));
    expect(pressedPill("Status")).toEqual(["All"]);
    expect(pressedPill("Time range")).toEqual(["1 hour"]);
    expect(pressedPill("Latency at least")).toEqual(["Any"]);
    expect(drawerField("Model")).toHaveValue("");
    expect(toolFailedBox()).not.toBeChecked();
    expect(currentParams().toString()).toBe(search);

    applyFilters();
    expect(currentParams().toString()).toBe("timeRange=1h");
    expect(lastFilters()).toEqual({});
  });

  it("opens the drawer on the URL's values from a chip, and its × removes without opening", () => {
    renderPage("?timeRange=1h&minDurationMs=5000&model=gpt-4o");

    fireEvent.click(chip("Latency ≥ 5s")!);
    expect(pressedPill("Latency at least")).toEqual(["5s"]);
    expect(drawerField("Model")).toHaveValue("gpt-4o");
    fireEvent.click(within(drawer()).getByRole("button", { name: "Close filters" }));

    fireEvent.click(screen.getByRole("button", { name: "Remove Model: gpt-4o" }));
    expect(currentParams().get("model")).toBeNull();
    expect(currentParams().get("minDurationMs")).toBe("5000");
    expect(queryDrawer()).not.toBeInTheDocument();
  });

  it("applies a chip's × and Clear all straight away while the drawer is open", () => {
    renderPage("?timeRange=6h&status=error&minDurationMs=5000&model=gpt-4o");

    openFilters();
    pickPill("Tokens at least", "5k");
    fireEvent.click(screen.getByRole("button", { name: "Remove Status: Error" }));
    expect(currentParams().get("status")).toBeNull();
    expect(pressedPill("Status")).toEqual(["All"]);
    fireEvent.click(screen.getByRole("button", { name: "Remove Latency ≥ 5s" }));
    expect(currentParams().get("minDurationMs")).toBeNull();
    expect(pressedPill("Latency at least")).toEqual(["Any"]);
    expect(pressedPill("Tokens at least")).toEqual(["5k"]);
    expect(drawerField("Model")).toHaveValue("gpt-4o");

    // The 6-hour window and the model are left, so Clear all still shows.
    fireEvent.click(screen.getByRole("button", { name: "Clear all" }));
    expect(currentParams().toString()).toBe("timeRange=1h");
    expect(pressedPill("Tokens at least")).toEqual(["Any"]);
    expect(pressedPill("Time range")).toEqual(["1 hour"]);
    expect(drawerField("Model")).toHaveValue("");
    expect(queryDrawer()).toBeInTheDocument();
  });

  it("clears status and every drawer filter with Clear all", () => {
    renderPage(
      "?timeRange=1h&status=error&minDurationMs=2500&minTokens=5000&minSpanCount=20&model=gpt-4o" +
        "&conversationId=conv-1&tool=search_web&toolError=true&mcpServer=github",
    );

    fireEvent.click(screen.getByRole("button", { name: "Clear all" }));
    expect(currentParams().toString()).toBe("timeRange=1h");
    expect(lastFilters()).toEqual({});
    expect(chip("Status: Error")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /^Remove / })).not.toBeInTheDocument();
  });

  it("shows a pasted non-preset latency as its own selected pill", () => {
    renderPage("?minDurationMs=2500");

    expect(chip("Latency ≥ 2500ms")).toBeInTheDocument();
    openFilters();
    expect(pillLabels("Latency at least")).toEqual(["Any", "1s", "2500ms", "5s", "10s", "30s", "Custom"]);
    expect(pressedPill("Latency at least")).toEqual(["2500ms"]);
  });

  it("writes a custom latency value in API units", () => {
    renderPage("?timeRange=1h");

    openFilters();
    pickPill("Latency at least", "Custom");
    expect(drawerField("Custom latency at least")).toHaveValue("");
    typeInto("Custom latency at least", "2.5");
    applyFilters();

    expect(currentParams().get("minDurationMs")).toBe("2500");
    expect(chip("Latency ≥ 2500ms")).toBeInTheDocument();

    openFilters();
    expect(pressedPill("Latency at least")).toEqual(["2500ms"]);
    pickPill("Latency at least", "Custom");
    expect(drawerField("Custom latency at least")).toHaveValue("2.5");
  });

  it("marks an invalid custom value as an error and disables Filter", () => {
    renderPage("?timeRange=1h");

    openFilters();
    pickPill("Latency at least", "Custom");
    for (const bad of ["-1", "5k", "1e3"]) {
      typeInto("Custom latency at least", bad);
      expect(drawerField("Custom latency at least")).toHaveAttribute("aria-invalid", "true");
      expect(applyButton()).toBeDisabled();
    }
    typeInto("Custom latency at least", "2.5");
    expect(drawerField("Custom latency at least")).toHaveAttribute("aria-invalid", "false");
    expect(applyButton()).toBeEnabled();

    typeInto("Custom latency at least", "5k");
    fireEvent.keyDown(drawerField("Custom latency at least"), { key: "Enter" });
    expect(queryDrawer()).toBeInTheDocument();
    expect(currentParams().toString()).toBe("timeRange=1h");
  });

});

describe("TracesComponent status and time in the panel", () => {
  // Local times, so the pickers' text and the chip don't depend on the time zone.
  const NOW = new Date(2026, 11, 3, 12, 0);
  const START = new Date(2026, 11, 3, 10, 0);
  const END = new Date(2026, 11, 3, 11, 30);
  const CUSTOM = `startTime=${START.toISOString()}&endTime=${END.toISOString()}`;
  // The pickers' hidden inputs take typed text, as autofill does.
  const timeField = (label: string) => within(drawer()).getByLabelText(label);
  const setTime = (label: string, text: string) =>
    fireEvent.change(timeField(label), { target: { value: text } });
  const timeChip = () => screen.getByTitle(/^Time: /);

  beforeEach(() => {
    vi.useFakeTimers({ toFake: ["Date"] });
    vi.setSystemTime(NOW);
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it("applies status and time only on Filter, in one URL update with the other filters", () => {
    renderPage("?timeRange=1h");

    openFilters();
    pickPill("Status", "Errors");
    pickPill("Time range", "6 hours");
    pickPill("Latency at least", "5s");
    expect(currentParams().toString()).toBe("timeRange=1h");
    expect(mockUseTraceList.mock.lastCall?.[4]).toBe("1h");
    expect(lastFilters()).toEqual({});

    const updates = searchHistory.length;
    applyFilters();
    expect(searchHistory.length).toBe(updates + 1);
    expect(currentParams().toString()).toBe("timeRange=6h&status=error&minDurationMs=5000");
    expect(mockUseTraceList.mock.lastCall?.[4]).toBe("6h");
    expect(lastFilters()).toEqual({ status: "error", minDurationMs: 5000 });
    expect(chip("Status: Error")).toBeInTheDocument();
    expect(chip("Time: Last 6 hours")).toBeInTheDocument();
  });

  it("fills the panel from a pasted URL's status and preset", () => {
    const { unmount } = renderPage("?timeRange=6h&status=ok");

    expect(chip("Status: Success")).toBeInTheDocument();
    expect(chip("Time: Last 6 hours")).toBeInTheDocument();
    openFilters();
    expect(pressedPill("Status")).toEqual(["Success"]);
    expect(pressedPill("Time range")).toEqual(["6 hours"]);
    unmount();

    // A preset the panel doesn't offer gets its own pill, named and in length order.
    renderPage("?timeRange=3h");
    expect(chip("Time: Last 3 hours")).toBeInTheDocument();
    openFilters();
    expect(pressedPill("Time range")).toEqual(["3 hours"]);
    expect(pillLabels("Time range")).toEqual([
      "10 minutes", "30 minutes", "1 hour", "3 hours", "6 hours", "12 hours", "1 day", "7 days",
      "Custom",
    ]);
  });

  it("starts Custom at the last hour from a preset longer than 14 days", () => {
    renderPage("?timeRange=30d");

    expect(chip("Time: Last 30 days")).toBeInTheDocument();
    openFilters();
    expect(pressedPill("Time range")).toEqual(["30 days"]);
    pickPill("Time range", "Custom");
    expect(timeField("Start")).toHaveValue("12/03/2026 11:00 AM");
    expect(timeField("End")).toHaveValue("12/03/2026 12:00 PM");
    expect(applyButton()).toBeEnabled();
  });

  it("fills the panel from a pasted URL's start and end, and writes nothing if unchanged", () => {
    renderPage(`?${CUSTOM}`);

    expect(mockUseTraceList.mock.lastCall?.slice(7, 9)).toEqual([
      START.toISOString(),
      END.toISOString(),
    ]);
    expect(timeChip().title).toMatch(/^Time: .*10:00.* – .*11:30/);
    // Same day, so the end shows only its time.
    expect(timeChip().title.split("–")[1]).not.toMatch(/Dec/);
    openFilters();
    expect(pressedPill("Time range")).toEqual(["Custom"]);
    expect(timeField("Start")).toHaveValue("12/03/2026 10:00 AM");
    expect(timeField("End")).toHaveValue("12/03/2026 11:30 AM");

    const updates = searchHistory.length;
    applyFilters();
    expect(searchHistory.length).toBe(updates);
    expect(queryDrawer()).not.toBeInTheDocument();
  });

  it("checks a custom window by the time picker's rules before Filter applies it", () => {
    renderPage("?timeRange=1h");

    openFilters();
    pickPill("Time range", "Custom");
    // Prefilled with the selected preset's window.
    expect(timeField("Start")).toHaveValue("12/03/2026 11:00 AM");
    expect(timeField("End")).toHaveValue("12/03/2026 12:00 PM");
    expect(applyButton()).toBeEnabled();

    for (const [start, end, error] of [
      ["12/03/2026 11:30 AM", "12/03/2026 11:00 AM", "Start must be before end"],
      ["11/15/2026 10:00 AM", "12/03/2026 11:00 AM", "Start within the last 14 days"],
      ["12/03/2026 10:00 AM", "12/03/2026 01:00 PM", "End can't be in the future"],
    ]) {
      setTime("Start", start);
      setTime("End", end);
      expect(within(drawer()).getByText(error)).toBeInTheDocument();
      expect(applyButton()).toBeDisabled();
    }
    fireEvent.keyDown(drawerField("Model"), { key: "Enter" });
    expect(currentParams().toString()).toBe("timeRange=1h");

    setTime("Start", "12/03/2026 10:00 AM");
    setTime("End", "12/03/2026 11:30 AM");
    expect(applyButton()).toBeEnabled();
    applyFilters();
    expect(currentParams().toString()).toBe(CUSTOM.replace(/:/g, "%3A"));
    expect(mockUseTraceList.mock.lastCall?.slice(4, 9)).toEqual([
      undefined,
      10,
      "desc",
      START.toISOString(),
      END.toISOString(),
    ]);
    expect(timeChip().title).toMatch(/10:00.* – .*11:30/);
  });

  it("rechecks the 14-day limit when Filter is clicked, not only when the panel renders", () => {
    renderPage("?timeRange=1h");

    openFilters();
    pickPill("Time range", "Custom");
    const justInside = new Date(NOW.getTime() - 14 * 24 * 60 * 60 * 1000 + 60_000);
    setTime("Start", format(justInside, "MM/dd/yyyy hh:mm aa"));
    expect(applyButton()).toBeEnabled();

    // Two minutes on, the start is past the limit, though nothing has rendered since.
    vi.setSystemTime(new Date(NOW.getTime() + 2 * 60_000));
    applyFilters();
    expect(currentParams().toString()).toBe("timeRange=1h");
    expect(queryDrawer()).toBeInTheDocument();
    // The refused click shows why.
    expect(within(drawer()).getByText("Start within the last 14 days")).toBeInTheDocument();
    expect(applyButton()).toBeDisabled();
  });

  it("enables Filter once the clock passes an end that was in the future", () => {
    // The panel waits for the end with a timer, so fake timers as well as the clock.
    vi.useRealTimers();
    vi.useFakeTimers({ toFake: ["Date", "setTimeout", "clearTimeout"] });
    vi.setSystemTime(NOW);
    renderPage("?timeRange=1h");

    openFilters();
    pickPill("Time range", "Custom");
    setTime("End", "12/03/2026 12:01 PM");
    expect(within(drawer()).getByText("End can't be in the future")).toBeInTheDocument();
    expect(applyButton()).toBeDisabled();

    act(() => {
      vi.advanceTimersByTime(61_000);
    });
    expect(within(drawer()).queryByText("End can't be in the future")).not.toBeInTheDocument();
    expect(applyButton()).toBeEnabled();
  });

  it("leaves a shared link's window past the 14 days alone until it is changed", () => {
    const old = `startTime=${new Date(2026, 10, 10, 10, 0).toISOString()}` +
      `&endTime=${new Date(2026, 10, 10, 11, 30).toISOString()}`;
    renderPage(`?${old}`);

    openFilters();
    expect(pressedPill("Time range")).toEqual(["Custom"]);
    expect(within(drawer()).queryByText("Start within the last 14 days")).not.toBeInTheDocument();
    pickPill("Status", "Errors");
    const updates = searchHistory.length;
    applyFilters();
    expect(searchHistory.length).toBe(updates + 1);
    expect(currentParams().toString()).toBe(`${old.replace(/:/g, "%3A")}&status=error`);

    // Changing either end checks the whole window.
    openFilters();
    setTime("End", "11/10/2026 11:45 AM");
    expect(within(drawer()).getByText("Start within the last 14 days")).toBeInTheDocument();
    expect(applyButton()).toBeDisabled();
  });

  it("shows a time chip always, with an × off the default hour that resets it", () => {
    const { unmount } = renderPage("");
    expect(chip("Time: Last 1 hour")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /^Remove Time/ })).not.toBeInTheDocument();
    unmount();

    renderPage("?timeRange=6h&model=gpt-4o");
    // A window off the default counts toward Clear all.
    expect(clearAllButton()).toBeInTheDocument();
    const updates = searchHistory.length;
    fireEvent.click(screen.getByRole("button", { name: "Remove Time: Last 6 hours" }));
    expect(searchHistory.length).toBe(updates + 1);
    expect(currentParams().toString()).toBe("timeRange=1h&model=gpt-4o");
    expect(chip("Time: Last 1 hour")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /^Remove Time/ })).not.toBeInTheDocument();
    expect(clearAllButton()).not.toBeInTheDocument();
    expect(queryDrawer()).not.toBeInTheDocument();
  });

  it("opens the panel from the time chip, and its × clears a custom window", () => {
    renderPage(`?${CUSTOM}`);

    fireEvent.click(timeChip());
    expect(pressedPill("Time range")).toEqual(["Custom"]);
    fireEvent.click(within(drawer()).getByRole("button", { name: "Close filters" }));

    fireEvent.click(screen.getByRole("button", { name: /^Remove Time: / }));
    expect(currentParams().toString()).toBe("timeRange=1h");
    expect(mockUseTraceList.mock.lastCall?.[4]).toBe("1h");
    expect(mockUseTraceList.mock.lastCall?.[7]).toBeUndefined();
  });

  it("restores All and 1 hour, and clears every filter, with Clear all", () => {
    renderPage(`?status=error&model=gpt-4o&${CUSTOM}`);

    fireEvent.click(screen.getByRole("button", { name: "Clear all" }));
    expect(currentParams().toString()).toBe("timeRange=1h");
    expect(lastFilters()).toEqual({});
    expect(mockUseTraceList.mock.lastCall?.[4]).toBe("1h");
    expect(chip("Status: Error")).not.toBeInTheDocument();
    expect(chip("Time: Last 1 hour")).toBeInTheDocument();
    openFilters();
    expect(pressedPill("Status")).toEqual(["All"]);
    expect(pressedPill("Time range")).toEqual(["1 hour"]);
  });

  it("rechecks the open trace when the window changes", () => {
    const { unmount } = renderPage(`?selectedTrace=t-err&${CUSTOM}`);
    fireEvent.click(screen.getByRole("button", { name: /^Remove Time: /, hidden: true }));
    expect(currentParams().get("timeRange")).toBe("1h");
    expect(currentParams().get("selectedTrace")).toBe("t-err");
    unmount();

    // t-old is only in the custom window, so the default hour drops it.
    renderPage(`?selectedTrace=t-old&${CUSTOM}`);
    fireEvent.click(screen.getByRole("button", { name: /^Remove Time: /, hidden: true }));
    expect(currentParams().get("startTime")).toBeNull();
    expect(currentParams().get("selectedTrace")).toBeNull();
  });
});

describe("tool and MCP server filter URL parsing", () => {
  it("round-trips each new filter through the URL", () => {
    const filters: TraceFilters = { tool: "search_web", toolError: true, mcpServer: "github" };
    const params = withTraceFilters(new URLSearchParams("timeRange=1h"), filters);
    expect(params.toString()).toBe("timeRange=1h&tool=search_web&toolError=true&mcpServer=github");
    expect(parseTraceFilters(params)).toEqual(filters);
  });

  it("drops toolError other than true", () => {
    expect(parseTraceFilters(new URLSearchParams("toolError=yes"))).toEqual({});
    expect(parseTraceFilters(new URLSearchParams("toolError=false"))).toEqual({});
  });

  it("writes toolError only when true", () => {
    const params = withTraceFilters(new URLSearchParams("toolError=true"), { toolError: false });
    expect(params.toString()).toBe("");
  });

  it("labels the new chips, pairing tool with toolError", () => {
    expect(
      traceFilterChips({ tool: "search_web", mcpServer: "github" }).map((c) => c.label),
    ).toEqual(["Tool: search_web", "MCP server: github"]);
    expect(traceFilterChips({ toolError: true }).map((c) => c.label)).toEqual(["Tool failed"]);
    expect(traceFilterChips({ tool: "search_web", toolError: true })).toEqual([
      {
        key: "tool",
        label: "search_web failed",
        name: "Tool",
        value: "search_web failed",
        alsoClears: ["toolError"],
      },
    ]);
  });
});

describe("TracesComponent with only the observability module's trace fields", () => {
  it("leaves status empty and dashes conversation, input, output and tokens", () => {
    const bare = makeTrace("t-bare");
    delete bare.status;
    hookOverrides = {
      data: {
        traces: [bare, makeTrace("t-ok", 0)],
        totalCount: 2,
        fetchedRange: { startTime: "2026-10-01T09:00:00Z", endTime: "2026-10-01T11:00:00Z" },
      },
    };
    renderPage("?timeRange=1h");

    const headers = screen.getAllByRole("columnheader").map((el) => el.textContent);
    const cell = (traceId: string, header: string) =>
      within(screen.getByText(traceId).closest("tr")!).getAllByRole("cell")[headers.indexOf(header)];

    expect(cell("t-bare", "Status")).toBeEmptyDOMElement();
    for (const header of ["Conversation", "Input", "Output"]) {
      expect(cell("t-bare", header)).toHaveTextContent(/^—$/);
    }
    expect(cell("t-bare", "Tokens")).toHaveTextContent(/^—$/);
    expect(cell("t-bare", "Spans")).toHaveTextContent("12");
    expect(cell("t-ok", "Status")).not.toBeEmptyDOMElement();
  });
});

describe("TracesComponent tool and MCP server filters", () => {
  it("sends today's request from the default page", () => {
    renderPage("?timeRange=1h");

    expect(mockUseTraceList.mock.lastCall).toEqual([
      "ns", "p", "a", "dev", "1h", 10, "desc", undefined, undefined,
      { filters: {}, paged: true, includeScores: false },
    ]);
    expect(currentParams().toString()).toBe("timeRange=1h");
  });

  it("shows the default page's row with only the fixed time chip and the drawer closed", () => {
    renderPage("?timeRange=1h");

    expect(chip("Time: Last 1 hour")).toBeInTheDocument();
    expect(screen.queryByTitle(/^Status:/)).not.toBeInTheDocument();
    expect(filtersButton()).toHaveAttribute("aria-expanded", "false");
    expect(queryDrawer()).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /^Remove / })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Clear all" })).not.toBeInTheDocument();
    expect(searchHistory).toEqual(["?timeRange=1h"]);
  });

  it("reproduces a pasted URL's new filters in the request, the drawer and the chips", () => {
    renderPage("?timeRange=1h&tool=search_web&mcpServer=github");

    expect(lastFilters()).toEqual({ tool: "search_web", mcpServer: "github" });
    for (const label of ["Tool: search_web", "MCP server: github"]) {
      expect(chip(label)).toBeInTheDocument();
    }
    openFilters();
    expect(drawerField("Tool called")).toHaveValue("search_web");
    expect(drawerField("MCP server")).toHaveValue("github");
  });

  it("writes Tool, Tool failed and MCP server to the URL", () => {
    renderPage("?timeRange=1h");

    openFilters();
    typeInto("Tool called", " search_web ");
    fireEvent.click(toolFailedBox());
    typeInto("MCP server", "github");
    expect(currentParams().get("tool")).toBeNull();
    applyFilters();

    const params = currentParams();
    expect(params.get("tool")).toBe("search_web");
    expect(params.get("toolError")).toBe("true");
    expect(params.get("mcpServer")).toBe("github");
    expect(lastFilters()).toEqual({ tool: "search_web", toolError: true, mcpServer: "github" });

    openFilters();
    expect(toolFailedBox()).toBeChecked();
    fireEvent.click(toolFailedBox());
    applyFilters();
    expect(currentParams().get("toolError")).toBeNull();
  });

  it("shows tool with toolError as one chip whose × clears both", () => {
    renderPage("?timeRange=1h&status=error&tool=search_web&toolError=true");

    expect(chip("search_web failed")).toBeInTheDocument();
    expect(chip("search_web failed")).toHaveTextContent("Tool search_web failed");
    expect(chip("Tool: search_web")).toBeNull();
    expect(chip("Tool failed")).toBeNull();

    fireEvent.click(screen.getByLabelText("Remove search_web failed"));
    const params = currentParams();
    expect(params.get("tool")).toBeNull();
    expect(params.get("toolError")).toBeNull();
    expect(params.get("status")).toBe("error");
    expect(lastFilters()).toEqual({ status: "error" });
  });

  it("drops toolError other than true from a pasted URL", () => {
    renderPage("?timeRange=1h&toolError=1");

    expect(lastFilters()).toEqual({});
    openFilters();
    expect(toolFailedBox()).not.toBeChecked();
  });

  it("clears the new filters with Clear all", () => {
    renderPage("?timeRange=1h&tool=search_web&toolError=true&mcpServer=github");

    fireEvent.click(screen.getByRole("button", { name: "Clear all" }));
    expect(currentParams().toString()).toBe("timeRange=1h");
    expect(lastFilters()).toEqual({});
  });

  it("closes the panel when the list sets a conversation, so Filter can't drop it", () => {
    renderPage("?timeRange=1h");

    openFilters();
    pickPill("Status", "Errors");
    fireEvent.click(screen.getByRole("button", { name: "Filter by conversation conv-1" }));
    expect(queryDrawer()).not.toBeInTheDocument();
    expect(currentParams().toString()).toBe("timeRange=1h&conversationId=conv-1");
    openFilters();
    expect(drawerField("Conversation ID")).toHaveValue("conv-1");
    expect(pressedPill("Status")).toEqual(["All"]);
  });

  it("never shows the filters drawer over an open trace", () => {
    renderPage("?selectedTrace=t-err");

    openFilters();
    expect(queryDrawer()).not.toBeInTheDocument();
    expect(currentParams().get("selectedTrace")).toBe("t-err");
  });
});

describe("missing conversation filter", () => {
  const noConversationBox = () =>
    within(drawer()).getByRole("checkbox", { name: "Only traces without a conversation ID" });

  it("round-trips missing through the URL and drops it beside a conversation ID", () => {
    const filters: TraceFilters = { missing: ["conversationId"] };
    const params = withTraceFilters(new URLSearchParams("timeRange=1h"), filters);
    expect(params.toString()).toBe("timeRange=1h&missing=conversationId");
    expect(parseTraceFilters(params)).toEqual(filters);
    expect(parseTraceFilters(new URLSearchParams("missing=model"))).toEqual({});
    expect(parseTraceFilters(new URLSearchParams("conversationId=c1&missing=conversationId")))
      .toEqual({ conversationId: "c1" });
  });

  it("labels the chip as no conversation", () => {
    expect(traceFilterChips({ missing: ["conversationId"] }).map((c) => c.label))
      .toEqual(["Conversation: none"]);
  });

  it("writes missing=conversationId from the drawer, disabling and clearing the ID", () => {
    renderPage("?timeRange=1h&conversationId=c1");

    openFilters();
    fireEvent.click(noConversationBox());
    expect(drawerField("Conversation ID")).toBeDisabled();
    applyFilters();

    expect(currentParams().get("missing")).toBe("conversationId");
    expect(currentParams().get("conversationId")).toBeNull();
    expect(lastFilters()).toEqual({ missing: ["conversationId"] });
    expect(chip("Conversation: none")).toBeInTheDocument();

    fireEvent.click(screen.getByLabelText("Remove Conversation: none"));
    expect(currentParams().get("missing")).toBeNull();
    expect(lastFilters()).toEqual({});
  });
});

describe("TracesComponent trace ID search", () => {
  it("opens the trace on Enter, trimmed and lowercased, keeping the other params", () => {
    renderPage("?timeRange=1h&status=error");

    const input = screen.getByRole("textbox", { name: "Go to trace ID" });
    fireEvent.change(input, { target: { value: "  ABC123  " } });
    expect(currentParams().get("selectedTrace")).toBeNull();
    fireEvent.keyDown(input, { key: "Enter" });

    const params = currentParams();
    expect(params.get("selectedTrace")).toBe("abc123");
    expect(params.get("timeRange")).toBe("1h");
    expect(params.get("status")).toBe("error");
  });

  it("opens the trace from the button", () => {
    renderPage();

    fireEvent.change(screen.getByRole("textbox", { name: "Go to trace ID" }), {
      target: { value: "abc123" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Go to trace" }));

    expect(currentParams().get("selectedTrace")).toBe("abc123");
  });

  it("does nothing for a blank ID", () => {
    renderPage();

    const input = screen.getByRole("textbox", { name: "Go to trace ID" });
    fireEvent.change(input, { target: { value: "   " } });
    fireEvent.keyDown(input, { key: "Enter" });
    fireEvent.click(screen.getByRole("button", { name: "Go to trace" }));

    expect(currentParams().get("selectedTrace")).toBeNull();
  });

  it("closes the filters drawer, discarding its draft, when the search or a row opens a trace", () => {
    const { unmount } = renderPage("?timeRange=1h");

    openFilters();
    pickPill("Latency at least", "5s");
    fireEvent.change(screen.getByRole("textbox", { name: "Go to trace ID" }), {
      target: { value: "abc123" },
    });
    fireEvent.keyDown(screen.getByRole("textbox", { name: "Go to trace ID" }), { key: "Enter" });
    expect(currentParams().get("selectedTrace")).toBe("abc123");
    expect(currentParams().get("minDurationMs")).toBeNull();
    expect(queryDrawer()).not.toBeInTheDocument();
    unmount();

    renderPage("?timeRange=1h");
    openFilters();
    fireEvent.click(screen.getByText("t-ok"));
    expect(currentParams().get("selectedTrace")).toBe("t-ok");
    expect(queryDrawer()).not.toBeInTheDocument();
  });

  it("reads the trace through the spans lookup over the page's window, not the list", () => {
    renderPage();

    fireEvent.change(screen.getByRole("textbox", { name: "Go to trace ID" }), {
      target: { value: "not-in-the-list" },
    });
    fireEvent.keyDown(screen.getByRole("textbox", { name: "Go to trace ID" }), { key: "Enter" });

    expect(vi.mocked(useTrace).mock.lastCall).toEqual([
      "ns",
      "p",
      "a",
      "dev",
      "not-in-the-list",
      "2026-10-01T09:00:00Z",
      "2026-10-01T11:00:00Z",
      false,
    ]);
    expect(lastFilters()).toEqual({});
  });
});

describe("trace column URL parsing", () => {
  it("defaults to all but Models, Tools and MCP servers, drops unknown columns, and reads empty as none", () => {
    expect(parseTraceColumns(new URLSearchParams(""))).toEqual([
      "traceId",
      "conversation",
      "input",
      "output",
    ]);
    expect(parseTraceColumns(new URLSearchParams("columns=model,bogus,conversation"))).toEqual([
      "conversation",
    ]);
    expect(parseTraceColumns(new URLSearchParams("columns=mcpServers,tools,models"))).toEqual([
      "models",
      "tools",
      "mcpServers",
    ]);
    expect(parseTraceColumns(new URLSearchParams("columns=conversation,traceId"))).toEqual([
      "traceId",
      "conversation",
    ]);
    expect(parseTraceColumns(new URLSearchParams("columns="))).toEqual([]);
  });
});

describe("TracesComponent columns and cap notice", () => {
  const columnHeader = (name: string) =>
    screen.queryByRole("columnheader", { name, hidden: true });
  const openColumnsMenu = () => fireEvent.click(screen.getByRole("button", { name: "Columns" }));

  it("hides Models, Tools and MCP servers by default, and a model filter doesn't show them", () => {
    const { unmount } = renderPage("?timeRange=1h");
    expect(columnHeader("Conversation")).toBeInTheDocument();
    for (const name of ["Models", "Tools", "MCP servers"]) {
      expect(columnHeader(name)).not.toBeInTheDocument();
    }
    unmount();

    renderPage("?timeRange=1h&model=gpt-4o");
    expect(columnHeader("Models")).not.toBeInTheDocument();
    expect(lastFilters()).toEqual({ model: "gpt-4o" });
    expect(within(screen.getByRole("table")).queryByText("gpt-4o")).not.toBeInTheDocument();
  });

  it("shows each trace's models, tools and MCP servers from the menu, failed tools marked", () => {
    renderPage("?timeRange=1h");

    openColumnsMenu();
    fireEvent.click(screen.getByRole("menuitemcheckbox", { name: "Models" }));
    fireEvent.click(screen.getByRole("menuitemcheckbox", { name: "Tools" }));
    fireEvent.click(screen.getByRole("menuitemcheckbox", { name: "MCP servers" }));

    expect(currentParams().get("columns")).toBe(
      "traceId,conversation,input,output,models,tools,mcpServers",
    );
    const headers = screen.getAllByRole("columnheader", { hidden: true }).map((el) => el.textContent);
    expect(headers.slice(5, 8)).toEqual(["Models", "Tools", "MCP servers"]);
    const [, errRow, okRow] = screen.getAllByRole("row", { hidden: true });
    const err = within(errRow);
    const errorColor = createTheme().palette.error.main;
    expect(err.getByLabelText("gpt-4o")).toHaveTextContent("gpt-4o");
    expect(err.getByLabelText("get_weather, search (failed)")).toHaveTextContent("get_weather, search");
    expect(err.getByText("search")).toHaveStyle({ color: errorColor });
    expect(err.getByText("get_weather", { exact: false })).not.toHaveStyle({ color: errorColor });
    expect(err.getByLabelText("github-mcp-server")).toBeInTheDocument();
    // A trace with none shows a dash in each cell.
    const okCells = within(okRow).getAllByRole("cell", { hidden: true });
    expect(okCells.slice(5, 8).map((c) => c.textContent)).toEqual(["—", "—", "—"]);
  });

  it("hides Conversation from the menu, which lists Models, Tools and MCP servers", () => {
    renderPage("?timeRange=1h");

    openColumnsMenu();
    expect(screen.getAllByRole("menuitemcheckbox").map((el) => el.textContent)).toEqual([
      "Trace ID",
      "Conversation",
      "Input",
      "Output",
      "Models",
      "Tools",
      "MCP servers",
    ]);
    fireEvent.click(screen.getByRole("menuitemcheckbox", { name: "Conversation" }));

    expect(currentParams().get("columns")).toBe("traceId,input,output");
    expect(currentParams().get("timeRange")).toBe("1h");
    expect(columnHeader("Conversation")).not.toBeInTheDocument();
  });

  it("shows Trace ID, Conversation, Input and Output by default, with no Name column", () => {
    renderPage("?timeRange=1h");

    const headers = screen.getAllByRole("columnheader").map((el) => el.textContent);
    expect(headers.slice(1, 5)).toEqual(["Trace ID", "Conversation", "Input", "Output"]);
    expect(columnHeader("Name")).not.toBeInTheDocument();
    expect(screen.getByText("t-err")).toBeInTheDocument();
  });

  it("hides Input and Output from the menu", () => {
    renderPage("?timeRange=1h");

    openColumnsMenu();
    fireEvent.click(screen.getByRole("menuitemcheckbox", { name: "Input" }));
    fireEvent.click(screen.getByRole("menuitemcheckbox", { name: "Output" }));

    expect(currentParams().get("columns")).toBe("traceId,conversation");
    expect(columnHeader("Input")).not.toBeInTheDocument();
    expect(columnHeader("Output")).not.toBeInTheDocument();
  });

  it("copies the trace ID from its cell without opening the trace", async () => {
    renderPage("?timeRange=1h&columns=traceId");

    fireEvent.click(screen.getByRole("button", { name: "Copy trace ID t-ok" }));

    await waitFor(() => expect(copyToClipboard).toHaveBeenCalledWith("t-ok"));
    expect(currentParams().get("selectedTrace")).toBeNull();
  });

  it("reads an older columns link that still lists model", () => {
    renderPage("?columns=conversation,model");

    expect(columnHeader("Conversation")).toBeInTheDocument();
    expect(columnHeader("Models")).not.toBeInTheDocument();
  });

  it("sets the conversation filter from the column without opening the trace", () => {
    renderPage("?timeRange=1h");

    fireEvent.click(screen.getByRole("button", { name: "Filter by conversation conv-1" }));

    expect(currentParams().get("conversationId")).toBe("conv-1");
    expect(currentParams().get("timeRange")).toBe("1h");
    expect(currentParams().get("selectedTrace")).toBeNull();
    expect(lastFilters()).toEqual({ conversationId: "conv-1" });
  });
});

describe("TracesComponent export warning", () => {
  const SPANS_TEXT =
    "Some traces have more than 1,000 spans. The file has the first 1,000 spans of each.";
  const FAILED_3_TEXT =
    "3 traces couldn't be read, so the file may be missing them. Export again to retry.";
  const exportTraces = vi.fn<(params: unknown) => Promise<TraceExportResponse>>();
  const createObjectURL = vi.fn(() => "blob:export");
  let clickSpy: ReturnType<typeof vi.spyOn>;

  const exportResponse = (extra: Partial<TraceExportResponse> = {}): TraceExportResponse => ({
    traces: [],
    totalCount: 0,
    spansTruncated: false,
    ...extra,
  });
  const clickExport = () => fireEvent.click(screen.getByRole("button", { name: "Export" }));

  beforeEach(() => {
    exportTraces.mockReset();
    vi.mocked(useExportTraces).mockReturnValue({
      mutateAsync: exportTraces,
      isPending: false,
    } as unknown as ReturnType<typeof useExportTraces>);
    // jsdom has no object URLs and would try to navigate on the link click.
    Object.assign(URL, { createObjectURL, revokeObjectURL: vi.fn() });
    clickSpy = vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(() => {});
  });

  afterEach(() => {
    clickSpy.mockRestore();
    vi.useRealTimers();
  });

  it("says spans were cut", async () => {
    exportTraces.mockResolvedValue(exportResponse({ spansTruncated: true }));
    renderPage();

    clickExport();

    expect(await screen.findByText(SPANS_TEXT)).toBeInTheDocument();
    expect(createObjectURL).toHaveBeenCalledTimes(1);
  });

  it("shows no warning when the export is complete", async () => {
    exportTraces.mockResolvedValue(exportResponse());
    renderPage("?status=error");

    clickExport();

    await waitFor(() => expect(createObjectURL).toHaveBeenCalledTimes(1));
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("keeps the warning until it is closed", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    exportTraces.mockResolvedValue(exportResponse({ spansTruncated: true }));
    renderPage();

    clickExport();
    await screen.findByText(SPANS_TEXT);
    act(() => {
      vi.advanceTimersByTime(60_000);
    });
    fireEvent.click(document.body);
    expect(screen.getByText(SPANS_TEXT)).toBeInTheDocument();

    fireEvent.click(within(screen.getByRole("alert")).getByRole("button", { name: "Close" }));
    expect(screen.queryByText(SPANS_TEXT)).not.toBeInTheDocument();
  });

  it("clears the warning when a new export starts", async () => {
    let finishSecond!: (resp: TraceExportResponse) => void;
    exportTraces
      .mockResolvedValueOnce(exportResponse({ spansTruncated: true }))
      .mockReturnValueOnce(new Promise((resolve) => (finishSecond = resolve)));
    renderPage();

    clickExport();
    await screen.findByText(SPANS_TEXT);
    clickExport();

    expect(exportTraces).toHaveBeenCalledTimes(2);
    expect(screen.queryByText(SPANS_TEXT)).not.toBeInTheDocument();
    await act(async () => finishSecond(exportResponse()));
    expect(createObjectURL).toHaveBeenCalledTimes(2);
    expect(screen.queryByText(SPANS_TEXT)).not.toBeInTheDocument();
  });

  it("says how many traces couldn't be read, without filters", async () => {
    exportTraces.mockResolvedValue(
      exportResponse({ failedTraceIds: ["trace-1", "trace-2", "trace-3"] }),
    );
    renderPage();

    clickExport();

    expect(await screen.findByText(FAILED_3_TEXT)).toBeInTheDocument();
    expect(createObjectURL).toHaveBeenCalledTimes(1);
  });

  it("says one trace couldn't be read in the singular", async () => {
    exportTraces.mockResolvedValue(exportResponse({ failedTraceIds: ["trace-1"] }));
    renderPage("?status=error");

    clickExport();

    expect(
      await screen.findByText(
        "1 trace couldn't be read, so the file may be missing it. Export again to retry.",
      ),
    ).toBeInTheDocument();
  });

  it("stacks the unread line under the cut-spans line", async () => {
    exportTraces.mockResolvedValue(
      exportResponse({
        spansTruncated: true,
        failedTraceIds: ["trace-1", "trace-2", "trace-3"],
      }),
    );
    renderPage();

    clickExport();

    expect(await screen.findByText(SPANS_TEXT)).toBeInTheDocument();
    expect(screen.getByText(FAILED_3_TEXT)).toBeInTheDocument();
  });

  it("shows no warning for an empty unread list", async () => {
    exportTraces.mockResolvedValue(exportResponse({ failedTraceIds: [] }));
    renderPage();

    clickExport();

    await waitFor(() => expect(createObjectURL).toHaveBeenCalledTimes(1));
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });
});

describe("TracesComponent infinite scroll", () => {
  const loadMoreButton = () => screen.queryByRole("button", { name: "Load more traces" });
  // Lets a resolved loadMore result reach the table.
  const settleLoad = () => act(async () => {});

  it("asks the hook to keep loaded pages through focus and reconnect", () => {
    renderPage();
    expect(mockUseTraceList.mock.lastCall?.[9]?.paged).toBe(true);
  });

  it("loads the next page once when the sentinel comes into view", () => {
    hookOverrides = { hasMore: true };
    renderPage();
    expect(loadMoreButton()).not.toBeInTheDocument();

    scrollToSentinel();
    scrollToSentinel();
    expect(loadMore).toHaveBeenCalledTimes(1);
  });

  it("doesn't load while a page is loading or when there are no more pages", () => {
    hookOverrides = { hasMore: true, isLoadingMore: true };
    const { unmount } = renderPage();
    const sentinelRow = screen.getByTestId("traces-sentinel").closest("tr")!;
    expect(within(sentinelRow).getByRole("progressbar")).toBeInTheDocument();
    scrollToSentinel();
    expect(loadMore).not.toHaveBeenCalled();
    unmount();

    hookOverrides = { hasMore: false };
    renderPage();
    scrollToSentinel();
    expect(loadMore).not.toHaveBeenCalled();
  });

  it("pauses on a page that adds no rows and resumes when a click adds some", async () => {
    hookOverrides = { hasMore: true };
    const { rerenderPage } = renderPage("?status=error");
    loadMore.mockResolvedValueOnce(false);
    scrollToSentinel();
    expect(loadMore).toHaveBeenCalledTimes(1);

    // The page lands with no new matches; the merge still hands over a new array.
    hookOverrides = { hasMore: true, isLoadingMore: true };
    rerenderPage();
    hookOverrides = { hasMore: true, data: { traces: [ALL[0]], totalCount: 1 } };
    rerenderPage();
    await settleLoad();
    expect(loadMoreButton()).toBeInTheDocument();
    scrollToSentinel();
    expect(loadMore).toHaveBeenCalledTimes(1);

    loadMore.mockResolvedValueOnce(true);
    fireEvent.click(loadMoreButton()!);
    expect(loadMore).toHaveBeenCalledTimes(2);

    // The clicked page adds a row, so scrolling loads again.
    const grown = [...ALL, makeTrace("t-new", 1)];
    hookOverrides = { hasMore: true, isLoadingMore: true };
    rerenderPage();
    hookOverrides = { hasMore: true, data: { traces: grown, totalCount: grown.length } };
    rerenderPage();
    await settleLoad();
    expect(loadMoreButton()).not.toBeInTheDocument();
    scrollToSentinel();
    expect(loadMore).toHaveBeenCalledTimes(3);
  });

  it("doesn't pause a list that resets while a page is loading", async () => {
    hookOverrides = { hasMore: true };
    const { rerenderPage } = renderPage("?status=error");
    scrollToSentinel();
    hookOverrides = { hasMore: true, isLoadingMore: true };
    rerenderPage();

    // A new list of the same length lands, and the old load resolves undefined.
    hookOverrides = { hasMore: true, data: { traces: [makeTrace("t-other")], totalCount: 1 } };
    rerenderPage();
    await settleLoad();

    expect(loadMoreButton()).not.toBeInTheDocument();
    scrollToSentinel();
    expect(loadMore).toHaveBeenCalledTimes(2);
  });

  it("resumes auto-loading when a new list replaces a paused one", async () => {
    hookOverrides = { hasMore: true };
    const { rerenderPage } = renderPage("?status=error");
    loadMore.mockResolvedValueOnce(false);
    scrollToSentinel();
    await settleLoad();
    expect(loadMoreButton()).toBeInTheDocument();

    hookOverrides = { hasMore: true, data: { traces: [makeTrace("t-other")], totalCount: 1 } };
    rerenderPage();
    expect(loadMoreButton()).not.toBeInTheDocument();
  });

  it("shows the button under an empty filtered page and doesn't auto-load", () => {
    hookOverrides = { hasMore: true, data: { traces: [], totalCount: 0 } };
    renderPage("?status=error");

    expect(screen.getByText("No traces found!")).toBeInTheDocument();
    scrollToSentinel();
    expect(loadMore).not.toHaveBeenCalled();
    fireEvent.click(loadMoreButton()!);
    expect(loadMore).toHaveBeenCalledTimes(1);
  });

  it("shows Retry after a failed load and stops auto-loading", () => {
    hookOverrides = { hasMore: true, loadError: new Error("upstream down") };
    renderPage();

    expect(screen.getByText("Couldn't load more traces.")).toBeInTheDocument();
    scrollToSentinel();
    expect(loadMore).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    expect(loadMore).toHaveBeenCalledTimes(1);
  });

  it("flips the sort order from the Start time header", () => {
    renderPage();
    expect(mockUseTraceList.mock.lastCall?.[6]).toBe("desc");

    fireEvent.click(screen.getByText("Start time"));
    expect(mockUseTraceList.mock.lastCall?.[6]).toBe("asc");
  });

  it.each([
    ["desc", "", "desc"],
    ["asc", "?sortOrder=asc", "asc"],
  ])("puts the sentinel after the last row in %s order", (_, search, sortOrder) => {
    hookOverrides = { hasMore: true };
    renderPage(search);

    expect(mockUseTraceList.mock.lastCall?.[6]).toBe(sortOrder);
    const lastRow = screen.getByText("t-ok").closest("tr")!;
    const sentinel = screen.getByTestId("traces-sentinel");
    const position = lastRow.compareDocumentPosition(sentinel);
    expect(position & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(sentinel.closest("tr")).not.toBe(lastRow);
  });
});
