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

import { type KeyboardEvent, useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { LLMTokenUsage, Span } from "@agent-management-platform/types";
import {
  Alert,
  Box,
  Button,
  Card,
  Chip,
  Collapse,
  IconButton,
  ListingTable,
  SearchBar,
  Stack,
  type SxProps,
  type Theme,
  Tooltip,
  Typography,
} from "@wso2/oxygen-ui";
import { ChevronRight, Coins, Info, X, XCircle } from "@wso2/oxygen-ui-icons-react";
import { ColumnsMenu } from "../TraceColumnsMenu";
import {
  enterSx,
  fadeInSx,
  leaveSx,
  MOTION_MS,
  prefersReducedMotion,
} from "./motion";
import {
  formatScore,
  type SpanEvaluatorScore,
  type TraceSpanScores,
} from "../TraceScores";
import { SpanFilterChips, SpanFiltersButton } from "./SpanFilters";
import {
  SpanKindBadge,
  spanKindColorToken,
  spanKindIcon,
  spanKindLabel,
} from "./SpanKindBadge";
import {
  buildSpanTree,
  type DescendantSummary,
  formatSpanDuration,
  isErrorSpan,
  isFiltering,
  kindCounts,
  NO_SPAN_FILTER,
  type SpanFilter,
  startMs,
  summarizeDescendants,
  timelineBar,
  type TimelineTick,
  timelineTicks,
  treeGuides,
  type TreeGuide,
  traceWindow,
  type TraceWindow,
  visibleRows,
} from "./spanTree";

// Above this many spans only the roots start expanded, so a large trace
// doesn't mount hundreds of rows at once.
const EXPAND_ALL_THRESHOLD = 50;
const INDENT_PX = 20;
// The expand button's width; a guide line runs down its middle.
const TOGGLE_PX = 28;
// The name cell's left padding, which the guide lines are placed from.
const CELL_PAD_PX = 16;
// What a span's name keeps however many columns show; past it the table scrolls sideways.
const NAME_MIN_PX = 96;
// The gap between the expand button (or its empty slot) and the kind icon.
const ICON_GAP_PX = 8;
// The chevron's inset inside the expand button.
const CHEVRON_INSET_PX = 6;

export type SpanColumn = "tokens" | "time" | "timeline";
export const SPAN_COLUMNS: { key: SpanColumn; label: string }[] = [
  { key: "tokens", label: "Tokens" },
  { key: "time", label: "Time" },
  { key: "timeline", label: "Timeline" },
];
// The timeline is opt-in from the Columns menu.
const DEFAULT_SPAN_COLUMNS: SpanColumn[] = ["tokens", "time"];
const COLUMNS_STORAGE_KEY = "acp.traces.spanColumns";

// The column choice is a per-viewer convenience, so storage failing is fine.
function loadColumns(): SpanColumn[] {
  try {
    const saved: unknown = JSON.parse(
      localStorage.getItem(COLUMNS_STORAGE_KEY) ?? "null",
    );
    if (Array.isArray(saved)) {
      return SPAN_COLUMNS.map((c) => c.key).filter((k) => saved.includes(k));
    }
  } catch {
    // Use the default below.
  }
  return DEFAULT_SPAN_COLUMNS;
}

function saveColumns(columns: SpanColumn[]) {
  try {
    localStorage.setItem(COLUMNS_STORAGE_KEY, JSON.stringify(columns));
  } catch {
    // Not remembered; it still applies while the drawer is open.
  }
}

// The score columns: the average, and one per evaluator. Kept apart from the columns
// above, since which evaluators exist depends on the trace.
export const AVERAGE_SCORE_COLUMN = "average";
const DEFAULT_SCORE_COLUMNS = [AVERAGE_SCORE_COLUMN];
const SCORE_COLUMNS_STORAGE_KEY = "acp.traces.spanScoreColumns";
const evaluatorColumn = (name: string) => `evaluator:${name}`;

function loadScoreColumns(): string[] {
  try {
    const saved: unknown = JSON.parse(
      localStorage.getItem(SCORE_COLUMNS_STORAGE_KEY) ?? "null",
    );
    if (Array.isArray(saved)) {
      return saved.filter((k): k is string => typeof k === "string");
    }
  } catch {
    // Use the default below.
  }
  return DEFAULT_SCORE_COLUMNS;
}

function saveScoreColumns(columns: string[]) {
  try {
    localStorage.setItem(SCORE_COLUMNS_STORAGE_KEY, JSON.stringify(columns));
  } catch {
    // Not remembered; it still applies while the drawer is open.
  }
}

/** A score cell, like the tokens cell: a percentage, "Skipped" or a dash. */
function SpanScore({ value, title }: { value?: SpanEvaluatorScore; title?: string }) {
  if (value?.score === undefined) {
    const skipped = !!value;
    const content = (
      <Typography variant="body2" component="span" color="text.disabled" sx={{ whiteSpace: "nowrap" }}>
        {skipped ? "Skipped" : "—"}
      </Typography>
    );
    return skipped && value.skipReason ? (
      <Tooltip title={value.skipReason}>{content}</Tooltip>
    ) : (
      content
    );
  }
  const text = (
    <Typography
      variant="body2"
      component="span"
      color="text.secondary"
      sx={{ fontVariantNumeric: "tabular-nums", whiteSpace: "nowrap" }}
    >
      {formatScore(value.score)}
    </Typography>
  );
  return title ? <Tooltip title={title}>{text}</Tooltip> : text;
}

// Kinds shown on a collapsed row before the rest fold into "+N".
const MAX_HIDDEN_KINDS = 4;

/** On a collapsed row: the kinds of the spans it hides, with counts, and any failures. */
function HiddenSpans({ summary }: { summary: DescendantSummary }) {
  const shown = summary.kinds.slice(0, MAX_HIDDEN_KINDS);
  const rest = summary.kinds
    .slice(MAX_HIDDEN_KINDS)
    .reduce((n, [, c]) => n + c, 0);
  const list = summary.kinds
    .map(([k, n]) => `${n} ${spanKindLabel(k)}`)
    .join(", ");
  const failures = summary.errors > 0 ? `, ${summary.errors} failed` : "";
  const label = `Hides ${summary.total} span${summary.total === 1 ? "" : "s"}: ${list}${failures}`;
  return (
    <Tooltip title={label}>
      <Stack
        direction="row"
        spacing={0.75}
        alignItems="center"
        role="img"
        aria-label={label}
        sx={{ flexShrink: 0, ml: 0.5, color: "text.secondary", ...fadeInSx }}
      >
        {shown.map(([kind, count]) => {
          const Icon = spanKindIcon(kind);
          return (
            <Stack
              key={kind}
              direction="row"
              spacing={0.25}
              alignItems="center"
            >
              <Box
                component="span"
                sx={{ display: "inline-flex", color: spanKindColorToken(kind) }}
              >
                <Icon size={12} aria-hidden />
              </Box>
              <Typography
                variant="caption"
                sx={{ fontVariantNumeric: "tabular-nums" }}
              >
                {count}
              </Typography>
            </Stack>
          );
        })}
        {rest > 0 && <Typography variant="caption">+{rest}</Typography>}
        {summary.errors > 0 && (
          <Box
            component="span"
            sx={{ display: "inline-flex", color: "error.main" }}
          >
            <X size={12} aria-hidden />
          </Box>
        )}
      </Stack>
    </Tooltip>
  );
}

/**
 * A span's total tokens, split in a tooltip; a dash when it reports none. On a
 * root row or a collapsed row, `summed` marks the tokens of the span and the spans
 * below it.
 */
function SpanTokens({ usage, summed }: { usage?: LLMTokenUsage; summed: boolean }) {
  if (!usage) {
    return (
      <Typography variant="body2" component="span" color="text.disabled">
        —
      </Typography>
    );
  }
  return (
    <Tooltip
      title={`${summed ? "This span and the spans below it: " : ""}${usage.inputTokens.toLocaleString()} input, ${usage.outputTokens.toLocaleString()} output`}
    >
      <Typography
        variant="body2"
        component="span"
        color="text.secondary"
        sx={{
          display: "inline-flex",
          alignItems: "center",
          gap: 0.5,
          fontVariantNumeric: "tabular-nums",
          whiteSpace: "nowrap",
          fontWeight: summed ? 600 : undefined,
        }}
      >
        <Coins size={14} aria-hidden style={{ flexShrink: 0 }} />
        {summed && "Σ "}
        {usage.totalTokens.toLocaleString()}
      </Typography>
    </Tooltip>
  );
}

/** The span's start and length against the whole trace, as a bar on a track. */
const visuallyHidden = {
  position: "absolute",
  width: 1,
  height: 1,
  overflow: "hidden",
  clip: "rect(0 0 0 0)",
  whiteSpace: "nowrap",
} as const;

// Room each time mark needs, so labels such as "1.25s" never touch.
const TICK_SPACING_PX = 56;

/** The timeline's header: round time marks across the trace, read as "Timeline". */
function TimelineAxis({
  ticks,
  onWidth,
}: {
  ticks: TimelineTick[];
  onWidth: (width: number) => void;
}) {
  const ref = useRef<HTMLSpanElement>(null);
  // Fewer marks in a narrow column: the parent picks the count from this width.
  useEffect(() => {
    const el = ref.current;
    if (!el || typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(([entry]) =>
      onWidth(entry.contentRect.width),
    );
    observer.observe(el);
    return () => observer.disconnect();
  }, [onWidth]);
  return (
    <Box
      ref={ref}
      component="span"
      sx={{ display: "block", position: "relative", height: 20, minWidth: 140 }}
    >
      <Box component="span" sx={visuallyHidden}>
        Timeline
      </Box>
      {ticks.map((t, i) => (
        <Typography
          key={t.label}
          aria-hidden
          variant="caption"
          color="text.secondary"
          sx={{
            position: "absolute",
            top: 0,
            left: `${t.pct}%`,
            // The first mark starts at the edge; marks near the end end at it.
            transform:
              i === 0
                ? "none"
                : t.pct > 90
                  ? "translateX(-100%)"
                  : "translateX(-50%)",
            fontVariantNumeric: "tabular-nums",
            whiteSpace: "nowrap",
          }}
        >
          {t.label}
        </Typography>
      ))}
    </Box>
  );
}

function TimelineBar({
  span,
  failed,
  win,
  ticks,
}: {
  span: Span;
  failed: boolean;
  win: TraceWindow;
  ticks: TimelineTick[];
}) {
  const { offset, width } = timelineBar(span, win);
  const startNs = (startMs(span.startTime) - win.startMs) * 1e6;
  return (
    <Tooltip
      title={`Starts at +${formatSpanDuration(Math.max(startNs, 0))}, runs ${formatSpanDuration(span.durationInNanos)}`}
    >
      <Box
        role="img"
        aria-label={`Runs ${formatSpanDuration(span.durationInNanos)}`}
        sx={{
          position: "relative",
          height: 8,
          borderRadius: 4,
          bgcolor: "action.hover",
        }}
      >
        {/* Faint lines under the header's time marks, so a bar reads against them. */}
        {ticks.slice(1).map((t) => (
          <Box
            key={t.label}
            sx={{
              position: "absolute",
              top: -6,
              bottom: -6,
              left: `${t.pct}%`,
              width: "1px",
              bgcolor: "divider",
            }}
          />
        ))}
        <Box
          sx={{
            position: "absolute",
            top: 0,
            bottom: 0,
            left: `${offset}%`,
            width: `${width}%`,
            borderRadius: 4,
            bgcolor: spanKindColorToken(span.ampAttributes?.kind, failed),
          }}
        />
      </Box>
    </Tooltip>
  );
}

interface SpanTreeTableProps {
  spans: Span[];
  selectedSpanId: string | null;
  onSelect: (span: Span) => void;
  /** The trace's span count, when the API sent only the first `spans.length` of it. */
  totalSpans?: number;
  /** The trace's scores by span, for the score columns. Omit to show no score columns. */
  spanScores?: TraceSpanScores;
}

// The card behind a parent row: its gap to the row's top and bottom (the sheets sit in
// the bottom one), its reach left of the expand button, and how far each sheet sits
// behind it.
const CARD_Y_PX = 8;
const CARD_LEFT_PX = 2;
const CARD_SHEET_PX = 2;
// Its gap to the row's right end: half the cell's padding, so the right column's text
// keeps as much room inside the card as the expand button does.
const CARD_RIGHT_PX = 8;
// The tree's lines, the cards' outlines and the guides between spans alike: stronger
// than the divider, which the row lines use, so the tree stands out on any row colour,
// in light and dark mode.
const TREE_LINE = "text.disabled";

const guideLine = {
  position: "absolute",
  bgcolor: TREE_LINE,
  pointerEvents: "none",
} as const;

/**
 * Lines that tie a row to its parent: the lines of ancestors that carry on below,
 * an elbow from the parent's line into this row, and a line down to its children.
 */
function TreeGuides({
  depth,
  guide,
  noToggle,
  card,
  motion,
}: {
  depth: number;
  guide: TreeGuide;
  /** The row shows no expand button (a leaf, or any row while filtering). */
  noToggle: boolean;
  /** The row has a card behind it, which the lines stop at rather than cross. */
  card: boolean;
  /** The row's fade, on the layer itself: a transform on a wrapper would collapse it. */
  motion: SxProps<Theme>;
}) {
  // A depth's line runs down the middle of its expand button.
  const x = (d: number) => CELL_PAD_PX + d * INDENT_PX + TOGGLE_PX / 2;
  // Where a line into this row ends: at the chevron, or with no button, just short of
  // the kind icon, so it never stops in the empty slot.
  const rowStart = CELL_PAD_PX + depth * INDENT_PX;
  const reachX = card
    ? rowStart - CARD_LEFT_PX
    : noToggle
      ? rowStart + TOGGLE_PX + ICON_GAP_PX - 4
      : rowStart + CHEVRON_INSET_PX;
  return (
    <Box
      aria-hidden
      sx={[{ position: "absolute", inset: 0, pointerEvents: "none" }, ...(Array.isArray(motion) ? motion : [motion])]}
    >
      {guide.through.map((on, a) =>
        on ? (
          <Box key={a} sx={{ ...guideLine, left: x(a), top: 0, bottom: 0, width: "1px" }} />
        ) : null,
      )}
      {depth > 0 && (
        <>
          <Box
            sx={{
              ...guideLine,
              left: x(depth - 1),
              top: 0,
              width: "1px",
              ...(guide.last ? { height: "50%" } : { bottom: 0 }),
            }}
          />
          <Box
            sx={{
              ...guideLine,
              left: x(depth - 1),
              top: "50%",
              height: "1px",
              width: reachX - x(depth - 1),
            }}
          />
        </>
      )}
      {guide.opensBelow &&
        (card ? (
          // From the card's bottom edge, below the expand button.
          <Box
            sx={{ ...guideLine, left: x(depth), top: `calc(100% - ${CARD_Y_PX}px)`, bottom: 0, width: "1px" }}
          />
        ) : noToggle ? (
          // No button to hang from: the line leaves the kind icon's side and turns down.
          <>
            <Box sx={{ ...guideLine, left: x(depth), top: "50%", height: "1px", width: reachX - x(depth) }} />
            <Box sx={{ ...guideLine, left: x(depth), top: "50%", bottom: 0, width: "1px" }} />
          </>
        ) : (
          <Box
            sx={{ ...guideLine, left: x(depth), top: "calc(50% + 10px)", bottom: 0, width: "1px" }}
          />
        ))}
    </Box>
  );
}

/**
 * Behind a row with children: a card across the row, from its indent. Open, it is a
 * plain outline; collapsed, it is the top of a small stack, with two sheets peeking out
 * below and to the right for the spans it hides.
 * Drawn from the name cell, `restPx` past its end, so the other cells stay as they are;
 * it takes no room, so the row neither grows nor shifts. It has no fill, only lines in
 * the theme's disabled-text colour, so it sits on any row colour in light and dark mode.
 */
function SpanCard({
  depth,
  restPx,
  stacked,
  motion,
}: {
  depth: number;
  /** The width of the columns after the name column. */
  restPx: number;
  /** The row is collapsed. */
  stacked: boolean;
  /** The row's fade and dimming. */
  motion: SxProps<Theme>;
}) {
  return (
    <Box
      aria-hidden
      sx={[
        {
          position: "absolute",
          top: CARD_Y_PX,
          bottom: CARD_Y_PX,
          left: CELL_PAD_PX + depth * INDENT_PX - CARD_LEFT_PX,
          right: CARD_RIGHT_PX - restPx,
          pointerEvents: "none",
          borderRadius: 1,
          border: 1,
          borderColor: TREE_LINE,
          // The sheets: the card's right and bottom edges again, a step and two steps
          // behind it. Lines only, so they sit on any row colour in either theme.
          "&::before, &::after": {
            content: '""',
            position: "absolute",
            // The card's border box, which its border sits in.
            inset: -1,
            borderRadius: "inherit",
            borderRight: 1,
            borderBottom: 1,
            borderColor: TREE_LINE,
            // Open: tucked in behind the card, so collapsing slides them out.
            opacity: stacked ? 1 : 0,
            transform: "none",
            transition: "transform 0.15s, opacity 0.15s",
            "@media (prefers-reduced-motion: reduce)": { transition: "none" },
          },
          ...(stacked && {
            "&::before": { transform: `translate(${CARD_SHEET_PX}px, ${CARD_SHEET_PX}px)` },
            "&::after": {
              transform: `translate(${2 * CARD_SHEET_PX}px, ${2 * CARD_SHEET_PX}px)`,
            },
          }),
        },
        ...(Array.isArray(motion) ? motion : [motion]),
      ]}
    />
  );
}

/** The trace's spans as an indented table: kind, name (marked if failed), tokens and duration. */
export function SpanTreeTable({
  spans,
  selectedSpanId,
  onSelect,
  totalSpans,
  spanScores,
}: SpanTreeTableProps) {
  const tree = useMemo(() => buildSpanTree(spans), [spans]);
  const hidden = useMemo(() => summarizeDescendants(tree), [tree]);
  const [expanded, setExpanded] = useState<Set<string>>(() =>
    spans.length <= EXPAND_ALL_THRESHOLD
      ? new Set(spans.map((s) => s.spanId))
      : new Set(tree.roots),
  );
  const [search, setSearch] = useState("");
  const [filter, setFilter] = useState<SpanFilter>(NO_SPAN_FILTER);
  const [filtersOpen, setFiltersOpen] = useState(false);
  const [columns, setColumns] = useState<SpanColumn[]>(loadColumns);
  const show = (c: SpanColumn) => columns.includes(c);
  const [scoreColumns, setScoreColumns] = useState<string[]>(loadScoreColumns);
  // Only this trace's evaluators are offered; a remembered one this trace lacks stays
  // remembered for the next trace that has it.
  const scoreOptions = useMemo(
    () =>
      spanScores
        ? [
            // Set apart from the span's own columns, and named as evaluator scores.
            { key: AVERAGE_SCORE_COLUMN, label: "Average evaluator score", dividerBefore: true },
            ...spanScores.evaluators.map((name) => ({
              key: evaluatorColumn(name),
              label: `Eval: ${name}`,
            })),
          ]
        : [],
    [spanScores],
  );
  const showAverage = !!spanScores && scoreColumns.includes(AVERAGE_SCORE_COLUMN);
  const shownEvaluators = (spanScores?.evaluators ?? []).filter((name) =>
    scoreColumns.includes(evaluatorColumn(name)),
  );
  const win = useMemo(() => traceWindow(spans), [spans]);
  const [axisWidth, setAxisWidth] = useState(0);
  // The columns after the name column, for a collapsed row's card to reach across.
  const nameHeadRef = useRef<HTMLSpanElement>(null);
  const [restPx, setRestPx] = useState(0);
  useEffect(() => {
    const cell = nameHeadRef.current?.closest("th");
    const row = cell?.parentElement;
    if (!cell || !row || typeof ResizeObserver === "undefined") return;
    const measure = () =>
      setRestPx(row.getBoundingClientRect().width - cell.getBoundingClientRect().width);
    const observer = new ResizeObserver(measure);
    observer.observe(cell);
    observer.observe(row);
    return () => observer.disconnect();
  }, []);
  const ticks = useMemo(
    () =>
      timelineTicks(
        win.totalMs,
        axisWidth > 0
          ? Math.max(2, Math.floor(axisWidth / TICK_SPACING_PX))
          : undefined,
      ),
    [win.totalMs, axisWidth],
  );

  // In start-time order, so "first" names the earliest failure, whatever order the API sent.
  const errorSpans = useMemo(
    () => [...tree.byId.values()].filter(isErrorSpan),
    [tree],
  );
  const kinds = useMemo(() => kindCounts([...tree.byId.values()]), [tree]);
  const rows = useMemo(
    () => visibleRows(tree, expanded, search, filter),
    [tree, expanded, search, filter],
  );
  const filtering = search.trim() !== "" || isFiltering(filter);
  const guides = useMemo(() => treeGuides(rows.map((r) => r.depth)), [rows]);

  // Rows on their way out when a parent collapses: they fade, then go.
  const [leaving, setLeaving] = useState<{
    parent: string;
    ids: Set<string>;
  } | null>(null);
  const leaveTimer = useRef<ReturnType<typeof setTimeout> | undefined>(
    undefined,
  );
  useEffect(() => () => clearTimeout(leaveTimer.current), []);

  const setOpen = useCallback((id: string, open: boolean) => {
    setExpanded((prev) => {
      const next = new Set(prev);
      if (open) next.add(id);
      else next.delete(id);
      return next;
    });
  }, []);

  const toggle = useCallback(
    (id: string) => {
      // A collapse still fading out is finished now, not dropped.
      const pending = leaving;
      if (pending) {
        clearTimeout(leaveTimer.current);
        setOpen(pending.parent, false);
        setLeaving(null);
      }
      // A parent fading out already shows as collapsed, so a click expands it.
      const isOpen = expanded.has(id) && pending?.parent !== id;
      if (!isOpen) {
        setOpen(id, true);
        return;
      }
      const at = rows.findIndex((r) => r.span.spanId === id);
      const ids = new Set<string>();
      for (
        let i = at + 1;
        i < rows.length && rows[i].depth > rows[at].depth;
        i++
      ) {
        ids.add(rows[i].span.spanId);
      }
      if (ids.size === 0 || prefersReducedMotion()) {
        setOpen(id, false);
        return;
      }
      setLeaving({ parent: id, ids });
      leaveTimer.current = setTimeout(() => {
        setOpen(id, false);
        setLeaving(null);
      }, MOTION_MS);
    },
    [expanded, leaving, rows, setOpen],
  );

  // One card holds the search row, its chips and notices, the spans and the failure
  // banner, so the tools read as the table's own.
  return (
    <Card
      sx={{
        height: "100%",
        minHeight: 0,
        display: "flex",
        flexDirection: "column",
        overflow: "hidden",
      }}
    >
      <Stack spacing={1.5} sx={{ px: 2, py: 1.5 }}>
        <Stack
          direction="row"
          spacing={1.5}
          alignItems="center"
          flexWrap="wrap"
          useFlexGap
        >
          <Box sx={{ flex: "1 1 200px", minWidth: 160 }}>
            <SearchBar
              placeholder="Search spans"
              value={search}
              onChange={(e) => setSearch(e.target.value)}
              size="small"
              fullWidth
              inputProps={{ "aria-label": "Search spans" }}
            />
          </Box>
          <SpanFiltersButton
            value={filter}
            onChange={setFilter}
            kinds={kinds}
            errorCount={errorSpans.length}
            open={filtersOpen}
            onOpenChange={setFiltersOpen}
          />
          <ColumnsMenu
            options={[...SPAN_COLUMNS, ...scoreOptions]}
            visibleColumns={[...columns, ...scoreColumns]}
            onChange={(next) => {
              const nextColumns = SPAN_COLUMNS.map((c) => c.key).filter((k) => next.includes(k));
              const offered = new Set(scoreOptions.map((o) => o.key));
              // Keep remembered evaluators this trace doesn't offer.
              const nextScores = [
                ...scoreColumns.filter((k) => !offered.has(k)),
                ...scoreOptions.map((o) => o.key).filter((k) => next.includes(k)),
              ];
              setColumns(nextColumns);
              saveColumns(nextColumns);
              setScoreColumns(nextScores);
              saveScoreColumns(nextScores);
            }}
          />
        </Stack>
        <SpanFilterChips
          value={filter}
          onChange={setFilter}
          onOpenChange={setFiltersOpen}
        />

        {totalSpans !== undefined && totalSpans > spans.length && (
          <Alert severity="info">
            {`Showing the first ${spans.length.toLocaleString()} of ${totalSpans.toLocaleString()} spans. Token totals count only these.`}
          </Alert>
        )}

        {tree.orphanRoots.size > 0 && (
          <Alert severity="warning">
            Some trace details are missing or incomplete.
          </Alert>
        )}
      </Stack>

      {/* Only the rows scroll, so the header sticks to their top while the search row
          above stays in view. The card is the table's paper, so the table draws none. */}
      <Box
        sx={{
          flex: 1,
          minHeight: 0,
          display: "flex",
          flexDirection: "column",
          borderTop: 1,
          borderColor: "divider",
        }}
      >
        <ListingTable.Container
          disablePaper
          sx={{ flex: "0 1 auto", minHeight: 0, overflowY: "auto" }}
        >
          <ListingTable
            density="standard"
            aria-label="Spans"
            stickyHeader
            // ListingTable's heading is translucent, so rows would show through it as they
            // scroll. Fill it with the card's colour made opaque (Oxygen's own trick for
            // surfaces over acrylic), falling back to background.paper.
            sx={(theme) => ({
              // No row lines: the cards and tree lines already show where rows are.
              "& .MuiTableCell-body": { borderBottomColor: "transparent" },
              "& .MuiTableCell-head.MuiTableCell-stickyHeader": {
                bgcolor: "background.paper",
                "@supports (color: rgb(from red r g b))": {
                  bgcolor: `rgb(from ${(theme.vars || theme).palette.background.paper} r g b)`,
                },
              },
            })}
          >
            <ListingTable.Head>
              <ListingTable.Row>
                <ListingTable.Cell width="60%">
                  <Box component="span" ref={nameHeadRef}>
                    Span
                  </Box>
                </ListingTable.Cell>
                {show("tokens") && (
                  <ListingTable.Cell align="right" width={88}>
                    <Box component="span" sx={fadeInSx}>
                      Tokens
                    </Box>
                  </ListingTable.Cell>
                )}
                {showAverage && (
                  <ListingTable.Cell align="right" width={88}>
                    <Box component="span" sx={{ whiteSpace: "nowrap", ...fadeInSx }}>
                      Avg score
                    </Box>
                  </ListingTable.Cell>
                )}
                {shownEvaluators.map((name) => (
                  <ListingTable.Cell key={name} align="right" width={104}>
                    <Tooltip title={name}>
                      <Typography
                        variant="inherit"
                        component="span"
                        noWrap
                        sx={{ display: "block", maxWidth: 104, ...fadeInSx }}
                      >
                        {name}
                      </Typography>
                    </Tooltip>
                  </ListingTable.Cell>
                ))}
                {show("time") && (
                  <ListingTable.Cell align="right" width={88}>
                    <Box component="span" sx={fadeInSx}>
                      Time
                    </Box>
                  </ListingTable.Cell>
                )}
                {show("timeline") && (
                  <ListingTable.Cell width="40%">
                    <Box
                      component="span"
                      sx={{ display: "block", ...fadeInSx }}
                    >
                      <TimelineAxis ticks={ticks} onWidth={setAxisWidth} />
                    </Box>
                  </ListingTable.Cell>
                )}
              </ListingTable.Row>
            </ListingTable.Head>
            <ListingTable.Body>
              {rows.map(({ span, depth, hasChildren, context }, index) => {
                const failed = isErrorSpan(span);
                const open =
                  filtering ||
                  (expanded.has(span.spanId) &&
                    leaving?.parent !== span.spanId);
                const isLeaving = !!leaving?.ids.has(span.spanId);
                // Motion and the context dimming go on each cell's content, not the row.
                const motion = {
                  opacity: context ? 0.6 : 1,
                  ...(isLeaving ? leaveSx : enterSx),
                };
                return (
                  <ListingTable.Row
                    key={span.spanId}
                    hover
                    clickable
                    selected={span.spanId === selectedSpanId}
                    aria-selected={span.spanId === selectedSpanId}
                    tabIndex={0}
                    onClick={() => onSelect(span)}
                    onKeyDown={(e: KeyboardEvent<HTMLTableRowElement>) => {
                      // Keys on the expand button inside the row are its own.
                      if (e.target !== e.currentTarget) return;
                      if (e.key === "Enter" || e.key === " ") {
                        e.preventDefault();
                        onSelect(span);
                      }
                    }}
                  >
                    <ListingTable.Cell
                      sx={{ position: "relative", pl: `${CELL_PAD_PX}px` }}
                    >
                      {hasChildren && (
                        <SpanCard
                          depth={depth}
                          restPx={restPx}
                          stacked={!open}
                          motion={motion}
                        />
                      )}
                      <TreeGuides
                        depth={depth}
                        guide={guides[index]}
                        noToggle={!hasChildren || filtering}
                        card={hasChildren}
                        motion={motion}
                      />
                      <Stack
                        direction="row"
                        spacing={1}
                        alignItems="center"
                        sx={{
                          // Above the guide lines, which sit behind the row's content.
                          position: "relative",
                          pl: `${depth * INDENT_PX}px`,
                          minWidth: 0,
                          ...motion,
                        }}
                      >
                        {hasChildren && !filtering ? (
                          <IconButton
                            size="small"
                            sx={{ width: TOGGLE_PX, height: TOGGLE_PX, flexShrink: 0 }}
                            aria-label={`${open ? "Collapse" : "Expand"} ${span.name}`}
                            aria-expanded={open}
                            onClick={(e) => {
                              e.stopPropagation();
                              toggle(span.spanId);
                            }}
                          >
                            <Box
                              component="span"
                              sx={{
                                display: "inline-flex",
                                transform: open ? "rotate(90deg)" : "none",
                                transition: "transform 0.15s",
                                "@media (prefers-reduced-motion: reduce)": {
                                  transition: "none",
                                },
                              }}
                            >
                              <ChevronRight size={16} />
                            </Box>
                          </IconButton>
                        ) : (
                          <Box sx={{ width: TOGGLE_PX, flexShrink: 0 }} />
                        )}
                        <SpanKindBadge kind={span.ampAttributes?.kind} iconOnly />
                        {/* Zero width with grow: a long name takes the room left and ends in
                            "…" instead of widening the table past its card; the failure
                            mark stays right after the name. The minimum keeps names
                            readable when score columns take the room. */}
                        <Stack
                          direction="row"
                          spacing={0.75}
                          alignItems="center"
                          sx={{ flex: "1 1 auto", width: 0, minWidth: NAME_MIN_PX }}
                        >
                          <Tooltip title={span.name}>
                            <Typography variant="body2" noWrap sx={{ minWidth: 0 }}>
                              {span.name}
                            </Typography>
                          </Tooltip>
                          {failed && (
                            <Tooltip
                              title={span.ampAttributes?.status?.message || "This span failed"}
                            >
                              <Box
                                component="span"
                                sx={{ display: "inline-flex", flexShrink: 0, color: "error.main" }}
                              >
                                <XCircle size={16} aria-label="Failed" />
                              </Box>
                            </Tooltip>
                          )}
                          {span.source === "gateway" && (
                            <Chip label="Gateway" size="small" variant="outlined" sx={{ flexShrink: 0 }} />
                          )}
                        </Stack>
                        {hasChildren && !open && hidden.get(span.spanId) && (
                          <HiddenSpans summary={hidden.get(span.spanId)!} />
                        )}
                        {tree.orphanRoots.has(span.spanId) && (
                          <Tooltip title="Unable to determine the parent span">
                            <Box
                              component="span"
                              sx={{
                                color: "warning.main",
                                display: "inline-flex",
                              }}
                            >
                              <Info
                                size={16}
                                aria-label="Parent span missing"
                              />
                            </Box>
                          </Tooltip>
                        )}
                      </Stack>
                    </ListingTable.Cell>
                    {show("tokens") && (
                      <ListingTable.Cell align="right">
                        {/* Positioned, so it paints over a collapsed row's card. */}
                        <Box
                          component="span"
                          sx={{ display: "inline-block", position: "relative", ...motion }}
                        >
                          {/* A root always shows its subtree's total, the trace list's
                              total for the trace's root; any other parent only while
                              collapsed. */}
                          {hasChildren && (!open || depth === 0) ? (
                            <SpanTokens usage={hidden.get(span.spanId)?.tokens} summed />
                          ) : (
                            <SpanTokens usage={span.tokenUsage} summed={false} />
                          )}
                        </Box>
                      </ListingTable.Cell>
                    )}
                    {showAverage && (
                      <ListingTable.Cell align="right">
                        <Box
                          component="span"
                          sx={{ display: "inline-block", position: "relative", ...motion }}
                        >
                          {(() => {
                            const summary = spanScores?.bySpan.get(span.spanId);
                            return (
                              <SpanScore
                                value={
                                  summary?.average !== undefined
                                    ? { score: summary.average }
                                    : undefined
                                }
                                title={
                                  summary && summary.scoredCount > 1
                                    ? `Average of ${summary.scoredCount} evaluators`
                                    : undefined
                                }
                              />
                            );
                          })()}
                        </Box>
                      </ListingTable.Cell>
                    )}
                    {shownEvaluators.map((name) => (
                      <ListingTable.Cell key={name} align="right">
                        <Box
                          component="span"
                          sx={{ display: "inline-block", position: "relative", ...motion }}
                        >
                          <SpanScore
                            value={spanScores?.bySpan.get(span.spanId)?.evaluators.get(name)}
                          />
                        </Box>
                      </ListingTable.Cell>
                    ))}
                    {show("time") && (
                      <ListingTable.Cell align="right">
                        <Typography
                          variant="body2"
                          component="span"
                          color="text.secondary"
                          sx={{
                            display: "inline-block",
                            position: "relative",
                            fontVariantNumeric: "tabular-nums",
                            whiteSpace: "nowrap",
                            ...motion,
                          }}
                        >
                          {formatSpanDuration(span.durationInNanos)}
                        </Typography>
                      </ListingTable.Cell>
                    )}
                    {show("timeline") && (
                      <ListingTable.Cell>
                        <Box sx={{ position: "relative", ...motion }}>
                          <TimelineBar
                            span={span}
                            failed={failed}
                            win={win}
                            ticks={ticks}
                          />
                        </Box>
                      </ListingTable.Cell>
                    )}
                  </ListingTable.Row>
                );
              })}
            </ListingTable.Body>
          </ListingTable>
          {rows.length === 0 && (
            <Typography
              variant="body2"
              color="text.secondary"
              sx={{ py: 4, textAlign: "center", ...fadeInSx }}
            >
              No spans match the search or filter.
            </Typography>
          )}
        </ListingTable.Container>
      </Box>

      <Collapse
        in={errorSpans.length > 0 && filter.status !== "error"}
        timeout={prefersReducedMotion() ? 0 : "auto"}
        unmountOnExit
      >
        {/* Collapse builds its children even while closed. */}
        {errorSpans.length > 0 && (
          <Box sx={{ px: 2, pb: 2, pt: 1.5 }}>
            <Alert
              severity="error"
              action={
                <Button
                  color="inherit"
                  size="small"
                  onClick={() => setFilter({ ...filter, status: "error" })}
                >
                  Show errors
                </Button>
              }
            >
              {errorSpans.length === 1
                ? `1 span failed: ${errorSpans[0].name}`
                : `${errorSpans.length} spans failed, first: ${errorSpans[0].name}`}
              {errorSpans[0].ampAttributes?.status?.message
                ? ` (${errorSpans[0].ampAttributes.status.message})`
                : ""}
            </Alert>
          </Box>
        )}
      </Collapse>
    </Card>
  );
}
