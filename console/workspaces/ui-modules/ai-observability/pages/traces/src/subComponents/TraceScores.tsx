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

import { useMemo, useState } from "react";
import { Box, ButtonBase, Card, Popover, Stack, Tooltip, Typography } from "@wso2/oxygen-ui";
import { getDonutColorForPercent } from "@agent-management-platform/shared-component";
import type { ScoreValue, TraceScoresResponse } from "@agent-management-platform/types";

export const formatScore = (score: number) => `${(score * 100).toFixed(0)}%`;

/** A score, with the monitor that gave it. */
export interface MonitorScore extends ScoreValue {
  /** The monitor's name, or its ID when the name isn't known. */
  monitor: string;
}

type MonitorNames = ReadonlyMap<string, string>;

/** The trace's own scores, from every monitor. */
export function traceScoreValues(
  scores?: TraceScoresResponse,
  monitorNames?: MonitorNames,
): MonitorScore[] {
  return (scores?.monitors ?? []).flatMap((m) => {
    const monitor = monitorNames?.get(m.monitorId) ?? m.monitorId;
    return m.evaluators.map((v) => ({ ...v, monitor }));
  });
}

/** One span's scores, from every monitor. */
export function spanScoreValues(
  scores: TraceScoresResponse | undefined,
  spanId: string | null | undefined,
  monitorNames?: MonitorNames,
): MonitorScore[] {
  if (!spanId) return [];
  return (scores?.monitors ?? []).flatMap((m) => {
    const monitor = monitorNames?.get(m.monitorId) ?? m.monitorId;
    return m.spans
      .filter((s) => s.spanId === spanId)
      .flatMap((s) => s.evaluators)
      .map((v) => ({ ...v, monitor }));
  });
}

/**
 * One evaluator's result on a span: its score, averaged if several monitors gave one, or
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

/** One evaluator's result on the trace or a span, over every monitor that runs it. */
export interface EvaluatorScore {
  evaluatorName: string;
  /** The mean of the monitors that scored it; undefined when every one skipped it. */
  score?: number;
  /** Each monitor's result: a monitor keeps only its latest, so there is one per monitor. */
  results: MonitorScore[];
}

/**
 * One entry per evaluator, however many monitors run it: the mean of its scores, or
 * skipped. The lowest scores come first, as they are the ones to look at; skipped
 * evaluators last.
 */
export function scoresByEvaluator(values: MonitorScore[]): EvaluatorScore[] {
  const byName = new Map<string, MonitorScore[]>();
  for (const v of values) {
    byName.set(v.evaluatorName, [...(byName.get(v.evaluatorName) ?? []), v]);
  }
  const merged = [...byName].map(([evaluatorName, results]) => {
    const scored = results.filter((r) => r.score !== undefined);
    return {
      evaluatorName,
      results,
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

const scoreResult = (score?: number) => (score === undefined ? "Skipped" : formatScore(score));

/** The colour of a score's number: good, middling or poor; none when skipped. */
const scoreColor = (score?: number) =>
  score === undefined ? "text.secondary" : `${getDonutColorForPercent(score * 100)}.main`;

/** Each monitor's result for an evaluator, with its explanation as plain text. */
function ScoreResults({ value }: { value: EvaluatorScore }) {
  const { evaluatorName, results } = value;
  const scoredCount = results.filter((r) => r.score !== undefined).length;
  return (
    <Stack spacing={1.5}>
      <Box>
        <Typography variant="subtitle2" sx={{ wordBreak: "break-word" }}>
          {evaluatorName}
        </Typography>
        {scoredCount > 1 && (
          <Typography variant="caption" color="text.secondary" component="p">
            {`${scoreResult(value.score)} is the mean of ${scoredCount} monitors' scores.`}
          </Typography>
        )}
      </Box>
      {results.map((r) => {
        const why = r.explanation ?? r.skipReason;
        return (
          <Box key={`${r.monitor}-${r.runId}`}>
            <Stack direction="row" spacing={1} alignItems="baseline">
              <Typography variant="body2" fontWeight={700} color={scoreColor(r.score)}>
                {scoreResult(r.score)}
              </Typography>
              <Typography
                variant="caption"
                color="text.secondary"
                sx={{ minWidth: 0, wordBreak: "break-word" }}
              >
                {r.monitor}
              </Typography>
            </Stack>
            {why && (
              <Typography
                variant="body2"
                component="p"
                sx={{ mt: 0.5, whiteSpace: "pre-wrap", wordBreak: "break-word" }}
              >
                {why}
              </Typography>
            )}
          </Box>
        );
      })}
    </Stack>
  );
}

/**
 * One evaluator's score as one part of the strip: the score, coloured by how good it
 * is, then the evaluator under it, like a count in the token usage card. With an
 * explanation, or more than one monitor, it opens them in a popover, which scrolls: an
 * explanation can run to paragraphs.
 */
function ScoreStat({ value }: { value: EvaluatorScore }) {
  const [anchor, setAnchor] = useState<HTMLElement | null>(null);
  const { evaluatorName, results } = value;
  const result = scoreResult(value.score);
  const monitors = results.length;
  const hasDetail = monitors > 1 || !!(results[0].explanation ?? results[0].skipReason);
  const stat = (
    <>
      <Typography
        variant="subtitle2"
        component="span"
        sx={{
          display: "block",
          lineHeight: 1.25,
          fontWeight: 700,
          fontVariantNumeric: "tabular-nums",
          whiteSpace: "nowrap",
          color: scoreColor(value.score),
        }}
      >
        {result}
        {monitors > 1 && (
          <Typography
            component="span"
            variant="caption"
            color="text.secondary"
            sx={{ ml: 0.5, fontWeight: 400 }}
          >
            {`· ${monitors} monitors`}
          </Typography>
        )}
      </Typography>
      <Typography
        className="evaluator-name"
        variant="caption"
        color="text.secondary"
        noWrap
        component="span"
        sx={{ display: "block" }}
      >
        {evaluatorName}
      </Typography>
    </>
  );
  if (!hasDetail) return <Box sx={{ minWidth: 0, maxWidth: 200 }}>{stat}</Box>;
  return (
    <>
      <Tooltip title="Show details">
        <ButtonBase
          onClick={(e) => setAnchor(e.currentTarget)}
          aria-haspopup="dialog"
          aria-expanded={!!anchor}
          aria-label={
            `${evaluatorName}: ${result}` + (monitors > 1 ? `, from ${monitors} monitors` : "")
          }
          sx={{
            display: "block",
            textAlign: "left",
            minWidth: 0,
            maxWidth: 200,
            borderRadius: 0.5,
            "&:hover .evaluator-name, &:focus-visible .evaluator-name": { textDecoration: "underline" },
          }}
        >
          {stat}
        </ButtonBase>
      </Tooltip>
      <Popover
        open={!!anchor}
        anchorEl={anchor}
        onClose={() => setAnchor(null)}
        anchorOrigin={{ vertical: "bottom", horizontal: "left" }}
        slotProps={{
          paper: {
            sx: { p: 2, width: 400, maxHeight: "min(480px, 60vh)", overflowY: "auto" },
            role: "dialog",
            "aria-label": `${evaluatorName} score details`,
            // Focusable, so the arrow keys scroll it.
            tabIndex: 0,
          },
        }}
      >
        <ScoreResults value={value} />
      </Popover>
    </>
  );
}

interface ScoreCardsProps {
  /** Names the list, as "Trace scores" or "Span scores". */
  label: string;
  values: MonitorScore[];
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
