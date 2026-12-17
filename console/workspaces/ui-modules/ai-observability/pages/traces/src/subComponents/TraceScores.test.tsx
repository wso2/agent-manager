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
import {
  type MonitorScore,
  ScoreCards,
  spanScoreSummaries,
  spanScoreValues,
  traceScoreValues,
} from "./TraceScores";

const value = (extra: Partial<MonitorScore>): MonitorScore => ({
  evaluatorName: "Helpfulness",
  level: "trace",
  runId: "r-1",
  monitor: "Quality",
  createdAt: "2026-11-01T12:00:00Z",
  ...extra,
});

const renderCards = (values: MonitorScore[]) =>
  render(
    <ThemeProvider theme={createTheme()}>
      <ScoreCards label="Trace scores" values={values} />
    </ThemeProvider>,
  );

const cards = () =>
  within(screen.getByRole("list", { name: "Trace scores" })).getAllByRole("listitem");

/** Opens an evaluator's details, by its button's name. */
const openDetails = (name: string) => {
  fireEvent.click(screen.getByRole("button", { name }));
  return screen.getByRole("dialog", { name: "Helpfulness score details" });
};

describe("ScoreCards", () => {
  it("shows a score as a percentage, and opens its explanation and monitor", () => {
    renderCards([value({ score: 0.756, explanation: "Mostly helpful" })]);
    expect(screen.getByText("Trace scores")).toBeInTheDocument();
    expect(within(cards()[0]).getByText("76%")).toBeInTheDocument();
    expect(screen.queryByText("Mostly helpful")).not.toBeInTheDocument();
    const details = openDetails("Helpfulness: 76%");
    expect(within(details).getByText("Mostly helpful")).toBeInTheDocument();
    expect(within(details).getByText("Quality")).toBeInTheDocument();
  });

  it("offers no details for a score with nothing more to say", () => {
    renderCards([value({ score: 0.5 })]);
    expect(screen.queryByRole("button")).not.toBeInTheDocument();
  });

  it("shows an explanation with HTML or a script tag as text", () => {
    const html = '<img src=x onerror="alert(1)"><script>alert(2)</script>';
    renderCards([value({ score: 0.5, explanation: html })]);
    expect(within(openDetails("Helpfulness: 50%")).getByText(html)).toBeInTheDocument();
    expect(document.querySelector("script")).toBeNull();
    expect(document.querySelector("img")).toBeNull();
  });

  it("shows a skipped score, with its reason in its details", () => {
    renderCards([value({ skipReason: "no LLM span" })]);
    expect(screen.getByText("Skipped")).toBeInTheDocument();
    expect(
      within(openDetails("Helpfulness: Skipped")).getByText("no LLM span"),
    ).toBeInTheDocument();
  });

  it("shows one card per evaluator, the mean of its monitors, and names each in its details", () => {
    renderCards([
      value({ monitor: "Strict", score: 1, explanation: "Great" }),
      value({ monitor: "Lenient", score: 0.5, explanation: "Fine" }),
      value({ monitor: "Sampled", skipReason: "n/a" }),
    ]);
    expect(cards()).toHaveLength(1);
    expect(screen.getByText("75%")).toBeInTheDocument();
    expect(screen.getByText("· 3 monitors")).toBeInTheDocument();
    const details = openDetails("Helpfulness: 75%, from 3 monitors");
    // Only the two that scored it count towards the mean.
    expect(
      within(details).getByText("75% is the mean of 2 monitors' scores."),
    ).toBeInTheDocument();
    expect(within(details).getByText("Strict").parentElement).toHaveTextContent("100%");
    expect(within(details).getByText("Lenient").parentElement).toHaveTextContent("50%");
    expect(within(details).getByText("Sampled").parentElement).toHaveTextContent("Skipped");
  });

  it("puts the lowest scores first and skipped ones last", () => {
    renderCards([
      value({ evaluatorName: "Safety", skipReason: "n/a" }),
      value({ evaluatorName: "Latency", score: 0.9 }),
      value({ evaluatorName: "Relevance", score: 0.2 }),
    ]);
    expect(cards().map((c) => c.textContent)).toEqual([
      "20%Relevance",
      "90%Latency",
      "SkippedSafety",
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

  it("names the monitor behind each score, by its ID when the name isn't known", () => {
    const names = new Map([["m-1", "Quality monitor"]]);
    expect(traceScoreValues(response, names).map((v) => v.monitor)).toEqual(["Quality monitor"]);
    expect(spanScoreValues(response, "s-1", names).map((v) => v.monitor)).toEqual([
      "Quality monitor",
      "Quality monitor",
      "m-2",
    ]);
  });
});
