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

import { useEffect, useRef, useState } from "react";
import { Link as RouterLink } from "react-router-dom";
import {
  Box,
  Button,
  Card,
  Divider,
  IconButton,
  Link,
  Stack,
  Tooltip,
  Typography,
} from "@wso2/oxygen-ui";
import { ClipboardCheck, Copy, Plus } from "@wso2/oxygen-ui-icons-react";
import type { TraceOverview } from "@agent-management-platform/types";
import { copyToClipboard } from "@agent-management-platform/shared-component";
import { formatStartTime } from "../traceTime";
import { formatSpanDuration } from "./spanTree/spanTree";
import { ScoreCards, type MonitorScore } from "./TraceScores";

interface TraceSummaryProps {
  /** The trace's row in the list, which carries what the trace has as a whole. */
  overview?: TraceOverview;
  /** The trace's own scores; empty when it has none or the viewer may not read them. */
  scores: MonitorScore[];
  /** The agent has no monitor, so nothing scores its traces. */
  hasNoMonitors?: boolean;
  /** Where a monitor is added; omit when the viewer may not add one. */
  createMonitorPath?: string;
}

/** One label over its value. */
function Field({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <Stack spacing={0.25} sx={{ minWidth: 0 }}>
      <Typography variant="caption" color="text.secondary">
        {label}
      </Typography>
      <Box sx={{ display: "flex", alignItems: "center", minHeight: 24, minWidth: 0 }}>
        {children}
      </Box>
    </Stack>
  );
}

const valueSx = {
  overflow: "hidden",
  textOverflow: "ellipsis",
  whiteSpace: "nowrap",
  fontVariantNumeric: "tabular-nums",
} as const;

const idSx = {
  ...valueSx,
  maxWidth: 260,
  fontFamily: "monospace",
  fontSize: "0.8125rem",
} as const;

interface TraceTitleMetaProps {
  traceId: string;
  /** The trace's conversation, shown before its ID when it has one. */
  conversationId?: string;
  /** Filters the trace list to the conversation. Omit to show it as text. */
  onConversationSelect?: (conversationId: string) => void;
}

/**
 * After the drawer's "Trace Details:" title: the trace's conversation, when it has one,
 * then its ID with a button that copies it, as "<conversation> / <trace ID>".
 */
export function TraceTitleMeta({
  traceId,
  conversationId,
  onConversationSelect,
}: TraceTitleMetaProps) {
  const [copied, setCopied] = useState(false);
  const timerRef = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  useEffect(() => () => clearTimeout(timerRef.current), []);
  const copy = async () => {
    if (!(await copyToClipboard(traceId))) return;
    setCopied(true);
    clearTimeout(timerRef.current);
    timerRef.current = setTimeout(() => setCopied(false), 1500);
  };
  return (
    <Stack direction="row" alignItems="center" spacing={0.75} sx={{ minWidth: 0, ml: 1 }}>
      {conversationId && (
        <>
          <Tooltip title={`Conversation ${conversationId}: show its traces`}>
            {onConversationSelect ? (
              <Link
                component="button"
                underline="hover"
                aria-label={`Filter by conversation ${conversationId}`}
                onClick={() => onConversationSelect(conversationId)}
                sx={{ ...idSx, textAlign: "left" }}
              >
                {conversationId}
              </Link>
            ) : (
              <Typography component="span" sx={idSx}>
                {conversationId}
              </Typography>
            )}
          </Tooltip>
          <Typography component="span" color="text.disabled" aria-hidden>
            /
          </Typography>
        </>
      )}
      <Tooltip title={`Trace ${traceId}`}>
        <Typography component="span" color="text.secondary" sx={idSx}>
          {traceId}
        </Typography>
      </Tooltip>
      <Tooltip title={copied ? "Copied!" : "Copy trace ID"}>
        <IconButton size="small" aria-label="Copy trace ID" onClick={copy}>
          <Copy size={14} />
        </IconButton>
      </Tooltip>
    </Stack>
  );
}

/**
 * Says that no monitor scores the agent's traces, beside a link to add one when the
 * viewer may. Laid out in one row, like the scores it stands in for.
 */
export function NoMonitorCard({ createMonitorPath }: { createMonitorPath?: string }) {
  return (
    <Box
      role="note"
      aria-label="No monitors"
      sx={{
        display: "flex",
        alignItems: "center",
        flexWrap: "wrap",
        gap: 2,
        px: 2,
        py: 1.5,
        border: 1,
        borderStyle: "dashed",
        borderColor: "divider",
        borderRadius: 1,
      }}
    >
      <Box
        aria-hidden
        sx={{
          display: "flex",
          alignItems: "center",
          justifyContent: "center",
          width: 40,
          height: 40,
          flexShrink: 0,
          borderRadius: "50%",
          bgcolor: "action.hover",
          color: "primary.main",
        }}
      >
        <ClipboardCheck size={20} />
      </Box>
      <Box sx={{ flex: 1, minWidth: 200 }}>
        <Typography variant="subtitle2">Evaluate this agent with a monitor</Typography>
        <Typography variant="body2" color="text.secondary">
          {createMonitorPath
            ? "No monitor scores this agent yet. Create one to score its traces, agents and LLM calls."
            : "No monitor scores this agent yet. Ask someone who manages monitors to create one."}
        </Typography>
      </Box>
      {createMonitorPath && (
        <Button
          variant="contained"
          size="small"
          component={RouterLink}
          to={createMonitorPath}
          startIcon={<Plus size={16} />}
        >
          Create monitor
        </Button>
      )}
    </Box>
  );
}

/**
 * What the trace has as a whole, in one row: when and how long it ran and its size,
 * then its scores. Its
 * conversation and ID are in the drawer's title. Nothing when there is none of it.
 */
export function TraceSummary({
  overview,
  scores,
  hasNoMonitors = false,
  createMonitorPath,
}: TraceSummaryProps) {
  // Scores a monitor wrote before it was deleted still show; the card only stands in
  // for scores the trace doesn't have.
  const showNoMonitor = hasNoMonitors && scores.length === 0;
  if (!overview && scores.length === 0 && !showNoMonitor) return null;
  return (
    <Card role="region" aria-label="Trace summary" sx={{ px: 2, py: 1.5 }}>
      {/* The trace's details, then its scores beside them; on a narrow drawer the scores
        wrap below. */}
      <Box
        sx={{
          display: "flex",
          flexWrap: "wrap",
          alignItems: "flex-start",
          columnGap: 4,
          rowGap: 1.25,
        }}
      >
        <Stack
          direction="row"
          spacing={3}
          rowGap={1}
          flexWrap="wrap"
          useFlexGap
          sx={{ flexShrink: 0, maxWidth: "100%" }}
        >
          {overview && (
            <>
              <Field label="Started">
                <Typography variant="body2" component="span" sx={valueSx}>
                  {formatStartTime(overview.startTime)}
                </Typography>
              </Field>
              <Field label="Duration">
                <Typography variant="body2" component="span" sx={valueSx}>
                  {formatSpanDuration(overview.durationInNanos)}
                </Typography>
              </Field>
              <Field label="Spans">
                <Typography variant="body2" component="span" sx={valueSx}>
                  {overview.spanCount.toLocaleString()}
                </Typography>
              </Field>
              {overview.tokenUsage && (
                <Field label="Tokens">
                  <Typography variant="body2" component="span" sx={valueSx}>
                    {overview.tokenUsage.totalTokens.toLocaleString()}
                    {overview.tokenUsage.partial && (
                      <Tooltip title="At least this many: only the first LLM spans are counted">
                        <span>+</span>
                      </Tooltip>
                    )}
                  </Typography>
                  <Typography
                    variant="caption"
                    color="text.secondary"
                    component="span"
                    sx={{ ...valueSx, ml: 1 }}
                  >
                    {`${overview.tokenUsage.inputTokens.toLocaleString()} in · ${overview.tokenUsage.outputTokens.toLocaleString()} out`}
                  </Typography>
                </Field>
              )}
            </>
          )}
        </Stack>
        {(scores.length > 0 || showNoMonitor) && (
          <>
            {overview && <Divider orientation="vertical" flexItem />}
            <Box sx={{ flex: "1 1 360px", minWidth: 0 }}>
              <ScoreCards label="Trace scores" values={scores} layout="row" />
              {showNoMonitor && <NoMonitorCard createMonitorPath={createMonitorPath} />}
            </Box>
          </>
        )}
      </Box>
    </Card>
  );
}

