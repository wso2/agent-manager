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

import { Box, Chip, Stack, Typography } from "@wso2/oxygen-ui";
import type { ScoreValue, TraceScoresResponse } from "@agent-management-platform/types";

interface TraceScoresProps {
  scores?: TraceScoresResponse;
  // The selected span, whose own scores are listed after the trace's.
  spanId?: string | null;
}

/** One evaluator's score, or why it was skipped, with its explanation as plain text. */
function ScoreRow({ value }: { value: ScoreValue }) {
  const skipped = value.score === undefined;
  return (
    <Box sx={{ border: 1, borderColor: "divider", borderRadius: 1, p: 1 }}>
      <Stack direction="row" spacing={1} alignItems="center">
        <Typography variant="body2" fontWeight={500}>
          {value.evaluatorName}
        </Typography>
        <Chip
          size="small"
          variant="outlined"
          color={skipped ? "default" : "primary"}
          label={skipped ? "Skipped" : `${((value.score ?? 0) * 100).toFixed(0)}%`}
        />
      </Stack>
      {(value.explanation || value.skipReason) && (
        <Typography
          variant="caption"
          color="text.secondary"
          component="p"
          sx={{ whiteSpace: "pre-wrap", wordBreak: "break-word", mt: 0.5 }}
        >
          {value.explanation ?? value.skipReason}
        </Typography>
      )}
    </Box>
  );
}

/** The trace's scores from every monitor, and the selected span's. */
export function TraceScores({ scores, spanId }: TraceScoresProps) {
  const monitors = scores?.monitors ?? [];
  const traceValues = monitors.flatMap((m) => m.evaluators);
  const spanValues = spanId
    ? monitors.flatMap((m) =>
        m.spans.filter((s) => s.spanId === spanId).flatMap((s) => s.evaluators),
      )
    : [];
  if (traceValues.length === 0 && spanValues.length === 0) return null;
  return (
    <Stack spacing={1.5} sx={{ p: 2 }}>
      {traceValues.length > 0 && (
        <Stack spacing={1}>
          <Typography variant="subtitle2">Trace scores</Typography>
          {traceValues.map((v) => (
            <ScoreRow key={`${v.runId}-${v.evaluatorName}`} value={v} />
          ))}
        </Stack>
      )}
      {spanValues.length > 0 && (
        <Stack spacing={1}>
          <Typography variant="subtitle2">Span scores</Typography>
          {spanValues.map((v) => (
            <ScoreRow key={`${v.runId}-${v.evaluatorName}`} value={v} />
          ))}
        </Stack>
      )}
    </Stack>
  );
}
