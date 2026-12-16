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

import { Button, MenuItem, SearchBar, Select, Stack } from "@wso2/oxygen-ui";
import {
  type CatalogFilterOptions,
  type CatalogFilters,
  type FilterOption,
  isFiltered,
  NO_FILTERS,
} from "../catalogFilters";

/** A dropdown filter; its first choice clears it. */
function FilterSelect({
  label,
  allLabel,
  value,
  options,
  onChange,
}: {
  label: string;
  allLabel: string;
  value: string;
  options: FilterOption[];
  onChange: (value: string) => void;
}) {
  return (
    <Select
      size="small"
      displayEmpty
      value={value}
      onChange={(e) => onChange(e.target.value as string)}
      inputProps={{ "aria-label": label }}
      sx={{ minWidth: 160, maxWidth: 240 }}
    >
      <MenuItem value="">{allLabel}</MenuItem>
      {options.map((o) => (
        <MenuItem key={o.value} value={o.value}>
          {o.label}
        </MenuItem>
      ))}
    </Select>
  );
}

export interface CatalogFilterBarProps {
  filters: CatalogFilters;
  options: CatalogFilterOptions;
  onChange: (filters: CatalogFilters) => void;
}

/** The search on the left and the filters on the right, in one row that wraps when narrow. */
export function CatalogFilterBar({ filters, options, onChange }: CatalogFilterBarProps) {
  return (
    <Stack
      direction="row"
      spacing={1.5}
      useFlexGap
      flexWrap="wrap"
      alignItems="center"
      justifyContent="space-between"
    >
      <SearchBar
        placeholder="Search the catalog"
        size="small"
        width="standard"
        value={filters.search}
        onChange={(e: React.ChangeEvent<HTMLInputElement>) =>
          onChange({ ...filters, search: e.target.value })
        }
      />
      <Stack direction="row" spacing={1.5} useFlexGap flexWrap="wrap" alignItems="center">
        <FilterSelect
          label="Project"
          allLabel="All projects"
          value={filters.project}
          options={options.projects}
          onChange={(project) => onChange({ ...filters, project })}
        />
        <FilterSelect
          label="Created by"
          allLabel="Anyone"
          value={filters.createdBy}
          options={options.creators}
          onChange={(createdBy) => onChange({ ...filters, createdBy })}
        />
        {options.labels.length > 0 && (
          <FilterSelect
            label="Label"
            allLabel="Any label"
            value={filters.label}
            options={options.labels}
            onChange={(label) => onChange({ ...filters, label })}
          />
        )}
        {isFiltered(filters) && (
          <Button variant="text" size="small" onClick={() => onChange(NO_FILTERS)}>
            Clear
          </Button>
        )}
      </Stack>
    </Stack>
  );
}
