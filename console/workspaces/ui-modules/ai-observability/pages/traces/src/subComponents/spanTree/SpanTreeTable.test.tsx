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

import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ThemeProvider, createTheme } from "@wso2/oxygen-ui";
import type { Span } from "@agent-management-platform/types";
import { SpanTreeTable } from "./SpanTreeTable";

let clock = 0;
const span = (
  spanId: string,
  parentSpanId: string | undefined,
  extra: Partial<Span> = {},
): Span => ({
  spanId,
  parentSpanId,
  name: spanId,
  startTime: new Date((clock += 1000)).toISOString(),
  durationInNanos: 12_200_000_000,
  ...extra,
});

const spans = [
  span("invoke_agent", undefined, { ampAttributes: { kind: "agent" } }),
  span("ChatOpenAI.chat", "invoke_agent", {
    ampAttributes: { kind: "llm" },
    tokenUsage: { inputTokens: 1200, outputTokens: 280, totalTokens: 1480 },
  }),
  span("search_tool", "invoke_agent", {
    ampAttributes: {
      kind: "tool",
      status: { error: true, message: "timed out" },
    },
  }),
];

function setup(
  props: Partial<React.ComponentProps<typeof SpanTreeTable>> = {},
) {
  const onSelect = vi.fn();
  render(
    <ThemeProvider theme={createTheme()}>
      <SpanTreeTable
        spans={spans}
        selectedSpanId={null}
        onSelect={onSelect}
        {...props}
      />
    </ThemeProvider>,
  );
  return { onSelect };
}

const rowNames = () =>
  screen
    .getAllByRole("row")
    .slice(1)
    .map((r) => within(r).getAllByRole("cell")[0].textContent);

describe("SpanTreeTable", () => {
  beforeEach(() => localStorage.clear());

  it("lists each span with its kind and duration, marking only failed spans", () => {
    setup();
    // The kind is an icon, named for screen readers and on hover.
    expect(
      screen
        .getAllByRole("img", { name: /^(Agent|LLM|Tool)$/ })
        .map((b) => b.getAttribute("aria-label")),
    ).toEqual(["Agent", "LLM", "Tool"]);
    expect(rowNames()).toEqual([
      "invoke_agent",
      "ChatOpenAI.chat",
      "search_tool",
    ]);
    const failed = screen.getAllByRole("row")[3];
    expect(within(failed).getByLabelText("Failed")).toBeInTheDocument();
    expect(
      within(screen.getAllByRole("row")[2]).queryByLabelText("Failed"),
    ).not.toBeInTheDocument();
    expect(within(failed).getByText("12.20s")).toBeInTheDocument();
  });

  it("selects a span when its row is clicked and marks the selected row", () => {
    const { onSelect } = setup({ selectedSpanId: "ChatOpenAI.chat" });
    fireEvent.click(screen.getByText("search_tool"));
    expect(onSelect).toHaveBeenCalledWith(spans[2]);
    expect(screen.getAllByRole("row")[2]).toHaveAttribute(
      "aria-selected",
      "true",
    );
  });

  it("collapses and expands a parent without selecting it", async () => {
    const { onSelect } = setup();
    fireEvent.click(
      screen.getByRole("button", { name: "Collapse invoke_agent" }),
    );
    // The children fade out first, then leave.
    expect(screen.getAllByRole("row")).toHaveLength(4);
    await waitFor(() => expect(screen.getAllByRole("row")).toHaveLength(2));
    expect(
      screen.getByRole("img", {
        name: "Hides 2 spans: 1 LLM, 1 Tool, 1 failed",
      }),
    ).toBeInTheDocument();
    fireEvent.click(
      screen.getByRole("button", { name: "Expand invoke_agent" }),
    );
    expect(rowNames()).toHaveLength(3);
    expect(
      screen.queryByRole("img", { name: /^Hides/ }),
    ).not.toBeInTheDocument();
    expect(onSelect).not.toHaveBeenCalled();
  });

  it("always shows a root's subtree total, and another parent's only while collapsed", async () => {
    // invoke_agent ─ chain ─ ChatOpenAI.chat
    setup({
      spans: [
        span("invoke_agent", undefined, { ampAttributes: { kind: "agent" } }),
        span("chain", "invoke_agent", { ampAttributes: { kind: "chain" } }),
        span("ChatOpenAI.chat", "chain", {
          ampAttributes: { kind: "llm" },
          tokenUsage: { inputTokens: 1200, outputTokens: 280, totalTokens: 1480 },
        }),
      ],
    });
    const row = (name: string) => screen.getByText(name).closest("tr")!;
    // Expanded: the root still shows the trace's total; the chain its own (none).
    expect(within(row("invoke_agent")).getByText("Σ 1,480")).toBeInTheDocument();
    expect(within(row("chain")).getByText("—")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Collapse chain" }));
    await waitFor(() => expect(screen.getAllByRole("row")).toHaveLength(3));
    expect(within(row("chain")).getByText("Σ 1,480")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Expand chain" }));
    expect(within(row("chain")).getByText("—")).toBeInTheDocument();
  });

  it("expands again when clicked while its children are still fading out", async () => {
    setup();
    fireEvent.click(
      screen.getByRole("button", { name: "Collapse invoke_agent" }),
    );
    fireEvent.click(
      screen.getByRole("button", { name: "Expand invoke_agent" }),
    );
    await new Promise((r) => setTimeout(r, 250));
    expect(screen.getAllByRole("row")).toHaveLength(4);
    expect(
      screen.getByRole("button", { name: "Collapse invoke_agent" }),
    ).toBeInTheDocument();
  });

  it("finishes one collapse when another starts during its fade", async () => {
    setup({
      spans: [
        span("a", undefined),
        span("a1", "a"),
        span("b", undefined),
        span("b1", "b"),
      ],
    });
    fireEvent.click(screen.getByRole("button", { name: "Collapse a" }));
    fireEvent.click(screen.getByRole("button", { name: "Collapse b" }));
    await waitFor(() => expect(screen.getAllByRole("row")).toHaveLength(3));
    expect(
      screen.getByRole("button", { name: "Expand a" }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Expand b" }),
    ).toBeInTheDocument();
  });

  it("searches span names and says when nothing matches", () => {
    setup();
    fireEvent.change(screen.getByRole("textbox", { name: "Search spans" }), {
      target: { value: "chat" },
    });
    expect(rowNames()).toEqual(["invoke_agent", "ChatOpenAI.chat"]);
    fireEvent.change(screen.getByRole("textbox", { name: "Search spans" }), {
      target: { value: "zzz" },
    });
    expect(
      screen.getByText("No spans match the search or filter."),
    ).toBeInTheDocument();
  });

  it("filters by span kind and status from the Filters popover, with removable chips", () => {
    setup();
    fireEvent.click(screen.getByRole("button", { name: "Filters for spans" }));
    const dialog = screen.getByRole("dialog", { name: "Span filters" });
    expect(
      within(dialog)
        .getAllByRole("checkbox")
        .map((c) => c.getAttribute("aria-label")),
    ).toEqual(["Agent (1)", "LLM (1)", "Tool (1)"]);
    fireEvent.click(within(dialog).getByRole("checkbox", { name: "LLM (1)" }));
    fireEvent.click(within(dialog).getByRole("checkbox", { name: "Tool (1)" }));
    fireEvent.click(within(dialog).getByRole("button", { name: "OK" }));
    fireEvent.keyDown(dialog, { key: "Escape" });
    expect(rowNames()).toEqual(["invoke_agent", "ChatOpenAI.chat"]);
    expect(
      screen.getByRole("button", { name: "Remove Kind LLM, Tool" }),
    ).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Remove Status OK" }));
    expect(rowNames()).toEqual([
      "invoke_agent",
      "ChatOpenAI.chat",
      "search_tool",
    ]);
    fireEvent.click(
      screen.getByRole("button", { name: "Remove Kind LLM, Tool" }),
    );
    expect(rowNames()).toHaveLength(3);
  });

  it("clears every filter at once, and reopens the popover from a chip", () => {
    setup();
    fireEvent.click(screen.getByRole("button", { name: "Filters for spans" }));
    const dialog = screen.getByRole("dialog", { name: "Span filters" });
    fireEvent.click(
      within(dialog).getByRole("checkbox", { name: "Agent (1)" }),
    );
    fireEvent.click(within(dialog).getByRole("button", { name: "Errors 1" }));
    fireEvent.click(
      within(dialog).getByRole("button", { name: "Clear filters" }),
    );
    expect(
      within(dialog).getByRole("checkbox", { name: "Agent (1)" }),
    ).not.toBeChecked();
    fireEvent.click(
      within(dialog).getByRole("checkbox", { name: "Agent (1)" }),
    );
    fireEvent.click(within(dialog).getByRole("button", { name: "Errors 1" }));
    fireEvent.keyDown(dialog, { key: "Escape" });

    fireEvent.click(screen.getByRole("button", { name: "Clear all" }));
    expect(rowNames()).toHaveLength(3);
    fireEvent.click(screen.getByRole("button", { name: "Filters for spans" }));
    fireEvent.click(
      within(screen.getByRole("dialog")).getByRole("checkbox", {
        name: "Agent (1)",
      }),
    );
    fireEvent.keyDown(screen.getByRole("dialog"), { key: "Escape" });
    fireEvent.click(screen.getByTitle("Kind Agent"));
    expect(
      screen.getByRole("dialog", { name: "Span filters" }),
    ).toBeInTheDocument();
  });

  it("filters to the failed spans from the failure banner", async () => {
    setup();
    expect(
      screen.getByText("1 span failed: search_tool (timed out)"),
    ).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Show errors" }));
    expect(rowNames()).toEqual(["invoke_agent", "search_tool"]);
    await waitFor(() =>
      expect(screen.queryByText(/span failed/)).not.toBeInTheDocument(),
    );
  });

  it("folds kinds past the first four into +N on a collapsed row", () => {
    const many = [
      span("root", undefined),
      ...["llm", "tool", "agent", "chain", "embedding", "rerank"].map((kind) =>
        span(`c-${kind}`, "root", { ampAttributes: { kind } }),
      ),
    ];
    setup({ spans: many });
    fireEvent.click(screen.getByRole("button", { name: "Collapse root" }));
    const summary = screen.getByRole("img", { name: /^Hides 6 spans/ });
    expect(summary).toHaveTextContent("+2");
  });

  it("warns when a span's parent is missing from the trace", () => {
    setup({ spans: [...spans, span("stray", "gone")] });
    expect(
      screen.getByText("Some trace details are missing or incomplete."),
    ).toBeInTheDocument();
    expect(screen.getByLabelText("Parent span missing")).toBeInTheDocument();
  });

  it("shows Tokens and Time by default, without a status column or the timeline", () => {
    setup();
    expect(
      screen.getAllByRole("columnheader").map((h) => h.textContent),
    ).toEqual(["Span", "Tokens", "Time"]);
  });

  it("shows each span's own tokens, and a dash for a span that reports none", () => {
    setup();
    const llmRow = screen.getByText("ChatOpenAI.chat").closest("tr")!;
    expect(within(llmRow).getByText("1,480")).toBeInTheDocument();
    const toolRow = screen.getByText("search_tool").closest("tr")!;
    expect(within(toolRow).getByText("—")).toBeInTheDocument();
  });

  it("selects a span from the keyboard, with Enter or Space on its row", () => {
    const { onSelect } = setup();
    const toolRow = screen.getByText("search_tool").closest("tr")!;
    expect(toolRow).toHaveAttribute("tabindex", "0");
    fireEvent.keyDown(toolRow, { key: "Enter" });
    expect(onSelect).toHaveBeenLastCalledWith(spans[2]);
    fireEvent.keyDown(screen.getByText("ChatOpenAI.chat").closest("tr")!, { key: " " });
    expect(onSelect).toHaveBeenLastCalledWith(spans[1]);
    // Enter on the expand button toggles the row, and leaves the selection alone.
    onSelect.mockClear();
    fireEvent.keyDown(screen.getByRole("button", { name: "Collapse invoke_agent" }), {
      key: "Enter",
    });
    expect(onSelect).not.toHaveBeenCalled();
  });

  it("says when the trace has more spans than were loaded", () => {
    setup({ totalSpans: 1500 });
    expect(
      screen.getByText("Showing the first 3 of 1,500 spans. Token totals count only these."),
    ).toBeInTheDocument();
  });

  it("says nothing about missing spans when every span loaded", () => {
    setup();
    expect(screen.queryByText(/Showing the first/)).not.toBeInTheDocument();
  });

  it("lists a span sent twice once", () => {
    setup({ spans: [...spans, ...spans] });
    expect(rowNames()).toEqual(["invoke_agent", "ChatOpenAI.chat", "search_tool"]);
  });

  it("draws each span on the trace's timeline", () => {
    localStorage.setItem(
      "amp.traces.spanColumns",
      JSON.stringify(["timeline"]),
    );
    setup();
    expect(screen.getAllByRole("img", { name: "Runs 12.20s" })).toHaveLength(3);
    expect(
      screen.getByRole("columnheader", { name: "Timeline" }),
    ).toBeInTheDocument();
    // Three spans of 12.2s, a second apart: about 14.2s, in marks of 5s.
    expect(screen.getByText("10s")).toBeInTheDocument();
  });

  it("hides and shows columns from the Columns menu, and remembers the choice", () => {
    setup();
    fireEvent.click(screen.getByRole("button", { name: "Columns" }));
    fireEvent.click(screen.getByRole("menuitemcheckbox", { name: "Timeline" }));
    fireEvent.click(screen.getByRole("menuitemcheckbox", { name: "Tokens" }));
    fireEvent.keyDown(screen.getByRole("menu"), { key: "Escape" });
    expect(
      screen.getByRole("columnheader", { name: "Timeline" }),
    ).toBeInTheDocument();
    expect(
      screen.queryByRole("columnheader", { name: "Tokens" }),
    ).not.toBeInTheDocument();
    expect(
      screen.getByRole("columnheader", { name: "Time" }),
    ).toBeInTheDocument();
    expect(
      JSON.parse(localStorage.getItem("amp.traces.spanColumns") ?? "[]"),
    ).toEqual(["time", "timeline"]);
  });

  it("starts with the remembered columns", () => {
    localStorage.setItem(
      "amp.traces.spanColumns",
      JSON.stringify(["timeline"]),
    );
    setup();
    expect(
      screen.queryByRole("columnheader", { name: "Time" }),
    ).not.toBeInTheDocument();
    expect(
      screen.getByRole("columnheader", { name: /Timeline/ }),
    ).toBeInTheDocument();
  });

  const spanScores = {
    evaluators: ["Relevance", "Safety"],
    bySpan: new Map([
      [
        "ChatOpenAI.chat",
        {
          average: 0.755,
          scoredCount: 1,
          evaluators: new Map([
            ["Relevance", { score: 0.755 }],
            ["Safety", { skipReason: "nothing configured" }],
          ]),
        },
      ],
    ]),
  };

  it("shows each span's average score in its own column, and a dash where none", () => {
    setup({ spanScores });
    expect(screen.getByRole("columnheader", { name: "Avg score" })).toBeInTheDocument();
    const scored = screen.getByRole("row", { name: /ChatOpenAI\.chat/ });
    expect(within(scored).getByText("76%")).toBeInTheDocument();
    const other = screen.getByRole("row", { name: /search_tool/ });
    expect(within(other).queryByText(/%$/)).toBeNull();
  });

  it("shows no score columns, nor offers them, without scores", () => {
    setup();
    expect(screen.queryByRole("columnheader", { name: "Avg score" })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Columns" }));
    expect(
      screen.queryByRole("menuitemcheckbox", { name: "Average evaluator score" }),
    ).toBeNull();
    expect(screen.queryByRole("separator")).toBeNull();
  });

  it("offers a column per evaluator, and remembers it apart from the other columns", () => {
    setup({ spanScores });
    fireEvent.click(screen.getByRole("button", { name: "Columns" }));
    // The score columns come after a divider, each evaluator's named as one.
    const menu = screen.getByRole("menu");
    const separator = within(menu).getByRole("separator");
    const average = within(menu).getByRole("menuitemcheckbox", { name: "Average evaluator score" });
    expect(separator.nextElementSibling).toBe(average);
    fireEvent.click(screen.getByRole("menuitemcheckbox", { name: "Eval: Safety" }));
    fireEvent.keyDown(screen.getByRole("menu"), { key: "Escape" });
    expect(screen.getByRole("columnheader", { name: "Safety" })).toBeInTheDocument();
    const scored = screen.getByRole("row", { name: /ChatOpenAI\.chat/ });
    expect(within(scored).getByText("Skipped")).toBeInTheDocument();
    expect(
      JSON.parse(localStorage.getItem("amp.traces.spanScoreColumns") ?? "[]"),
    ).toEqual(["average", "evaluator:Safety"]);
    expect(
      JSON.parse(localStorage.getItem("amp.traces.spanColumns") ?? "[]"),
    ).toEqual(["tokens", "time"]);
  });
});
