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
import { describe, expect, it } from "vitest";
import { ThemeProvider, createTheme } from "@wso2/oxygen-ui";
import type { ScoreValue, TraceScoresResponse } from "@agent-management-platform/types";
import { ScoreCards, spanScoreSummaries } from "./TraceScores";

const value = (extra: Partial<ScoreValue>): ScoreValue => ({
  evaluatorName: "Helpfulness",
  level: "trace",
  runId: "r-1",
  createdAt: "2026-11-01T12:00:00Z",
  ...extra,
});

const renderCards = (values: ScoreValue[]) =>
  render(
    <ThemeProvider theme={createTheme()}>
      <ScoreCards label="Trace scores" values={values} />
    </ThemeProvider>,
  );

const cards = () =>
  within(screen.getByRole("list", { name: "Trace scores" })).getAllByRole("listitem");

describe("ScoreCards", () => {
  it("shows a score as a percentage, with its explanation on hover", async () => {
    renderCards([value({ score: 0.756, explanation: "Mostly helpful" })]);
    expect(screen.getByText("Trace scores")).toBeInTheDocument();
    expect(within(cards()[0]).getByText("76%")).toBeInTheDocument();
    fireEvent.mouseOver(screen.getByText("Helpfulness"));
    expect(await screen.findByText("Mostly helpful")).toBeInTheDocument();
  });

  it("shows an explanation with HTML or a script tag as text", async () => {
    const html = '<img src=x onerror="alert(1)"><script>alert(2)</script>';
    renderCards([value({ score: 0.5, explanation: html })]);
    fireEvent.mouseOver(screen.getByText("Helpfulness"));
    expect(await screen.findByText(html)).toBeInTheDocument();
    expect(document.querySelector("script")).toBeNull();
    expect(document.querySelector("img")).toBeNull();
  });

  it("shows a skipped score, with its reason in its name", () => {
    renderCards([value({ skipReason: "no LLM span" })]);
    expect(screen.getByText("Skipped")).toBeInTheDocument();
    expect(screen.getByLabelText("Helpfulness: Skipped. no LLM span")).toBeInTheDocument();
  });

  it("shows one card per evaluator, the mean of its runs, and each run on hover", async () => {
    renderCards([
      value({ score: 1, explanation: "Great" }),
      value({ runId: "r-2", score: 0.5, explanation: "Fine" }),
    ]);
    expect(cards()).toHaveLength(1);
    expect(screen.getByText("75%")).toBeInTheDocument();
    expect(screen.getByLabelText("Helpfulness: 75%, mean of 2 runs")).toBeInTheDocument();
    fireEvent.mouseOver(screen.getByText("Helpfulness"));
    expect(
      await screen.findByText(/Mean of 2 runs: • 100% — Great • 50% — Fine/),
    ).toBeInTheDocument();
  });

  it("puts the lowest scores first and skipped ones last", () => {
    renderCards([
      value({ evaluatorName: "Safety", skipReason: "n/a" }),
      value({ evaluatorName: "Latency", score: 0.9 }),
      value({ evaluatorName: "Relevance", score: 0.2 }),
    ]);
    expect(cards().map((c) => within(c).getByRole("paragraph").textContent)).toEqual([
      "Relevance",
      "Latency",
      "Safety",
    ]);
  });

  it("shows nothing without scores", () => {
    const { container } = renderCards([]);
    expect(container).toBeEmptyDOMElement();
  });
});

describe("spanScoreSummaries", () => {
  const span = (spanId: string, evaluators: ScoreValue[]) => ({ spanId, evaluators });
  const response: TraceScoresResponse = {
    traceId: "t",
    monitors: [
      {
        monitorId: "m-1",
        evaluators: [value({ evaluatorName: "Latency", score: 0.9 })],
        spans: [
          span("s-1", [
            value({ evaluatorName: "Relevance", score: 1 }),
            value({ evaluatorName: "Safety", skipReason: "nothing configured" }),
          ]),
          span("s-2", [value({ evaluatorName: "Safety", skipReason: "n/a" })]),
        ],
      },
      {
        monitorId: "m-2",
        evaluators: [],
        spans: [span("s-1", [value({ evaluatorName: "Relevance", score: 0.5 })])],
      },
    ],
  };

  it("lists every evaluator, and gives each span its own and an average of the scored ones", () => {
    const { bySpan, evaluators } = spanScoreSummaries(response);
    expect(evaluators).toEqual(["Relevance", "Safety"]);
    const s1 = bySpan.get("s-1")!;
    expect(s1.evaluators.get("Relevance")).toEqual({ score: 0.75 });
    expect(s1.evaluators.get("Safety")).toEqual({ skipReason: "nothing configured" });
    expect(s1.average).toBe(0.75);
    expect(s1.scoredCount).toBe(1);
    expect(bySpan.get("s-2")!.average).toBeUndefined();
  });

  it("leaves the trace's own scores off every span", () => {
    const { bySpan } = spanScoreSummaries(response);
    expect([...bySpan.keys()]).toEqual(["s-1", "s-2"]);
  });
});
