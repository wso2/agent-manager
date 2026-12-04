/**
 * Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
 *
 * WSO2 LLC. licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied. See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

import React, { useEffect, useRef, useState } from "react";
import type { TraceFilters } from "@agent-management-platform/types";
import {
  Box,
  Button,
  ButtonGroup,
  Paper,
  Popper,
  Stack,
  ToggleButton,
  ToggleButtonGroup,
} from "@wso2/oxygen-ui";
import { ListFilter, X as RemoveIcon } from "@wso2/oxygen-ui-icons-react";
import { filterToggleGroupSx } from "@agent-management-platform/views";
import {
  EMPTY_DRAFT,
  type TraceFilterChip,
  type TraceFilterDraft,
  appliedFilters,
  draftFrom,
  draftWithout,
  traceFilterChips,
} from "../traceFilters";
import { TraceIdSearch } from "./TraceIdSearch";
import { TRACE_FILTERS_DRAWER_ID, TraceFiltersDrawer } from "./TraceFiltersDrawer";

export interface TraceFilterBarProps {
  filters: TraceFilters;
  onChange: (filters: TraceFilters) => void;
  /** Whether the Filters drawer is open. */
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** Opens one trace by ID; the field shows only when this is set. */
  onTraceSearch?: (traceId: string) => void;
  /** The list below the bar. */
  children?: React.ReactNode;
}

interface StatusToggleProps {
  value?: TraceFilters["status"];
  onChange: (value?: TraceFilters["status"]) => void;
}

/** All, Errors or Success; applies straight away. */
const StatusToggle: React.FC<StatusToggleProps> = ({ value, onChange }) => (
  <ToggleButtonGroup
    exclusive
    size="small"
    value={value ?? "all"}
    aria-label="Status"
    onChange={(_, next: string | null) => {
      if (next !== null) onChange(next === "error" || next === "ok" ? next : undefined);
    }}
    sx={filterToggleGroupSx}
  >
    <ToggleButton value="all">All</ToggleButton>
    <ToggleButton value="error">Errors</ToggleButton>
    <ToggleButton value="ok">Success</ToggleButton>
  </ToggleButtonGroup>
);

interface FilterChipProps {
  chip: TraceFilterChip;
  onOpen: () => void;
  onRemove: () => void;
}

/** The filter's name and value, which open the drawer, and an × that removes it. */
const FilterChip: React.FC<FilterChipProps> = ({ chip, onOpen, onRemove }) => (
  <ButtonGroup
    size="small"
    variant="outlined"
    color="inherit"
    sx={{
      maxWidth: 240,
      // Compact, so a few filters don't take over the toolbar line.
      "& .MuiButton-root": {
        borderColor: "divider",
        minHeight: 0,
        py: 0.25,
        fontSize: "0.75rem",
        lineHeight: 1.5,
      },
    }}
  >
    <Button title={chip.label} onClick={onOpen} sx={{ textTransform: "none", minWidth: 0 }}>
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
    <Button aria-label={`Remove ${chip.label}`} onClick={onRemove} sx={{ minWidth: 0, px: 0.5 }}>
      <RemoveIcon size={12} />
    </Button>
  </ButtonGroup>
);

/** Chips shown inline; the rest sit behind "+N more". */
const VISIBLE_CHIP_COUNT = 2;
const MORE_CHIPS_ID = "trace-filter-more-chips";
/** Grace period for the pointer to cross from the button onto the list. */
const HOVER_CLOSE_DELAY_MS = 150;

interface MoreChipsProps {
  chips: TraceFilterChip[];
  onOpen: () => void;
  onRemove: (chip: TraceFilterChip) => void;
  /** Called after the last listed chip is removed, so focus can move to the toolbar. */
  onEmptied: () => void;
}

/**
 * "+N more", listing the chips that don't fit. Hover opens the list for a quick look;
 * a click, Enter or Space opens it with focus on the first chip, so keyboard users reach
 * every chip's open and remove actions. Escape, a click outside, or tabbing out closes it.
 * The list renders in place (no portal), so Tab from the last chip moves on to the status
 * toggle rather than off the end of the page.
 */
const MoreChips: React.FC<MoreChipsProps> = ({ chips, onOpen, onRemove, onEmptied }) => {
  const [button, setButton] = useState<HTMLButtonElement | null>(null);
  const [open, setOpen] = useState(false);
  const paperRef = useRef<HTMLDivElement | null>(null);
  const closeTimer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const focusFirstOnOpen = useRef(false);
  useEffect(() => () => clearTimeout(closeTimer.current), []);

  const hasFocusInside = () => !!paperRef.current?.contains(document.activeElement);
  const focusFirstChip = () => paperRef.current?.querySelector<HTMLElement>("button")?.focus();

  const show = () => {
    clearTimeout(closeTimer.current);
    setOpen(true);
  };
  /** Closes a hover preview once the pointer leaves; a list holding focus stays open. */
  const hideSoon = () => {
    clearTimeout(closeTimer.current);
    closeTimer.current = setTimeout(() => {
      if (!hasFocusInside()) setOpen(false);
    }, HOVER_CLOSE_DELAY_MS);
  };
  const close = (returnFocus: boolean) => {
    clearTimeout(closeTimer.current);
    setOpen(false);
    if (returnFocus) button?.focus();
  };

  // Escape or a click outside closes the list while it is open. Escape takes focus back to
  // the button only from inside the list; a hover preview leaves focus where it was.
  useEffect(() => {
    if (!open) return undefined;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") close(hasFocusInside());
    };
    const onPointerDown = (e: MouseEvent) => {
      const target = e.target as Node;
      if (!button?.contains(target) && !paperRef.current?.contains(target)) close(false);
    };
    document.addEventListener("keydown", onKeyDown);
    document.addEventListener("mousedown", onPointerDown);
    return () => {
      document.removeEventListener("keydown", onKeyDown);
      document.removeEventListener("mousedown", onPointerDown);
    };
    // close reads only the button, which the effect already depends on.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, button]);

  /**
   * Focus leaving both the button and the list closes it; moving between them does not.
   * Focus lost to nothing (a removed chip) is not leaving.
   */
  const handleBlur = (e: React.FocusEvent) => {
    const next = e.relatedTarget as Node | null;
    if (!next || button?.contains(next) || paperRef.current?.contains(next)) return;
    close(false);
  };

  /** Removes a chip and keeps focus in the list, or hands it back once the list empties. */
  const removeChip = (chip: TraceFilterChip) => {
    const wasLast = chips.length === 1;
    onRemove(chip);
    if (wasLast) {
      onEmptied();
    } else {
      // After the re-render drops the removed chip.
      setTimeout(focusFirstChip);
    }
  };

  /** Focuses the first chip once the list mounts, when a click or key opened it. */
  const setPaper = (node: HTMLDivElement | null) => {
    paperRef.current = node;
    if (node && focusFirstOnOpen.current) {
      focusFirstOnOpen.current = false;
      focusFirstChip();
    }
  };

  return (
    <>
      <Button
        ref={setButton}
        size="small"
        variant="text"
        color="inherit"
        aria-expanded={open}
        aria-controls={open ? MORE_CHIPS_ID : undefined}
        onMouseEnter={show}
        onMouseLeave={hideSoon}
        onBlur={handleBlur}
        onClick={() => {
          if (open) {
            focusFirstChip();
            return;
          }
          focusFirstOnOpen.current = true;
          show();
        }}
        sx={{ textTransform: "none", minWidth: 0, color: "text.secondary" }}
      >
        +{chips.length} more
      </Button>
      <Popper
        open={open && !!button}
        anchorEl={button}
        placement="bottom-start"
        disablePortal
        sx={{ zIndex: "tooltip" }}
      >
        <Paper
          ref={setPaper}
          id={MORE_CHIPS_ID}
          role="group"
          aria-label="More filters"
          variant="outlined"
          onMouseEnter={show}
          onMouseLeave={hideSoon}
          onBlur={handleBlur}
          sx={{ mt: 0.5, p: 1, maxWidth: 280, boxShadow: 3 }}
        >
          <Stack spacing={0.75} alignItems="flex-start">
            {chips.map((chip) => (
              <FilterChip
                key={chip.key}
                chip={chip}
                onOpen={() => {
                  close(false);
                  onOpen();
                }}
                onRemove={() => removeChip(chip)}
              />
            ))}
          </Stack>
        </Paper>
      </Popper>
    </>
  );
};

/** Trace ID search, Filters and chips on the left; the status toggle fixed on the right. */
export const TraceFilterBar: React.FC<TraceFilterBarProps> = ({
  filters,
  onChange,
  open,
  onOpenChange,
  onTraceSearch,
  children,
}) => {
  const [draft, setDraft] = useState<TraceFilterDraft>(() => draftFrom(filters));
  const [filtersButton, setFiltersButton] = useState<HTMLButtonElement | null>(null);
  // Status has the toggle, so it gets no chip.
  const chips = traceFilterChips(filters).filter((c) => c.key !== "status");
  const visibleChips = chips.slice(0, VISIBLE_CHIP_COUNT);
  const hiddenChips = chips.slice(VISIBLE_CHIP_COUNT);

  /** Opens the drawer on the URL's filters; an open drawer keeps its draft. */
  const openDrawer = () => {
    if (open) return;
    setDraft(draftFrom(filters));
    onOpenChange(true);
  };
  /** Clears the chip's filters, in the URL and in an open drawer's draft. */
  const remove = (chip: TraceFilterChip) => {
    const keys = [chip.key, ...(chip.alsoClears ?? [])];
    const next = { ...filters };
    for (const key of keys) delete next[key];
    onChange(next);
    setDraft((d) => draftWithout(d, keys));
  };
  /** Clears every filter, status included, and the draft. */
  const clearAll = () => {
    onChange({});
    setDraft(EMPTY_DRAFT);
  };
  /** Applies the draft in one change and closes the drawer. */
  const apply = () => {
    onChange(appliedFilters(draft, filters.status));
    onOpenChange(false);
  };

  return (
    <>
      {/* Search, Filters and the chips on the left, wrapping within their own area; the
          status toggle stays fixed on the right. Items centre on each line, so the
          compact chips sit level with the taller search field. */}
      <Stack direction="row" spacing={2} alignItems="flex-start" mb={2}>
        <Stack
          direction="row"
          useFlexGap
          flexWrap="wrap"
          gap={1}
          alignItems="center"
          sx={{ flex: 1, minWidth: 0 }}
        >
          {onTraceSearch && <TraceIdSearch onSearch={onTraceSearch} />}
          <Button
            ref={setFiltersButton}
            variant="outlined"
            color="inherit"
            startIcon={<ListFilter size={16} />}
            aria-expanded={open}
            aria-controls={TRACE_FILTERS_DRAWER_ID}
            onClick={() => (open ? onOpenChange(false) : openDrawer())}
            sx={{ textTransform: "none", borderColor: "divider" }}
          >
            Advanced filters
          </Button>
          {visibleChips.map((chip) => (
            <FilterChip
              key={chip.key}
              chip={chip}
              onOpen={openDrawer}
              onRemove={() => remove(chip)}
            />
          ))}
          {hiddenChips.length > 0 && (
            <MoreChips
              chips={hiddenChips}
              onOpen={openDrawer}
              onRemove={remove}
              onEmptied={() => filtersButton?.focus()}
            />
          )}
          {chips.length + (filters.status ? 1 : 0) >= 2 && (
            <Button size="small" variant="text" onClick={clearAll}>
              Clear all
            </Button>
          )}
        </Stack>
        <Box sx={{ flexShrink: 0 }}>
          <StatusToggle
            value={filters.status}
            onChange={(status) => onChange({ ...filters, status })}
          />
        </Box>
      </Stack>
      {children}
      {open && filtersButton && (
        <TraceFiltersDrawer
          anchorEl={filtersButton}
          draft={draft}
          onDraftChange={setDraft}
          onApply={apply}
          onClose={() => onOpenChange(false)}
        />
      )}
    </>
  );
};
