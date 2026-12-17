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

import { useEffect, useMemo, useState } from "react";
import { Box, CircularProgress, TablePagination } from "@wso2/oxygen-ui";
import { Bot, Search } from "@wso2/oxygen-ui-icons-react";
import { useListAllCatalogItems } from "@agent-management-platform/api-client";
import { ListFilterBar, ResourceListShell } from "@agent-management-platform/shared-component";
import { useSearchParams } from "react-router-dom";
import {
  buildFilterOptions,
  type CatalogFilters,
  filterFields,
  filterItems,
  filtersFromSearchParams,
  filtersToSearchParams,
  NO_FILTERS,
  panelValuesOf,
} from "../catalogFilters";
import { CatalogAgentCard } from "./CatalogAgentCard";

// Multiples of the columns at each breakpoint, so a full page has no ragged last row.
const CARDS_PER_PAGE_OPTIONS = [12, 24, 48];

// At most three columns, as the Catalog's design shows.
const GRID_TEMPLATE = {
  xs: "repeat(1, minmax(0, 1fr))",
  md: "repeat(2, minmax(0, 1fr))",
  lg: "repeat(3, minmax(0, 1fr))",
};

/**
 * The agents of every project in the organization, as cards, with search and filters. The
 * Catalog picks the search placeholder: it says "managed" only beside the Unmanaged tab.
 */
export function ManagedAgents({
  orgId,
  searchPlaceholder,
}: {
  orgId: string;
  searchPlaceholder: string;
}) {
  const { data, isLoading, error } = useListAllCatalogItems({ orgName: orgId });
  const [searchParams, setSearchParams] = useSearchParams();
  const filters = useMemo(() => filtersFromSearchParams(searchParams), [searchParams]);
  // Replace, not push: typing in the search shouldn't fill the back button's history.
  const setFilters = (next: CatalogFilters) =>
    setSearchParams((current) => filtersToSearchParams(next, current), { replace: true });

  const items = useMemo(() => data?.list ?? [], [data?.list]);
  const options = useMemo(() => buildFilterOptions(items), [items]);
  const shown = useMemo(() => filterItems(items, filters), [items, filters]);

  const [page, setPage] = useState(0);
  const [perPage, setPerPage] = useState(CARDS_PER_PAGE_OPTIONS[0]);
  // A new filter can leave the current page past the end, so go back to the first page.
  useEffect(() => setPage(0), [shown]);
  const pageOfItems = shown.slice(page * perPage, (page + 1) * perPage);

  return (
    <ResourceListShell
      resourceName="catalog-agents"
      searchValue={filters.search}
      onSearchChange={(search) => setFilters({ ...filters, search })}
      toolbar={
        <ListFilterBar
          searchPlaceholder={searchPlaceholder}
          search={filters.search}
          onSearchChange={(search) => setFilters({ ...filters, search })}
          fields={filterFields(options)}
          panelHeading="Ownership"
          values={panelValuesOf(filters)}
          onValuesChange={(values) => setFilters({ ...filters, ...values })}
          onClearAll={() => setFilters(NO_FILTERS)}
          shownCount={shown.length}
          totalCount={items.length}
        />
      }
      contentSpacing={2}
      error={error}
      isLoading={isLoading}
      isEmpty={items.length === 0}
      isSearchEmpty={shown.length === 0}
      loadingPlaceholder={
        <Box sx={{ display: "flex", justifyContent: "center", alignItems: "center", minHeight: 320 }}>
          <CircularProgress aria-label="Loading agents" />
        </Box>
      }
      emptyState={{
        illustration: <Bot size={64} />,
        title: "No agents yet",
        description: "Agents created or registered in any project of this organization appear here.",
      }}
      searchEmptyState={{
        illustration: <Search size={64} />,
        title: "No agents match",
        description: "No agents match the search and filters. Change or clear them.",
      }}
    >
      <Box sx={{ display: "grid", gridTemplateColumns: GRID_TEMPLATE, gap: 2 }}>
        {pageOfItems.map((item) => (
          <CatalogAgentCard key={`${item.project.name}/${item.name}`} orgId={orgId} item={item} />
        ))}
      </Box>
      {shown.length > CARDS_PER_PAGE_OPTIONS[0] && (
        <TablePagination
          rowsPerPageOptions={CARDS_PER_PAGE_OPTIONS}
          labelRowsPerPage="Agents per page:"
          component="div"
          count={shown.length}
          rowsPerPage={perPage}
          page={page}
          onPageChange={(_, next) => setPage(next)}
          onRowsPerPageChange={(e) => {
            setPerPage(parseInt(e.target.value, 10));
            setPage(0);
          }}
        />
      )}
    </ResourceListShell>
  );
}
