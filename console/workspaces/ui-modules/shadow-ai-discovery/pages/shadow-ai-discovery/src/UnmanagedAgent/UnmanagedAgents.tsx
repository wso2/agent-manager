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
import { Box, Button, CircularProgress, TablePagination } from "@wso2/oxygen-ui";
import { ScanSearch, Search } from "@wso2/oxygen-ui-icons-react";
import { generatePath, Link as RouterLink, useSearchParams } from "react-router-dom";
import { useUnmanagedShadowFindings } from "@agent-management-platform/api-client";
import { ListFilterBar, ResourceListShell } from "@agent-management-platform/shared-component";
import { absoluteRouteMap, type CatalogAgentsTabProps } from "@agent-management-platform/types";
import { UnmanagedAgentCard } from "./UnmanagedAgentCard";
import {
  filterFindings,
  filterOptions,
  filtersFromSearchParams,
  filtersToSearchParams,
  NO_UNMANAGED_FILTERS,
  type UnmanagedFilters,
} from "./unmanagedFilters";

// The same page sizes and grid as the Managed tab, so both tabs look alike.
const CARDS_PER_PAGE_OPTIONS = [12, 24, 48];
const GRID_TEMPLATE = {
  xs: "repeat(1, minmax(0, 1fr))",
  md: "repeat(2, minmax(0, 1fr))",
  lg: "repeat(3, minmax(0, 1fr))",
};

/**
 * The Catalog's Unmanaged tab: the agents Shadow AI Discovery found that are not
 * onboarded, as cards like the Managed tab's, with a search and filters by platform and
 * connector. Each card opens the agent's page.
 */
export function UnmanagedAgents({ orgName }: CatalogAgentsTabProps) {
  const { data, isLoading, error } = useUnmanagedShadowFindings(orgName);
  const [searchParams, setSearchParams] = useSearchParams();
  const filters = useMemo(() => filtersFromSearchParams(searchParams), [searchParams]);
  // Replace, not push: typing in the search shouldn't fill the back button's history.
  const setFilters = (next: UnmanagedFilters) =>
    setSearchParams((current) => filtersToSearchParams(next, current), { replace: true });

  const all = useMemo(() => data ?? [], [data]);
  const listed = useMemo(() => filterFindings(all, NO_UNMANAGED_FILTERS), [all]);
  const options = useMemo(() => filterOptions(listed), [listed]);
  // The Filters panel: where the agents were found, and which connector found them.
  const fields = [
    { key: "foundOn", name: "Found on", allLabel: "All platforms", options: options.platforms },
    {
      key: "connection",
      name: "Connector",
      allLabel: "All connectors",
      options: options.connections,
    },
  ];
  const shown = useMemo(() => filterFindings(all, filters), [all, filters]);

  const [page, setPage] = useState(0);
  const [perPage, setPerPage] = useState(CARDS_PER_PAGE_OPTIONS[0]);
  // A new filter can leave the current page past the end, so go back to the first page.
  useEffect(() => setPage(0), [shown]);
  const pageOfAgents = shown.slice(page * perPage, (page + 1) * perPage);

  const discoveryPath = generatePath(
    absoluteRouteMap.children.org.children.shadowAiDiscovery.path,
    { orgId: orgName },
  );

  return (
    <ResourceListShell
      resourceName="catalog-unmanaged-agents"
      searchValue={filters.search}
      onSearchChange={(search) => setFilters({ ...filters, search })}
      toolbar={
        <ListFilterBar
          searchPlaceholder="Search unmanaged agents"
          search={filters.search}
          onSearchChange={(search) => setFilters({ ...filters, search })}
          fields={fields}
          panelHeading="Discovery"
          values={{ foundOn: filters.foundOn, connection: filters.connection }}
          onValuesChange={(values) => setFilters({ ...filters, ...values })}
          onClearAll={() => setFilters(NO_UNMANAGED_FILTERS)}
          // The count only once the agents are loaded, not "0 of 0" while they load.
          shownCount={isLoading ? undefined : shown.length}
          totalCount={isLoading ? undefined : listed.length}
        />
      }
      contentSpacing={2}
      error={error}
      isLoading={isLoading}
      isEmpty={listed.length === 0}
      isSearchEmpty={shown.length === 0}
      loadingPlaceholder={
        <Box sx={{ display: "flex", justifyContent: "center", alignItems: "center", minHeight: 320 }}>
          <CircularProgress aria-label="Loading agents" />
        </Box>
      }
      emptyState={{
        illustration: <ScanSearch size={64} />,
        title: "No unmanaged agents",
        description:
          "Agents that Shadow AI Discovery finds on your AI platforms, in your code and in " +
          "your own inventory appear here until they are onboarded.",
        action: (
          <Button component={RouterLink} to={discoveryPath} variant="outlined">
            Discover agents
          </Button>
        ),
      }}
      searchEmptyState={{
        illustration: <Search size={64} />,
        title: "No agents match",
        description: "No agents match the search and filters. Change or clear them.",
      }}
    >
      <Box sx={{ display: "grid", gridTemplateColumns: GRID_TEMPLATE, gap: 2 }}>
        {pageOfAgents.map((f) => (
          <UnmanagedAgentCard key={f.id} orgId={orgName} f={f} />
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

export default UnmanagedAgents;
