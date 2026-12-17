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

import React, { useCallback, useEffect, useReducer } from "react";
import type { TraceFilters } from "@agent-management-platform/types";
import {
  Button,
  Checkbox,
  Divider,
  FormControlLabel,
  Grow,
  IconButton,
  Paper,
  Popper,
  type PopperProps,
  Stack,
  Typography,
} from "@wso2/oxygen-ui";
import { X as CloseIcon } from "@wso2/oxygen-ui-icons-react";
import {
  EMPTY_DRAFT,
  MAX_SCORE_PRESETS,
  MIN_SCORE_PRESETS,
  type TraceFilterDraft,
  formatScore,
  isDraftValid,
  scoreBoundsError,
} from "../traceFilters";
import type { TraceTime } from "../traceTime";
import {
  FilterSection,
  FilterTextField,
  PillGroup,
  ThresholdField,
  TimeRangeField,
} from "./TraceFilterControls";

export const TRACE_FILTERS_DRAWER_ID = "trace-filters-drawer";

// Wide enough for two columns of fields.
const TRACE_FILTERS_DRAWER_WIDTH = 760;

// Space between the Filters button and the panel.
const PANEL_GAP = 6;

// Places the panel below the button and caps its height at the space left above the
// window's bottom (16px margin). Popper reruns this on resize and scroll.
const PANEL_MODIFIERS: PopperProps["modifiers"] = [
  { name: "offset", options: { offset: [0, PANEL_GAP] } },
  {
    name: "fitBelowAnchor",
    enabled: true,
    phase: "beforeWrite",
    fn: ({ state }) => {
      const anchorBottom = state.elements.reference.getBoundingClientRect().bottom;
      state.elements.popper.style.setProperty(
        "--trace-filters-max-height",
        `${window.innerHeight - anchorBottom - PANEL_GAP - 16}px`,
      );
    },
  },
];

interface SectionProps {
  draft: TraceFilterDraft;
  onDraftChange: (draft: TraceFilterDraft) => void;
  onSubmit: () => void;
}

/** Sets one filter in the draft. */
const withFilter = <K extends keyof TraceFilters>(
  draft: TraceFilterDraft,
  key: K,
  value: TraceFilters[K],
): TraceFilterDraft => ({ ...draft, filters: { ...draft.filters, [key]: value } });

const STATUS_OPTIONS = [
  { value: "all", label: "All" },
  { value: "error", label: "Errors" },
  { value: "ok", label: "Success" },
];

/** All, Errors or Success. */
const StatusSection: React.FC<SectionProps> = ({ draft, onDraftChange }) => (
  <FilterSection title="Status">
    <PillGroup
      aria-label="Status"
      options={STATUS_OPTIONS}
      value={draft.filters.status ?? "all"}
      onChange={(v) =>
        onDraftChange(withFilter(draft, "status", v === "error" || v === "ok" ? v : undefined))}
    />
  </FilterSection>
);

/** A preset window, or a custom start and end. */
const TimeSection: React.FC<SectionProps & { appliedTime: TraceTime }> = ({
  draft,
  appliedTime,
  onDraftChange,
}) => (
  <FilterSection title="Time range">
    <TimeRangeField
      time={draft.time}
      applied={appliedTime}
      onChange={(time) => onDraftChange({ ...draft, time })}
    />
  </FilterSection>
);

/** Latency, tokens and steps thresholds. */
const PerformanceSection: React.FC<SectionProps> = (props) => (
  <FilterSection title="Performance">
    <ThresholdField thresholdKey="minDurationMs" {...props} />
    <ThresholdField thresholdKey="minTokens" {...props} />
    <ThresholdField thresholdKey="minSpanCount" {...props} />
  </FilterSection>
);

/** Model, tool, tool failure and MCP server. */
const ModelToolsSection: React.FC<SectionProps> = ({ draft, onDraftChange, onSubmit }) => (
  <FilterSection title="Model and tools">
    <FilterTextField
      label="Model"
      placeholder="e.g. gpt-4o"
      value={draft.filters.model}
      onChange={(v) => onDraftChange(withFilter(draft, "model", v))}
      onSubmit={onSubmit}
    />
    <FilterTextField
      label="Tool called"
      placeholder="e.g. search_web"
      value={draft.filters.tool}
      onChange={(v) => onDraftChange(withFilter(draft, "tool", v))}
      onSubmit={onSubmit}
    />
    <FormControlLabel
      label="Only traces where a tool call failed"
      control={
        <Checkbox
          size="small"
          checked={!!draft.filters.toolError}
          onChange={(e) => onDraftChange(withFilter(draft, "toolError", e.target.checked))}
        />
      }
      slotProps={{ typography: { variant: "body2" } }}
    />
    <FilterTextField
      label="MCP server"
      placeholder="e.g. github"
      value={draft.filters.mcpServer}
      onChange={(v) => onDraftChange(withFilter(draft, "mcpServer", v))}
      onSubmit={onSubmit}
    />
  </FilterSection>
);

/** Conversation ID, in monospace, or no conversation ID at all. */
const ConversationSection: React.FC<SectionProps> = ({ draft, onDraftChange, onSubmit }) => {
  const missing = !!draft.filters.missing?.includes("conversationId");
  return (
    <FilterSection title="Conversation">
      <FilterTextField
        label="Conversation ID"
        placeholder=""
        monospace
        disabled={missing}
        value={missing ? "" : draft.filters.conversationId}
        onChange={(v) => onDraftChange(withFilter(draft, "conversationId", v))}
        onSubmit={onSubmit}
      />
      <FormControlLabel
        label="Only traces without a conversation ID"
        control={
          <Checkbox
            size="small"
            checked={missing}
            onChange={(e) =>
              onDraftChange(withFilter(draft, "missing", e.target.checked ? ["conversationId"] : []))}
          />
        }
        slotProps={{ typography: { variant: "body2" } }}
      />
    </FilterSection>
  );
};

// The pill for no score bound or any evaluator.
const ANY = "any";

/** Pills for a score bound: Any, the presets, and the applied value when it is none of them. */
const scoreOptions = (presets: number[], current: number | undefined, sign: string) =>
  [
    { value: ANY, label: "Any" },
    ...[...new Set([...presets, ...(current === undefined ? [] : [current])])]
      .sort((a, b) => a - b)
      .map((n) => ({ value: String(n), label: `${sign} ${formatScore(n)}` })),
  ];

/** Score bounds, their evaluator, and whether the trace's or any span's scores count. */
const ScoreSection: React.FC<SectionProps & { evaluators: string[] }> = ({
  draft,
  onDraftChange,
  evaluators,
}) => {
  const { minScore, maxScore, evaluator, scoreLevel } = draft.filters;
  const bound = (v: string) => (v === ANY ? undefined : Number(v));
  const names = [...new Set([...evaluators, ...(evaluator ? [evaluator] : [])])];
  const error = scoreBoundsError(draft);
  return (
    <FilterSection title="Score">
      <Typography variant="body2" color="text.secondary">Score at least</Typography>
      <PillGroup
        aria-label="Score at least"
        options={scoreOptions(MIN_SCORE_PRESETS, minScore, "≥")}
        value={minScore === undefined ? ANY : String(minScore)}
        onChange={(v) => onDraftChange(withFilter(draft, "minScore", bound(v)))}
      />
      <Typography variant="body2" color="text.secondary">Score at most</Typography>
      <PillGroup
        aria-label="Score at most"
        options={scoreOptions(MAX_SCORE_PRESETS, maxScore, "≤")}
        value={maxScore === undefined ? ANY : String(maxScore)}
        onChange={(v) => onDraftChange(withFilter(draft, "maxScore", bound(v)))}
      />
      {error && (
        <Typography variant="caption" color="error">
          {error}
        </Typography>
      )}
      <Typography variant="body2" color="text.secondary">Evaluator</Typography>
      <PillGroup
        aria-label="Evaluator"
        options={[{ value: ANY, label: "Any" }, ...names.map((n) => ({ value: n, label: n }))]}
        value={evaluator ?? ANY}
        onChange={(v) => onDraftChange(withFilter(draft, "evaluator", v === ANY ? undefined : v))}
      />
      <Typography variant="body2" color="text.secondary">Scores of</Typography>
      <PillGroup
        aria-label="Scores of"
        options={[
          { value: "trace", label: "The trace" },
          { value: "span", label: "Any span" },
        ]}
        value={scoreLevel ?? "trace"}
        onChange={(v) =>
          onDraftChange(withFilter(draft, "scoreLevel", v === "span" ? "span" : undefined))}
      />
    </FilterSection>
  );
};

export interface TraceFiltersDrawerProps {
  /** The Filters button the panel hangs from. */
  anchorEl: HTMLElement;
  draft: TraceFilterDraft;
  /** The list's window, which Filter doesn't recheck. */
  appliedTime: TraceTime;
  onDraftChange: (draft: TraceFilterDraft) => void;
  onApply: () => void;
  onClose: () => void;
  /** Evaluators the score filter offers; without it the drawer has no score filter. */
  scoreEvaluators?: string[];
}

/** Panel under the Filters button that edits a draft; Filter applies it, Escape discards it. */
export const TraceFiltersDrawer: React.FC<TraceFiltersDrawerProps> = ({
  anchorEl,
  draft,
  appliedTime,
  onDraftChange,
  onApply,
  onClose,
  scoreEvaluators,
}) => {
  const valid = isDraftValid(draft, appliedTime);
  // Rerenders so a window that went stale since the last render shows its error.
  const [, rerender] = useReducer((n: number) => n + 1, 0);
  /** Applies the draft unless a custom value is invalid, checked now as the 14-day limit moves. */
  const submit = () => {
    if (isDraftValid(draft, appliedTime)) onApply();
    else rerender();
  };

  // An end just ahead of now turns valid once the clock passes it; rerender then so Filter enables.
  const end = "preset" in draft.time ? null : draft.time.end;
  useEffect(() => {
    const wait = end ? end.getTime() - Date.now() : NaN;
    if (!(wait > 0 && wait <= 60 * 60 * 1000)) return;
    const id = setTimeout(rerender, wait + 1);
    return () => clearTimeout(id);
  }, [end]);
  const sectionProps = { draft, onDraftChange, onSubmit: submit };

  // A callback ref, as the panel mounts in the portal after this component.
  const focusOnMount = useCallback(
    (el: HTMLElement | null) => el?.focus({ preventScroll: true }),
    [],
  );

  // Escape anywhere closes the drawer; an open menu takes its own Escape first.
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") onClose();
    };
    document.addEventListener("keydown", onKeyDown);
    return () => document.removeEventListener("keydown", onKeyDown);
  }, [onClose]);

  return (
    <Popper
      open
      anchorEl={anchorEl}
      // Filters sits at the bar's right end, so the panel opens leftwards from it.
      placement="bottom-end"
      transition
      // Not a tooltip; the panel inside is the landmark.
      role="presentation"
      modifiers={PANEL_MODIFIERS}
      sx={{ zIndex: (theme) => theme.zIndex.mobileStepper }}
    >
      {({ TransitionProps, placement }) => (
        <Grow
          {...TransitionProps}
          style={{
            transformOrigin: placement.startsWith("top") ? "right bottom" : "right top",
          }}
        >
          <Paper
            ref={focusOnMount}
            id={TRACE_FILTERS_DRAWER_ID}
            component="aside"
            aria-label="Filters"
            tabIndex={-1}
            elevation={8}
            sx={{
              maxHeight: "var(--trace-filters-max-height)",
              width: TRACE_FILTERS_DRAWER_WIDTH,
              maxWidth: "calc(100vw - 32px)",
              display: "flex",
              flexDirection: "column",
              border: 1,
              borderColor: "divider",
              borderRadius: 1.5,
              overflow: "hidden",
              outline: "none",
              // Opaque, as the trace details drawer is, so the list doesn't show through.
              bgcolor: "background.default",
              backgroundImage: "none",
              backdropFilter: "none",
            }}
          >
            <Stack
              direction="row"
              alignItems="center"
              justifyContent="space-between"
              sx={{
                pl: 2.5,
                pr: 1.5,
                py: 1.5,
                borderBottom: 1,
                borderColor: "divider",
              }}
            >
              <Typography variant="h6" component="h2">
                Filters
              </Typography>
              <IconButton size="small" aria-label="Close filters" onClick={onClose}>
                <CloseIcon size={18} />
              </IconButton>
            </Stack>
            {/* Status and time across the top, then two columns that stack on narrow windows;
                scrolls only if the window is short. */}
            <Stack
              spacing={2.5}
              divider={<Divider flexItem />}
              sx={{ flex: 1, minHeight: 0, overflowY: "auto", px: 2.5, py: 2 }}
            >
              <StatusSection {...sectionProps} />
              <TimeSection {...sectionProps} appliedTime={appliedTime} />
              <Stack
                direction={{ xs: "column", sm: "row" }}
                spacing={3}
                divider={<Divider orientation="vertical" flexItem />}
              >
                <Stack spacing={2.5} divider={<Divider flexItem />} sx={{ flex: 1, minWidth: 0 }}>
                  <PerformanceSection {...sectionProps} />
                  <ConversationSection {...sectionProps} />
                </Stack>
                <Stack spacing={2.5} divider={<Divider flexItem />} sx={{ flex: 1, minWidth: 0 }}>
                  <ModelToolsSection {...sectionProps} />
                  {scoreEvaluators && (
                    <ScoreSection {...sectionProps} evaluators={scoreEvaluators} />
                  )}
                </Stack>
              </Stack>
            </Stack>
            <Stack
              direction="row"
              alignItems="center"
              justifyContent="space-between"
              sx={{ px: 2.5, py: 1.5, borderTop: 1, borderColor: "divider" }}
            >
              <Button size="small" variant="text" onClick={() => onDraftChange(EMPTY_DRAFT)}>
                Reset
              </Button>
              <Button size="small" variant="contained" disabled={!valid} onClick={submit}>
                Filter
              </Button>
            </Stack>
          </Paper>
        </Grow>
      )}
    </Popper>
  );
};
