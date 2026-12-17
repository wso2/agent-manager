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

import React, { useState } from "react";
import type { TraceFilters } from "@agent-management-platform/types";
import { Box, Button, ButtonGroup, Stack } from "@wso2/oxygen-ui";
import { ListFilter, X as RemoveIcon } from "@wso2/oxygen-ui-icons-react";
import {
  EMPTY_DRAFT,
  type TraceFilterChip,
  type TraceFilterDraft,
  appliedFilters,
  draftFrom,
  draftWithout,
  traceFilterChips,
} from "../traceFilters";
import { DEFAULT_TRACE_TIME, type TraceTime, appliedTime } from "../traceTime";
import { TraceIdSearch } from "./TraceIdSearch";
import { TRACE_FILTERS_DRAWER_ID, TraceFiltersDrawer } from "./TraceFiltersDrawer";

export interface TraceFilterBarProps {
  filters: TraceFilters;
  /** The list's time window. */
  time: TraceTime;
  /** Takes the filters and the window together, so one change writes both. */
  onChange: (filters: TraceFilters, time: TraceTime) => void;
  /** Whether the Filters drawer is open. */
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** Opens one trace by ID; the field shows only when this is set. */
  onTraceSearch?: (traceId: string) => void;
  /** List tools after the trace ID field, such as Columns and Export. */
  actions?: React.ReactNode;
  /** The list below the bar. */
  children?: React.ReactNode;
  /** Evaluators the score filter offers; without it there is no score filter. */
  scoreEvaluators?: string[];
}

export interface FilterChipProps {
  chip: Pick<TraceFilterChip, "label" | "name" | "value">;
  onOpen: () => void;
  /** Leaves out the × when unset. */
  onRemove?: () => void;
  /** Shows the chip but takes no clicks, as while it animates away. */
  disabled?: boolean;
}

/** The filter's name and value, which open the drawer, and an × that removes it. */
export const FilterChip: React.FC<FilterChipProps> = ({ chip, onOpen, onRemove, disabled }) => (
  <ButtonGroup
    size="small"
    variant="outlined"
    color="inherit"
    disabled={disabled}
    sx={{ maxWidth: 320 }}
  >
    <Button title={chip.label} onClick={onOpen} sx={{ minWidth: 0 }}>
      <Box component="span" sx={{ color: "text.secondary", whiteSpace: "nowrap" }}>
        {chip.name}
      </Box>{" "}
      <Box
        component="span"
        sx={{
          ml: 0.75,
          fontWeight: 600,
          overflow: "hidden",
          textOverflow: "ellipsis",
          whiteSpace: "nowrap",
        }}
      >
        {chip.value}
      </Box>
    </Button>
    {onRemove && (
      <Button aria-label={`Remove ${chip.label}`} onClick={onRemove} sx={{ minWidth: 0 }}>
        <RemoveIcon size={14} />
      </Button>
    )}
  </ButtonGroup>
);

/** Trace ID search on the left; chips, Filters and the list tools on the right. */
export const TraceFilterBar: React.FC<TraceFilterBarProps> = ({
  filters,
  time,
  onChange,
  open,
  onOpenChange,
  onTraceSearch,
  actions,
  children,
  scoreEvaluators,
}) => {
  const [draft, setDraft] = useState<TraceFilterDraft>(() => draftFrom(filters, time));
  const [filtersButton, setFiltersButton] = useState<HTMLButtonElement | null>(null);
  const chips = traceFilterChips(filters, time);

  /** Opens the drawer on the URL's filters and window; an open drawer keeps its draft. */
  const openDrawer = () => {
    if (open) return;
    setDraft(draftFrom(filters, time));
    onOpenChange(true);
  };
  /** Clears the chip's filters, or resets the window, in the URL and in an open drawer's draft. */
  const remove = (chip: TraceFilterChip) => {
    if (chip.key === "time") {
      onChange(filters, DEFAULT_TRACE_TIME);
      setDraft((d) => ({ ...d, time: DEFAULT_TRACE_TIME }));
      return;
    }
    const keys = [chip.key, ...(chip.alsoClears ?? [])];
    const next = { ...filters };
    for (const key of keys) delete next[key];
    onChange(next, time);
    setDraft((d) => draftWithout(d, keys));
  };
  /** Clears every filter, status included, resets the window, and the draft. */
  const clearAll = () => {
    onChange({}, DEFAULT_TRACE_TIME);
    setDraft(EMPTY_DRAFT);
  };
  /** Closes the drawer and puts focus back on Filters, which opened it. */
  const close = () => {
    onOpenChange(false);
    filtersButton?.focus();
  };
  /** Applies the draft in one change and closes the drawer. */
  const apply = () => {
    onChange(appliedFilters(draft), appliedTime(draft.time));
    close();
  };

  return (
    <>
      {/* Trace ID search holds the left corner. Filters and the list tools hold the right,
          and the chips sit just left of Filters, wrapping leftwards onto more lines when
          they don't fit, so neither end moves. On narrower screens the row wraps, with the
          chips on a line of their own below. */}
      <Stack
        direction="row"
        spacing={1}
        useFlexGap
        alignItems="flex-start"
        sx={{ mb: 2, minWidth: 0, flexWrap: { xs: "wrap", lg: "nowrap" } }}
      >
        {onTraceSearch && (
          <Box sx={{ flexShrink: 0, maxWidth: "100%" }}>
            <TraceIdSearch onSearch={onTraceSearch} />
          </Box>
        )}
        <Stack
          direction="row"
          spacing={1}
          useFlexGap
          flexWrap="wrap"
          alignItems="center"
          sx={{
            flex: { xs: "1 1 100%", lg: 1 },
            order: { xs: 1, lg: 0 },
            justifyContent: { xs: "flex-start", lg: "flex-end" },
            minWidth: 0,
            minHeight: { xs: 0, lg: 40 },
            "&:empty": { display: { xs: "none", lg: "flex" } },
          }}
        >
          {chips.filter((c) => !c.fixed).length >= 2 && (
            <Button size="small" variant="text" onClick={clearAll}>
              Clear all
            </Button>
          )}
          {chips.map((chip) => (
            <FilterChip
              key={chip.key}
              chip={chip}
              onOpen={openDrawer}
              onRemove={chip.fixed ? undefined : () => remove(chip)}
            />
          ))}
        </Stack>
        <Stack
          direction="row"
          spacing={1}
          useFlexGap
          alignItems="center"
          sx={{ flexShrink: 0, minHeight: 40, ml: "auto" }}
        >
          <Button
            ref={setFiltersButton}
            size="small"
            variant="outlined"
            color="inherit"
            startIcon={<ListFilter size={16} />}
            aria-expanded={open}
            aria-controls={TRACE_FILTERS_DRAWER_ID}
            onClick={() => (open ? onOpenChange(false) : openDrawer())}
          >
            Filters
          </Button>
          {actions}
        </Stack>
      </Stack>
      {children}
      {open && filtersButton && (
        <TraceFiltersDrawer
          anchorEl={filtersButton}
          draft={draft}
          appliedTime={time}
          onDraftChange={setDraft}
          onApply={apply}
          onClose={close}
          scoreEvaluators={scoreEvaluators}
        />
      )}
    </>
  );
};
