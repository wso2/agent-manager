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

import { useId, useState } from "react";
import { Box, Button, ButtonGroup, SearchBar, Stack, Typography } from "@wso2/oxygen-ui";
import { ListFilter, X as RemoveIcon } from "@wso2/oxygen-ui-icons-react";
import {
  type ListFilterField,
  type ListFilterValues,
  ListFiltersPanel,
} from "./ListFiltersPanel";

/** An applied filter, shown as a chip under the search. */
interface FilterChip {
  key: string;
  name: string;
  value: string;
}

/** The applied filters, in the panel's order. */
function filterChips(fields: ListFilterField[], values: ListFilterValues): FilterChip[] {
  return fields
    .filter((field) => values[field.key])
    .map((field) => ({
      key: field.key,
      name: field.name,
      // A value no item has any more (from an old link) still shows, as its raw value.
      value: field.options.find((o) => o.value === values[field.key])?.label ?? values[field.key],
    }));
}

/** Every field cleared. */
const noValues = (fields: ListFilterField[]): ListFilterValues =>
  Object.fromEntries(fields.map((field) => [field.key, ""]));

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

export interface ListFilterBarProps {
  searchPlaceholder: string;
  search: string;
  onSearchChange: (search: string) => void;
  /** The Filters panel's fields, under panelHeading. */
  fields: ListFilterField[];
  panelHeading?: string;
  /** The applied value of each field. */
  values: ListFilterValues;
  onValuesChange: (values: ListFilterValues) => void;
  /** Clears the search and every filter. */
  onClearAll: () => void;
  /** How many items the filters leave, and how many there are. Leave out while loading. */
  shownCount?: number;
  totalCount?: number;
  /** What the items are, in the count: "Showing 1 of 2 agents". */
  itemsName?: string;
}

/**
 * First row: the search, and Filters on the right. Second row, when anything is filtered:
 * the applied filters as chips, and how many items they leave.
 */
export function ListFilterBar({
  searchPlaceholder,
  search,
  onSearchChange,
  fields,
  panelHeading,
  values,
  onValuesChange,
  onClearAll,
  shownCount,
  totalCount,
  itemsName = "agents",
}: ListFilterBarProps) {
  const panelId = useId();
  const [panelOpen, setPanelOpen] = useState(false);
  const [draft, setDraft] = useState<ListFilterValues>(() => values);
  const [filtersButton, setFiltersButton] = useState<HTMLButtonElement | null>(null);

  const chips = filterChips(fields, values);
  const isAnythingFiltered = chips.length > 0 || search.trim() !== "";

  /** Opens the panel on the applied filters; an open panel keeps its draft. */
  const openPanel = () => {
    if (panelOpen) return;
    setDraft(values);
    setPanelOpen(true);
  };
  const applyDraft = () => {
    onValuesChange(draft);
    setPanelOpen(false);
  };
  const removeChip = (chip: FilterChip) => {
    onValuesChange({ ...values, [chip.key]: "" });
    setDraft((d) => ({ ...d, [chip.key]: "" }));
  };
  /** Clears the draft; Filter applies it. */
  const resetDraft = () => setDraft(noValues(fields));
  const clearAll = () => {
    onClearAll();
    setDraft(noValues(fields));
  };

  return (
    <Stack spacing={1.5}>
      <Stack direction="row" spacing={1} alignItems="center">
        <SearchBar
          placeholder={searchPlaceholder}
          size="small"
          fullWidth
          sx={{ flex: 1, minWidth: 0 }}
          value={search}
          onChange={(e: React.ChangeEvent<HTMLInputElement>) => onSearchChange(e.target.value)}
        />
        <Button
          ref={setFiltersButton}
          variant="outlined"
          color="inherit"
          startIcon={<ListFilter size={16} />}
          aria-expanded={panelOpen}
          aria-controls={panelId}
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
          {shownCount !== undefined && totalCount !== undefined && (
            <Typography variant="body2" color="text.secondary">
              {`Showing ${shownCount} of ${totalCount} ${itemsName}`}
            </Typography>
          )}
        </Stack>
      )}

      {panelOpen && filtersButton && (
        <ListFiltersPanel
          id={panelId}
          anchorEl={filtersButton}
          heading={panelHeading}
          fields={fields}
          draft={draft}
          onDraftChange={setDraft}
          onReset={resetDraft}
          onApply={applyDraft}
          onClose={() => setPanelOpen(false)}
        />
      )}
    </Stack>
  );
}
