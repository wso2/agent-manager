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

import { useState } from "react";
import { Box, Button, ButtonGroup, SearchBar, Stack, Typography } from "@wso2/oxygen-ui";
import { ListFilter, X as RemoveIcon } from "@wso2/oxygen-ui-icons-react";
import {
  type CatalogFilterOptions,
  type CatalogFilters,
  type FilterChip,
  filterChips,
  NO_FILTERS,
  type PanelFilters,
  panelFiltersOf,
} from "../catalogFilters";
import { CatalogFiltersPanel, FILTERS_PANEL_ID } from "./CatalogFiltersPanel";

/** The filter's name and value, which open the panel, and an × that removes it. */
function FilterChipButton({
  chip,
  onOpen,
  onRemove,
}: {
  chip: FilterChip;
  onOpen: () => void;
  onRemove: () => void;
}) {
  return (
    <ButtonGroup
      size="small"
      variant="outlined"
      color="inherit"
      sx={{ maxWidth: 320, "& .MuiButton-root": { borderColor: "divider" } }}
    >
      <Button
        title={`${chip.name}: ${chip.value}`}
        onClick={onOpen}
        sx={{ textTransform: "none", minWidth: 0 }}
      >
        <Box component="span" sx={{ color: "text.secondary", whiteSpace: "nowrap" }}>
          {chip.name}
        </Box>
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
      <Button
        aria-label={`Remove ${chip.name} filter`}
        onClick={onRemove}
        sx={{ minWidth: 0, px: 0.75 }}
      >
        <RemoveIcon size={14} />
      </Button>
    </ButtonGroup>
  );
}

export interface CatalogFilterBarProps {
  filters: CatalogFilters;
  options: CatalogFilterOptions;
  onChange: (filters: CatalogFilters) => void;
  /** How many items the filters leave, and how many there are. */
  shownCount: number;
  totalCount: number;
}

/**
 * First row: the search, and Filters on the right. Second row, when anything is filtered:
 * the applied filters as chips, and how many items they leave.
 */
export function CatalogFilterBar({
  filters,
  options,
  onChange,
  shownCount,
  totalCount,
}: CatalogFilterBarProps) {
  const [panelOpen, setPanelOpen] = useState(false);
  const [draft, setDraft] = useState<PanelFilters>(() => panelFiltersOf(filters));
  const [filtersButton, setFiltersButton] = useState<HTMLButtonElement | null>(null);

  const chips = filterChips(filters, options);
  const isAnythingFiltered = chips.length > 0 || filters.search.trim() !== "";

  /** Opens the panel on the applied filters; an open panel keeps its draft. */
  const openPanel = () => {
    if (panelOpen) return;
    setDraft(panelFiltersOf(filters));
    setPanelOpen(true);
  };
  const applyDraft = () => {
    onChange({ ...filters, ...draft });
    setPanelOpen(false);
  };
  const removeChip = (chip: FilterChip) => {
    onChange({ ...filters, [chip.key]: "" });
    setDraft((d) => ({ ...d, [chip.key]: "" }));
  };
  /** Clears the draft; Filter applies it. */
  const resetDraft = () => setDraft(panelFiltersOf(NO_FILTERS));
  const clearAll = () => {
    onChange(NO_FILTERS);
    setDraft(panelFiltersOf(NO_FILTERS));
  };

  return (
    <Stack spacing={1.5}>
      <Stack direction="row" spacing={1} alignItems="center">
        <SearchBar
          placeholder="Search the catalog"
          size="small"
          fullWidth
          sx={{ flex: 1, minWidth: 0 }}
          value={filters.search}
          onChange={(e: React.ChangeEvent<HTMLInputElement>) =>
            onChange({ ...filters, search: e.target.value })
          }
        />
        <Button
          ref={setFiltersButton}
          variant="outlined"
          color="inherit"
          startIcon={<ListFilter size={16} />}
          aria-expanded={panelOpen}
          aria-controls={FILTERS_PANEL_ID}
          onClick={() => (panelOpen ? setPanelOpen(false) : openPanel())}
          sx={{ textTransform: "none", borderColor: "divider", flexShrink: 0 }}
        >
          {chips.length > 0 ? `Filters (${chips.length})` : "Filters"}
        </Button>
      </Stack>

      {isAnythingFiltered && (
        <Stack direction="row" spacing={1} alignItems="center" flexWrap="wrap" useFlexGap>
          {chips.map((chip) => (
            <FilterChipButton
              key={chip.key}
              chip={chip}
              onOpen={openPanel}
              onRemove={() => removeChip(chip)}
            />
          ))}
          <Button size="small" variant="text" onClick={clearAll}>
            Clear all
          </Button>
          <Box sx={{ flexGrow: 1 }} />
          <Typography variant="body2" color="text.secondary">
            {`Showing ${shownCount} of ${totalCount} agents`}
          </Typography>
        </Stack>
      )}

      {panelOpen && filtersButton && (
        <CatalogFiltersPanel
          anchorEl={filtersButton}
          draft={draft}
          options={options}
          onDraftChange={setDraft}
          onReset={resetDraft}
          onApply={applyDraft}
          onClose={() => setPanelOpen(false)}
        />
      )}
    </Stack>
  );
}
