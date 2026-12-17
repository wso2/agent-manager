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

import { useMemo } from "react";
import { Box, Card, Stack, Tooltip, Typography } from "@wso2/oxygen-ui";
import { getDonutColorForPercent } from "@agent-management-platform/shared-component";
import type { ScoreValue, TraceScoresResponse } from "@agent-management-platform/types";

export const formatScore = (score: number) => `${(score * 100).toFixed(0)}%`;

/** The trace's own scores, from every monitor. */
export function traceScoreValues(scores?: TraceScoresResponse): ScoreValue[] {
  return (scores?.monitors ?? []).flatMap((m) => m.evaluators);
}

/** One span's scores, from every monitor. */
export function spanScoreValues(
  scores: TraceScoresResponse | undefined,
  spanId: string | null | undefined,
): ScoreValue[] {
  if (!spanId) return [];
  return (scores?.monitors ?? []).flatMap((m) =>
    m.spans.filter((s) => s.spanId === spanId).flatMap((s) => s.evaluators),
  );
}

/**
 * One evaluator's result on a span: its score, averaged if several runs scored it, or
 * why it was skipped.
 */
export interface SpanEvaluatorScore {
  score?: number;
  skipReason?: string;
}

/** A span's scores: each evaluator's, and their mean over the scored ones. */
export interface SpanScoreSummary {
  average?: number;
  scoredCount: number;
  evaluators: Map<string, SpanEvaluatorScore>;
}

export interface TraceSpanScores {
  bySpan: Map<string, SpanScoreSummary>;
  /** Every evaluator that ran on the trace's spans, by name, sorted. */
  evaluators: string[];
}

/**
 * Each span's scores across every monitor. Skipped evaluators are kept, but don't count
 * towards a span's average. The trace's own scores aren't any span's.
 */
export function spanScoreSummaries(scores?: TraceScoresResponse): TraceSpanScores {
  const acc = new Map<
    string,
    Map<string, { total: number; count: number; skipReason?: string }>
  >();
  for (const monitor of scores?.monitors ?? []) {
    for (const span of monitor.spans) {
      const bySpan = acc.get(span.spanId) ?? new Map();
      acc.set(span.spanId, bySpan);
      for (const v of span.evaluators) {
        const e = bySpan.get(v.evaluatorName) ?? { total: 0, count: 0 };
        bySpan.set(v.evaluatorName, e);
        if (v.score === undefined) e.skipReason ??= v.skipReason;
        else {
          e.total += v.score;
          e.count += 1;
        }
      }
    }
  }

  const names = new Set<string>();
  const bySpan = new Map<string, SpanScoreSummary>();
  acc.forEach((evals, spanId) => {
    const evaluators = new Map<string, SpanEvaluatorScore>();
    let total = 0;
    let scoredCount = 0;
    evals.forEach((e, name) => {
      names.add(name);
      if (e.count > 0) {
        const score = e.total / e.count;
        evaluators.set(name, { score });
        total += score;
        scoredCount += 1;
      } else {
        evaluators.set(name, { skipReason: e.skipReason });
      }
    });
    bySpan.set(spanId, {
      average: scoredCount > 0 ? total / scoredCount : undefined,
      scoredCount,
      evaluators,
    });
  });
  return { bySpan, evaluators: [...names].sort((a, b) => a.localeCompare(b)) };
}

/** One evaluator's result on the trace or a span, over every run that scored it. */
export interface EvaluatorScore {
  evaluatorName: string;
  /** The mean of the runs that scored it; undefined when every run skipped it. */
  score?: number;
  runs: ScoreValue[];
}

/**
 * One entry per evaluator, however many monitors or runs scored it: the mean of its
 * scores, or skipped. The lowest scores come first, as they are the ones to look at;
 * skipped evaluators last.
 */
export function scoresByEvaluator(values: ScoreValue[]): EvaluatorScore[] {
  const byName = new Map<string, ScoreValue[]>();
  for (const v of values) {
    byName.set(v.evaluatorName, [...(byName.get(v.evaluatorName) ?? []), v]);
  }
  const merged = [...byName].map(([evaluatorName, runs]) => {
    const scored = runs.filter((r) => r.score !== undefined);
    return {
      evaluatorName,
      runs,
      score: scored.length
        ? scored.reduce((sum, r) => sum + (r.score ?? 0), 0) / scored.length
        : undefined,
    };
  });
  return merged.sort(
    (a, b) =>
      (a.score ?? Infinity) - (b.score ?? Infinity) ||
      a.evaluatorName.localeCompare(b.evaluatorName),
  );
}

const runResult = (r: ScoreValue) =>
  r.score === undefined ? "Skipped" : formatScore(r.score);

/** What a score's tooltip says: its explanation, or each run's when several scored it. */
function scoreDetail({ runs }: EvaluatorScore): string | undefined {
  if (runs.length === 1) return runs[0].explanation ?? runs[0].skipReason;
  return [
    `Mean of ${runs.length} runs:`,
    ...runs.map((r) => {
      const why = r.explanation ?? r.skipReason;
      return `• ${runResult(r)}${why ? ` — ${why}` : ""}`;
    }),
  ].join("\n");
}

/** The colour of a score's number: good, middling or poor; none when skipped. */
const scoreColor = (score?: number) =>
  score === undefined ? "text.secondary" : `${getDonutColorForPercent(score * 100)}.main`;

/**
 * One evaluator's score as one part of the strip: the score, coloured by how good it
 * is, then the evaluator under it, like a count in the token usage card.
 */
function ScoreStat({ value }: { value: EvaluatorScore }) {
  const skipped = value.score === undefined;
  const result = skipped ? "Skipped" : formatScore(value.score ?? 0);
  const detail = scoreDetail(value);
  const runs = value.runs.length;
  const stat = (
    <Box
      tabIndex={detail ? 0 : undefined}
      aria-label={
        `${value.evaluatorName}: ${result}` +
        (runs > 1 ? `, mean of ${runs} runs` : detail ? `. ${detail}` : "")
      }
      sx={{ minWidth: 0, maxWidth: 200 }}
    >
      <Typography
        variant="subtitle2"
        sx={{
          lineHeight: 1.25,
          fontWeight: 700,
          fontVariantNumeric: "tabular-nums",
          whiteSpace: "nowrap",
          color: scoreColor(value.score),
        }}
      >
        {result}
        {runs > 1 && (
          <Typography
            component="span"
            variant="caption"
            color="text.secondary"
            sx={{ ml: 0.5, fontWeight: 400 }}
          >
            {`· ${runs} runs`}
          </Typography>
        )}
      </Typography>
      <Typography variant="caption" color="text.secondary" noWrap component="p">
        {value.evaluatorName}
      </Typography>
    </Box>
  );
  return detail ? (
    <Tooltip title={<span style={{ whiteSpace: "pre-wrap" }}>{detail}</span>}>{stat}</Tooltip>
  ) : (
    stat
  );
}

interface ScoreCardsProps {
  /** Names the list, as "Trace scores" or "Span scores". */
  label: string;
  values: ScoreValue[];
  /**
   * grid wraps the scores onto more lines and scrolls down past two; row keeps them in
   * one line that scrolls sideways.
   */
  layout?: "grid" | "row";
}

/**
 * A labelled strip of scores, one per evaluator, lowest first, set apart by lines like
 * the token usage card; nothing when there are no scores.
 */
export function ScoreCards({ label, values, layout = "grid" }: ScoreCardsProps) {
  const merged = useMemo(() => scoresByEvaluator(values), [values]);
  if (merged.length === 0) return null;
  const row = layout === "row";
  return (
    <Stack spacing={0.75} sx={{ minWidth: 0 }}>
      <Typography variant="caption" color="text.secondary">
        {label}
      </Typography>
      <Card
        variant="outlined"
        // As tall as the token usage card, so the two line up when they share a row.
        sx={{
          px: 1.25,
          py: 0.75,
          minHeight: 48,
          display: "flex",
          ...(row ? { overflowX: "auto" } : { maxHeight: 112, overflowY: "auto" }),
        }}
      >
        <Stack
          // Auto margins centre the list but give way once it overflows; alignItems on the
          // card would push the first line, the lowest scores, out of scrolling reach.
          sx={{ my: "auto" }}
          role="list"
          aria-label={label}
          direction="row"
          alignItems="center"
          spacing={1.5}
          rowGap={1}
          flexWrap={row ? "nowrap" : "wrap"}
          useFlexGap
        >
          {/* Lines between the scores are borders, not dividers, so the list holds only
            its items. */}
          {merged.map((v, i) => (
            <Box
              role="listitem"
              key={v.evaluatorName}
              sx={{
                minWidth: 0,
                flexShrink: 0,
                alignSelf: "stretch",
                display: "flex",
                alignItems: "center",
                ...(i > 0 && { pl: 1.5, borderLeft: 1, borderColor: "divider" }),
              }}
            >
              <ScoreStat value={v} />
            </Box>
          ))}
        </Stack>
      </Card>
    </Stack>
  );
}
