/**
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs licenses this file to you under the Apache License,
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
import { Button, Skeleton, Stack } from "@wso2/oxygen-ui";
import { Bot, Trash2 } from "@wso2/oxygen-ui-icons-react";
import { PageLayout } from "@agent-management-platform/views";
import {
  useDeleteShadowFindingSelection,
  useListAgentRegistry,
  useListUnmanagedAgents,
  useShadowConnections,
  useShadowProviders,
} from "@agent-management-platform/api-client";
import type { UnmanagedAgentListQuery } from "@agent-management-platform/types";
import {
  ResourceListShell,
  useConfirmationDialog,
} from "@agent-management-platform/shared-component";
import { useShadowAccess } from "@agent-management-platform/shadow-agent-discovery";
import { useParams, useSearchParams } from "react-router-dom";
import {
  ALL,
  type AgentRegistryFilters,
  buildFilterOptions,
  filterManagedAgents,
  filtersFromSearchParams,
  filtersToSearchParams,
  isFiltered,
} from "./agentRegistryFilters";
import type { ServerPaging } from "./subComponents/agentRow";
import { AgentRegistryTable, ROWS_PER_PAGE_OPTIONS } from "./subComponents/AgentRegistryTable";
import { AgentRegistryTiles, TILES_PER_PAGE_OPTIONS } from "./subComponents/AgentRegistryTiles";
import {
  AgentRegistryToolbar,
  type AgentRegistryView,
} from "./subComponents/AgentRegistryToolbar";
import { deleteAgentsConfirmation } from "../UnmanagedAgent/deleteConfirmation";

const VIEW_PARAM = "view";

/** How long the search waits for typing to stop before it asks the server. */
const SEARCH_DEBOUNCE_MS = 300;

/** The Unmanaged tab's count is the unfiltered list's total: one agent is enough to read it. */
const UNMANAGED_COUNT_QUERY: UnmanagedAgentListQuery = { limit: 1, offset: 0 };

/** The rows (table) or tiles a page of each view starts with. */
function firstPageSize(view: AgentRegistryView): number {
  return view === "tiles" ? TILES_PER_PAGE_OPTIONS[0] : ROWS_PER_PAGE_OPTIONS[0];
}

function AgentRegistrySkeleton() {
  return (
    <Stack spacing={2}>
      <Skeleton variant="rounded" width={400} height={40} />
      {Array.from({ length: 6 }).map((_, index) => (
        <Skeleton key={index} variant="rounded" width="100%" height={64} />
      ))}
    </Stack>
  );
}

/**
 * Org-level registry: every agent in the organization, from every project.
 * Filters and the view live in the URL, so a filtered list can be shared as a link.
 */
export function AgentRegistry() {
  const { orgId = "" } = useParams<{ orgId: string }>();
  const [searchParams, setSearchParams] = useSearchParams();

  const filters = useMemo(() => filtersFromSearchParams(searchParams), [searchParams]);
  const view: AgentRegistryView = searchParams.get(VIEW_PARAM) === "tiles" ? "tiles" : "table";
  const showUnmanaged = filters.management === "unmanaged";

  // Unmanaged agents are searched, filtered and paged by the server, so only the page shown
  // is fetched. A new search or filter starts again from the first page.
  // The paging is kept with the view it was set in: the views have different page sizes, so
  // another view (read from the URL) always starts on its own first page.
  const [pagingState, setPaging] = useState(() => ({
    view,
    page: 0,
    rowsPerPage: firstPageSize(view),
  }));
  const paging =
    pagingState.view === view ? pagingState : { view, page: 0, rowsPerPage: firstPageSize(view) };
  const [serverSearch, setServerSearch] = useState(() => filters.search.trim());
  useEffect(() => {
    const term = filters.search.trim();
    if (term === serverSearch) return;
    const timer = setTimeout(() => {
      setServerSearch(term);
      setPaging((current) => ({ ...current, page: 0 }));
    }, SEARCH_DEBOUNCE_MS);
    return () => clearTimeout(timer);
  }, [filters.search, serverSearch]);

  const managed = useListAgentRegistry({ orgName: orgId });
  const unmanaged = useListUnmanagedAgents(
    { orgName: orgId },
    {
      search: serverSearch || undefined,
      provider: filters.foundOn === ALL ? undefined : filters.foundOn,
      connectionId: filters.connection === ALL ? undefined : filters.connection,
      limit: paging.rowsPerPage,
      offset: paging.page * paging.rowsPerPage,
    },
    { enabled: showUnmanaged },
  );
  const unmanagedCount = useListUnmanagedAgents({ orgName: orgId }, UNMANAGED_COUNT_QUERY);
  // The Unmanaged panel's options: the platforms and connectors, not the agents.
  const providers = useShadowProviders(showUnmanaged ? orgId : undefined);
  const connections = useShadowConnections(showUnmanaged ? orgId : undefined);

  // Replace, not push: typing in the search shouldn't fill the back button's history.
  const setFilters = (next: AgentRegistryFilters) => {
    if (next.foundOn !== filters.foundOn || next.connection !== filters.connection) {
      setPaging((current) => ({ ...current, page: 0 }));
    }
    setSearchParams((current) => filtersToSearchParams(next, current), { replace: true });
  };
  const setView = (next: AgentRegistryView) =>
    setSearchParams(
      (current) => {
        const params = new URLSearchParams(current);
        if (next === "table") params.delete(VIEW_PARAM);
        else params.set(VIEW_PARAM, next);
        return params;
      },
      { replace: true },
    );

  // The two lists come from different APIs; each tab waits for and reports only its own.
  const shownList = showUnmanaged ? unmanaged : managed;
  const managedAgents = managed.data?.agents;
  const filterOptions = useMemo(
    () =>
      buildFilterOptions(managedAgents ?? [], {
        providers: providers.data?.providers ?? [],
        connections: connections.data?.connections ?? [],
      }),
    [managedAgents, providers.data?.providers, connections.data?.connections],
  );
  const shownAgents = useMemo(
    () =>
      showUnmanaged
        ? (unmanaged.data?.agents ?? [])
        : filterManagedAgents(managedAgents ?? [], filters),
    [showUnmanaged, unmanaged.data?.agents, managedAgents, filters],
  );
  const unmanagedTotal = unmanaged.data?.total ?? 0;
  // An emptied page shown while the next page loads is not an empty list. A settled empty
  // page is: it shows the empty states, or goes back to the last page below.
  const loadingPage = showUnmanaged && unmanaged.isPlaceholderData && shownAgents.length === 0;
  // A page emptied by a delete goes back to the last page.
  const lastPage = Math.max(0, Math.ceil(unmanagedTotal / paging.rowsPerPage) - 1);
  if (unmanaged.data && !unmanaged.isPlaceholderData && paging.page > lastPage) {
    setPaging({ ...paging, page: lastPage });
  }
  const unmanagedPaging: ServerPaging | undefined = showUnmanaged
    ? {
        total: unmanagedTotal,
        page: paging.page,
        rowsPerPage: paging.rowsPerPage,
        onChange: (page, rowsPerPage) => setPaging({ view, page, rowsPerPage }),
      }
    : undefined;
  // Each tab's count, or null while its list is loading or when it failed to load, so a
  // failed list does not read as "0 agents". Unmanaged: the unfiltered list's total.
  const counts = {
    managed: managedAgents ? managedAgents.length : null,
    unmanaged: unmanagedCount.data ? unmanagedCount.data.total : null,
  };
  // An empty tab with nothing filtered (Unmanaged: an unfiltered total of 0) means that kind
  // of agent does not exist yet; the page is "empty" only when both are, because an empty
  // page hides the tabs.
  const noShadowAgents = showUnmanaged && counts.unmanaged === 0;
  const noManagedAgents = !showUnmanaged && !isFiltered(filters);

  // Shadow Agent Discovery managers can delete unmanaged agents: one row, or the rows they
  // select in the table. Tiles and the Managed tab have no selection, so switching clears it.
  // So does a list with no rows shown (no match, or it failed to load): the table, which
  // drops hidden agents from the selection, is not shown then, and Delete must never act on
  // agents the user cannot see.
  const canDelete = useShadowAccess().canManage;
  const selecting =
    canDelete &&
    view === "table" &&
    showUnmanaged &&
    shownAgents.length > 0 &&
    !shownList.error;
  const [selected, setSelected] = useState<string[]>([]);
  useEffect(() => {
    if (!selecting) setSelected([]);
  }, [selecting]);
  const deleteSelected = useDeleteShadowFindingSelection(orgId);
  const { addConfirmation } = useConfirmationDialog();
  const confirmDeleteSelected = () => {
    const ids = selected;
    addConfirmation(
      deleteAgentsConfirmation(ids.length, () =>
        deleteSelected.mutate(ids, { onSettled: () => setSelected([]) }),
      ),
    );
  };

  return (
    <PageLayout
      title="Agent Registry"
      avatar={null}
    >
      <ResourceListShell
        resourceName="agent-registry"
        searchValue={filters.search}
        onSearchChange={(search) => setFilters({ ...filters, search })}
        toolbar={
          <AgentRegistryToolbar
            filters={filters}
            options={filterOptions}
            onChange={setFilters}
            view={view}
            onViewChange={setView}
            counts={counts}
            shownCount={showUnmanaged ? unmanagedTotal : shownAgents.length}
            selectionAction={
              // Stays while it deletes: the refresh at the end can drop rows from the selection.
              selecting && (selected.length > 0 || deleteSelected.isPending) ? (
                <Button
                  variant="outlined"
                  color="error"
                  startIcon={<Trash2 size={16} />}
                  disabled={deleteSelected.isPending}
                  onClick={confirmDeleteSelected}
                >
                  {deleteSelected.isPending
                    ? `Deleting ${deleteSelected.variables?.length ?? selected.length}…`
                    : `Delete (${selected.length})`}
                </Button>
              ) : undefined
            }
          />
        }
        error={shownList.error}
        isLoading={shownList.isLoading || loadingPage}
        isEmpty={counts.managed === 0 && counts.unmanaged === 0}
        isSearchEmpty={shownAgents.length === 0}
        loadingPlaceholder={<AgentRegistrySkeleton />}
        emptyState={{
          illustration: <Bot size={64} />,
          title: "No agents yet",
          description: "Agents created or registered in any project of this organization appear here.",
        }}
        searchEmptyState={
          noShadowAgents
            ? {
                illustration: <Bot size={64} />,
                title: "No unmanaged agents",
                description:
                  "Shadow Agent Discovery has not found any agents outside Agent Manager.",
              }
            : noManagedAgents
            ? {
                illustration: <Bot size={64} />,
                title: "No managed agents yet",
                description: "Agents created or registered in any project of this organization appear here.",
              }
            : {
                illustration: <Bot size={64} />,
                title: "No agents match",
                description: "No agents match the search and filters. Change or clear the filters.",
              }
        }
      >
        {view === "tiles" ? (
          <AgentRegistryTiles orgId={orgId} agents={shownAgents} paging={unmanagedPaging} />
        ) : (
          <AgentRegistryTable
            orgId={orgId}
            management={filters.management}
            agents={shownAgents}
            canDelete={canDelete}
            selected={selecting ? selected : []}
            onSelectedChange={setSelected}
            busy={deleteSelected.isPending}
            paging={unmanagedPaging}
          />
        )}
      </ResourceListShell>
    </PageLayout>
  );
}

export default AgentRegistry;
