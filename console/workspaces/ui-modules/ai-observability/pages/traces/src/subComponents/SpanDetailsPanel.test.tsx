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

import { fireEvent, render, screen, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { ThemeProvider, createTheme } from "@wso2/oxygen-ui";
import type { LLMTokenUsage, Span } from "@agent-management-platform/types";
import { SpanDetailsPanel } from "./SpanDetailsPanel";
import { formattedMessage } from "./spanDetails/Overview";

vi.mock("@agent-management-platform/views", () => ({
  FadeIn: ({ children }: { children: React.ReactNode }) => <>{children}</>,
  MarkdownView: ({ content }: { content: string }) => <div>{content}</div>,
  JSONView: ({ json }: { json: string }) => <pre>{json}</pre>,
}));
// The Monaco editor doesn't run in jsdom.
vi.mock("./spanDetails/AttributesSection", () => ({
  AttributesSection: ({
    attributes,
  }: {
    attributes: Record<string, unknown>;
  }) => <pre data-testid="raw-json">{JSON.stringify(attributes)}</pre>,
}));

const llmSpan: Span = {
  spanId: "span-1",
  name: "ChatOpenAI.chat",
  startTime: "2026-12-04T12:13:11.000Z",
  durationInNanos: 12_210_000_000,
  attributes: { "gen_ai.request.model": "gpt-4o", "http.route": "/chat" },
  ampAttributes: {
    kind: "llm",
    input: [
      { role: "system", content: "You are helpful." },
      { role: "user", content: "How does AMP handle observability?" },
    ],
    output: [
      {
        role: "assistant",
        content: "It captures traces.",
        toolCalls: [{ id: "c1", name: "search", arguments: '{"q":"amp"}' }],
      },
    ],
    data: {
      model: "gpt-4o",
      vendor: "openai",
      temperature: 0.2,
      tokenUsage: { inputTokens: 900, outputTokens: 12, totalTokens: 912 },
      tools: [{ name: "search" }],
    },
  },
};

const rowTokens: LLMTokenUsage = { inputTokens: 900, outputTokens: 12, totalTokens: 912 };

/** `tokens` null: the span's row reports none. */
function setup(span: Span | null = llmSpan, tokens: LLMTokenUsage | null = rowTokens) {
  return render(
    <ThemeProvider theme={createTheme()}>
      <SpanDetailsPanel span={span} tokens={tokens ?? undefined} />
    </ThemeProvider>,
  );
}

describe("SpanDetailsPanel", () => {
  it("renders nothing without a span", () => {
    const { container } = setup(null);
    expect(container).toBeEmptyDOMElement();
  });

  it("heads the panel with kind, name, status, duration, token usage and model", () => {
    setup();
    expect(
      screen.getByRole("heading", { name: "ChatOpenAI.chat" }),
    ).toBeInTheDocument();
    expect(screen.getByText("LLM")).toBeInTheDocument();
    expect(screen.getByText("Success")).toBeInTheDocument();
    expect(screen.getByText(/12\.21s/)).toHaveTextContent(/^12\.21s$/);
    const usage = screen.getByRole("group", { name: "Token usage" });
    expect(usage).toHaveTextContent("912Tokens");
    expect(usage).toHaveTextContent("900Input");
    expect(usage).toHaveTextContent("12Output");
    expect(within(usage).queryByText("Cache read")).not.toBeInTheDocument();
    expect(screen.getByLabelText("Model")).toHaveTextContent("openai/gpt-4o");
    expect(screen.getByLabelText("Temperature")).toHaveTextContent("0.2");
  });

  it("shows the row's tokens, not the span's own details", () => {
    // A tool span that reports gen_ai.usage.* has tokens in its row, and no data in its details.
    setup(
      { ...llmSpan, name: "execute_tool search", ampAttributes: { kind: "tool" } },
      { inputTokens: 30, outputTokens: 5, totalTokens: 35 },
    );
    expect(screen.getByRole("group", { name: "Token usage" })).toHaveTextContent("35Tokens");
  });

  it("shows the input read from the cache when the span reports it", () => {
    setup(llmSpan, { ...rowTokens, cacheReadInputTokens: 640 });
    expect(screen.getByRole("group", { name: "Token usage" })).toHaveTextContent("640Cache read");
  });

  it("shows no token usage when the row has none", () => {
    setup(llmSpan, null);
    expect(screen.queryByRole("group", { name: "Token usage" })).not.toBeInTheDocument();
  });

  it("shows a CrewAI agent's usage as the crew's, apart from the span's own tokens", () => {
    setup(
      {
        ...llmSpan,
        name: "Researcher._execute_core",
        ampAttributes: {
          kind: "agent",
          data: {
            framework: "crewai",
            tokenUsage: { inputTokens: 1200, outputTokens: 300, totalTokens: 1500 },
          },
        },
      },
      null,
    );
    expect(screen.queryByRole("group", { name: "Token usage" })).not.toBeInTheDocument();
    expect(screen.getByText("Crew: 1,500 tokens")).toBeInTheDocument();
  });

  it("shows an unknown-role message as written, not parsed as JSON", () => {
    setup({
      ...llmSpan,
      ampAttributes: {
        kind: "llm",
        input: [{ role: "unknown", content: '{"account":"9007199254740993"}' }],
      },
    });
    expect(screen.getByText('{"account":"9007199254740993"}')).toBeInTheDocument();
  });

  it("shows the conversation by role, with the system prompt folded into the metadata", () => {
    setup();
    const cards = screen.getAllByTestId("message-card");
    expect(
      cards.map((c) => within(c).getAllByText(/./)[0].textContent),
    ).toEqual(["User", "Assistant", "System"]);
    expect(screen.getByText("Tool call: search")).toBeInTheDocument();
    expect(
      screen.getByText("System prompt & run metadata"),
    ).toBeInTheDocument();
    expect(screen.getByText("912 (900 in, 12 out)")).toBeInTheDocument();
    expect(screen.getByText("span-1")).toBeInTheDocument();
  });

  it("lists attributes with a search, and shows the raw span as JSON", () => {
    setup();
    fireEvent.click(screen.getByRole("tab", { name: "Attributes" }));
    expect(screen.getByText("http.route")).toBeInTheDocument();
    fireEvent.change(
      screen.getByRole("textbox", { name: "Search attributes" }),
      {
        target: { value: "model" },
      },
    );
    expect(screen.queryByText("http.route")).not.toBeInTheDocument();
    expect(screen.getByText("gen_ai.request.model")).toBeInTheDocument();
    fireEvent.change(
      screen.getByRole("textbox", { name: "Search attributes" }),
      {
        target: { value: "zzz" },
      },
    );
    expect(
      screen.getByText("No attributes match the search."),
    ).toBeInTheDocument();

    fireEvent.click(screen.getByRole("tab", { name: "Raw JSON" }));
    expect(screen.getByTestId("raw-json")).toHaveTextContent(
      '"spanId":"span-1"',
    );
  });

  it("shows the tools the model was offered", () => {
    setup();
    fireEvent.click(screen.getByRole("tab", { name: "Tools" }));
    expect(screen.getByText("search")).toBeInTheDocument();
  });

  it("names a failure and offers a Status tab, and goes back to Overview for a span without it", () => {
    const failed: Span = {
      ...llmSpan,
      spanId: "span-2",
      attributes: undefined,
      ampAttributes: {
        kind: "tool",
        input: "plain text input",
        status: {
          error: true,
          errorType: "TimeoutError",
          message: "timed out",
        },
        data: { name: "search" },
      },
    };
    const { rerender } = setup(failed, null);
    expect(screen.getByText("TimeoutError")).toBeInTheDocument();
    expect(
      screen.queryByRole("tab", { name: "Attributes" }),
    ).not.toBeInTheDocument();
    expect(screen.getByText("Input")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("tab", { name: "Status" }));
    expect(screen.getByRole("tab", { name: "Status" })).toHaveAttribute(
      "aria-selected",
      "true",
    );

    rerender(
      <ThemeProvider theme={createTheme()}>
        <SpanDetailsPanel span={llmSpan} />
      </ThemeProvider>,
    );
    expect(screen.getByRole("tab", { name: "Overview" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
  });

  it("points to the system prompt when that is the span's only input", () => {
    setup({
      ...llmSpan,
      ampAttributes: {
        kind: "llm",
        input: [{ role: "system", content: "Be brief." }],
      },
    });
    expect(
      screen.getByText(
        "This span's only input is system messages, under System prompt & run metadata below.",
      ),
    ).toBeInTheDocument();
  });

  it("never shows a tab the span lacks, even for one render", () => {
    const errorSpy = vi.spyOn(console, "error").mockImplementation(() => {});
    const failed: Span = {
      ...llmSpan,
      ampAttributes: { kind: "tool", status: { error: true, message: "boom" } },
    };
    const { rerender } = setup(failed, null);
    fireEvent.click(screen.getByRole("tab", { name: "Status" }));
    rerender(
      <ThemeProvider theme={createTheme()}>
        <SpanDetailsPanel span={llmSpan} />
      </ThemeProvider>,
    );
    expect(screen.getByRole("tab", { name: "Overview" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    expect(errorSpy.mock.calls.flat().join(" ")).not.toMatch(
      /Tabs component is invalid/,
    );
    errorSpy.mockRestore();
  });

  it("says when a span recorded no messages", () => {
    setup({
      ...llmSpan,
      attributes: undefined,
      ampAttributes: { kind: "chain" },
    });
    expect(
      screen.getByText("This span recorded no input or output."),
    ).toBeInTheDocument();
    expect(screen.getByText("Run metadata")).toBeInTheDocument();
  });
});

describe("formattedMessage", () => {
  it("keeps a numeric string as written, not rounded", () => {
    expect(formattedMessage('{"account":"9007199254740993"}')).toBe(
      JSON.stringify({ account: "9007199254740993" }, null, 2),
    );
  });

  it("still opens JSON nested in a string, and JSON encoded twice", () => {
    expect(formattedMessage('{"args":"{\\"q\\":\\"amp\\"}"}')).toBe(
      JSON.stringify({ args: { q: "amp" } }, null, 2),
    );
    expect(formattedMessage(JSON.stringify(JSON.stringify({ a: 1 })))).toBe(
      JSON.stringify({ a: 1 }, null, 2),
    );
  });
});
