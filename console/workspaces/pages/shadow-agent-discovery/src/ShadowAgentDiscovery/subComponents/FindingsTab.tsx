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

import { useDeferredValue, useMemo, useState } from "react";
import {
  Box,
  Button,
  Chip,
  IconButton,
  ListingTable,
  MenuItem,
  SearchBar,
  Stack,
  TablePagination,
  Tooltip,
  Typography,
} from "@wso2/oxygen-ui";
import { ScanSearch, Trash2 } from "@wso2/oxygen-ui-icons-react";
import { useLocation, useNavigate } from "react-router-dom";
import { returnToState, TextInput } from "@agent-management-platform/views";
import {
  useDeleteShadowFinding,
  useDeleteShadowFindings,
  useShadowFindings,
  useShadowSummary,
} from "@agent-management-platform/api-client";
import {
  formatRelativeTime,
  isListEmpty,
  ResourceListShell,
  useConfirmationDialog,
} from "@agent-management-platform/shared-component";
import type { ShadowFindingListQuery, ShadowFindingSummary } from "@agent-management-platform/types";
import { ProviderLogo } from "../providerLogos";
import {
  AGENT_PLATFORMS,
  AiReviewChip,
  kindLabel,
  OnboardingChip,
  providerLabel,
  SOURCE_HOSTS,
  unmanagedAgentPath,
} from "../shadowUi";

/** The rows per page of the agents; the server returns at most 100. */
const ROWS_PER_PAGE_OPTIONS = [10, 25, 50, 100];

interface FindingsTabProps {
  orgName: string | undefined;
  /** Only the agents this scan found. Without it, only the agents still listed. */
  scanId?: string;
  /** The platform filter, when the parent keeps it (e.g. in the URL). */
  provider?: string;
  onProviderChange?: (provider: string) => void;
  /** Replaces the empty state's text (e.g. a scan from before agents were recorded per scan). */
  emptyText?: { title: string; description: string };
  /** Shown in the empty state when there is nothing to scan yet. */
  emptyAction?: React.ReactNode;
  /** Shows the delete actions: one per agent, and Delete all (not for a scan's agents). */
  canManage?: boolean;
}

/** What makes two rows look alike: same platform, type, name and scope. */
function lookalikeKey(f: ShadowFindingSummary): string {
  return [f.provider, f.kind, f.displayName, f.scope].join("\u0000");
}

/** The connections that list an agent: one name, or "A, B" for an agent found twice. */
function sourceLabel(f: ShadowFindingSummary): string {
  const names = (f.foundBy ?? []).map((s) => s.connectionName);
  return names.length > 0 ? names.join(", ") : f.connectionName;
}

/**
 * The unmanaged agents: every agent the platforms list, once however many
 * connections found it, most recently seen first. With scanId, the agents one
 * scan found, including those no longer listed and those deleted since: a
 * deleted agent keeps only its name and source, and cannot be opened.
 */
export function FindingsTab({
  orgName,
  scanId,
  provider: controlledProvider,
  onProviderChange,
  emptyText,
  emptyAction,
  canManage = false,
}: FindingsTabProps) {
  const navigate = useNavigate();
  const location = useLocation();
  const [search, setSearch] = useState("");
  const [ownProvider, setOwnProvider] = useState("");
  // The agents still to onboard by default; a scan's agents are all shown.
  const [onboarded, setOnboarded] = useState<"" | "true" | "false">(scanId ? "" : "false");
  const [page, setPage] = useState(0);
  const [rowsPerPage, setRowsPerPage] = useState(ROWS_PER_PAGE_OPTIONS[2]);
  const provider = controlledProvider ?? ownProvider;
  const deferredSearch = useDeferredValue(search.trim());
  const query = useMemo<ShadowFindingListQuery>(
    () => ({
      scanId,
      search: deferredSearch,
      provider,
      onboarded: onboarded || undefined,
      limit: rowsPerPage,
      offset: page * rowsPerPage,
    }),
    [scanId, deferredSearch, provider, onboarded, page, rowsPerPage],
  );
  const { data, isLoading, error } = useShadowFindings(orgName, query);
  const findings = useMemo(() => data?.findings ?? [], [data]);
  const total = data?.total ?? 0;
  // A page emptied by a delete goes back to the last page.
  const lastPage = Math.max(0, Math.ceil(total / rowsPerPage) - 1);
  if (data && page > lastPage) setPage(lastPage);
  // An emptied page shows while the page before it loads: it is not an empty list.
  const loading = isLoading || (findings.length === 0 && total > 0);
  // "Not onboarded" is the default view, not a filter the user chose: with
  // no agents at all the page says to add a platform. When every agent is
  // onboarded (the summary still counts them), it says so instead.
  const summary = useShadowSummary(scanId ? undefined : orgName);
  const onlyNotOnboarded = !scanId && onboarded === "false" && !deferredSearch && !provider;
  const anyAgent = (summary.data?.totalFindings ?? 0) > 0;
  const isFiltered =
    !!(deferredSearch || provider || onboarded) && !(onlyNotOnboarded && !anyAgent);
  // Distinct agents can share a name (a platform allows it): their rows also
  // show the platform ID, so they do not read as duplicates.
  const lookalikes = useMemo(() => {
    const seen = new Map<string, number>();
    for (const f of findings) seen.set(lookalikeKey(f), (seen.get(lookalikeKey(f)) ?? 0) + 1);
    return new Set([...seen].filter(([, n]) => n > 1).map(([k]) => k));
  }, [findings]);
  const canDelete = canManage && !scanId;
  const remove = useDeleteShadowFinding(orgName);
  const removeAll = useDeleteShadowFindings(orgName);
  const { addConfirmation } = useConfirmationDialog();

  const handleDelete = (f: ShadowFindingSummary) =>
    addConfirmation({
      title: `Delete ${f.displayName}?`,
      description:
        `The agent and its evidence are deleted from Agent Manager, for every connector that found it (${sourceLabel(f)}). ` +
        "The scans that found it keep only its name and source. Nothing changes on the platform or repository, " +
        "so a later scan or inventory file lists it again as a new agent if it is still there.",
      confirmButtonText: "Delete",
      confirmButtonColor: "error",
      onConfirm: () => remove.mutate(f.id),
    });
  const handleDeleteAll = () =>
    addConfirmation({
      title: "Delete all unmanaged agents?",
      description:
        "Every agent and its evidence is deleted from Agent Manager, for every connector, whatever the filters show, " +
        "including the agents their platforms no longer list. " +
        "Connectors and scan history are kept, and the scans that found an agent keep only its name and source. " +
        "Nothing changes on the platforms or repositories, so a later scan or inventory file lists an agent again " +
        "as a new agent if it is still there. " +
        "This can't be undone.",
      confirmButtonText: "Delete all",
      confirmButtonColor: "error",
      onConfirm: () => {
        setPage(0);
        removeAll.mutate();
      },
    });

  const setProvider = (v: string) => {
    if (onProviderChange) onProviderChange(v);
    else setOwnProvider(v);
    setPage(0);
  };
  const setFilter = (set: (v: string) => void) => (v: string) => {
    set(v);
    setPage(0);
  };

  const toolbar = (
    <Stack direction={{ xs: "column", md: "row" }} spacing={1.5} alignItems={{ md: "center" }}>
      <Box sx={{ width: { xs: "100%", md: 400 } }}>
        <SearchBar
          placeholder="Search by name, platform ID or scope"
          size="small"
          value={search}
          onChange={(e: React.ChangeEvent<HTMLInputElement>) =>
            setFilter(setSearch)(e.target.value)
          }
          fullWidth
        />
      </Box>
      <Box sx={{ flex: 1 }} />
      <Box sx={{ minWidth: 170 }}>
        <TextInput
          select
          aria-label="Management"
          value={onboarded}
          onChange={(e) => {
            setOnboarded(e.target.value as "" | "true" | "false");
            setPage(0);
          }}
          size="small"
          slotProps={{
            select: { displayEmpty: true, inputProps: { "aria-label": "Management" } },
          }}
        >
          <MenuItem value="">All agents</MenuItem>
          <MenuItem value="false">Unmanaged</MenuItem>
          <MenuItem value="true">Managed</MenuItem>
        </TextInput>
      </Box>
      <Box sx={{ minWidth: 220 }}>
        <TextInput
          select
          aria-label="Source"
          value={provider}
          onChange={(e) => setProvider(e.target.value)}
          size="small"
          slotProps={{ select: { displayEmpty: true, inputProps: { "aria-label": "Source" } } }}
        >
          <MenuItem value="">All sources</MenuItem>
          {[...AGENT_PLATFORMS, ...SOURCE_HOSTS].map((p) => (
            <MenuItem key={p} value={p}>
              {providerLabel(p)}
            </MenuItem>
          ))}
        </TextInput>
      </Box>
      {canDelete && (
        <Button
          variant="outlined"
          color="error"
          startIcon={<Trash2 size={16} />}
          disabled={(total === 0 && !isFiltered) || removeAll.isPending}
          onClick={handleDeleteAll}
        >
          Delete all
        </Button>
      )}
    </Stack>
  );

  return (
    <ResourceListShell
      resourceName="shadow-agent-unmanaged-agents"
      disablePaper
      searchValue={search}
      onSearchChange={setFilter(setSearch)}
      toolbar={toolbar}
      error={
        error ? new Error("Couldn't load the agents. Reload the page to try again.") : undefined
      }
      isLoading={loading}
      isEmpty={isListEmpty({ isLoading: loading, count: total, isFiltered })}
      isSearchEmpty={!loading && isFiltered && total === 0}
      emptyState={{
        illustration: <ScanSearch size={64} />,
        title:
          emptyText?.title ?? (scanId ? "This scan found no agents" : "No unmanaged agents yet"),
        description: emptyText
          ? emptyText.description
          : scanId
            ? "No connector of this scan listed an agent. Open the scan details to see each call."
            : "Add a source and run a scan. The agents your connectors find show up here, once each.",
        action: emptyAction,
      }}
      searchEmptyState={{
        illustration: <ScanSearch size={64} />,
        title: onlyNotOnboarded ? "Every agent is managed" : "No agents match your filters",
        description: onlyNotOnboarded
          ? "No unmanaged agent is left. Choose All agents to see the managed ones."
          : "Try other search keywords or clear the filters.",
      }}
    >
      <ListingTable>
        <ListingTable.Head>
          <ListingTable.Row>
            <ListingTable.Cell>Agent</ListingTable.Cell>
            <ListingTable.Cell>Source</ListingTable.Cell>
            <ListingTable.Cell>Connector</ListingTable.Cell>
            <ListingTable.Cell>Last seen</ListingTable.Cell>
            <ListingTable.Cell>Status</ListingTable.Cell>
            {canDelete && <ListingTable.Cell align="right" aria-label="Delete" />}
          </ListingTable.Row>
        </ListingTable.Head>
        <ListingTable.Body>
          {findings.map((f) => {
            const deleted = !!f.deletedAt;
            return (
              <ListingTable.Row
                key={f.id}
                hover={!deleted}
                sx={deleted ? undefined : { cursor: "pointer" }}
                onClick={
                  deleted
                    ? undefined
                    : () =>
                        navigate(unmanagedAgentPath(orgName ?? "", f.id), {
                          state: returnToState(location),
                        })
                }
              >
                <ListingTable.Cell sx={{ maxWidth: 360 }}>
                  {/* A long name (a code agent named with its file path) is cut to one line,
                      with the full name on hover, so it never runs into the next column. */}
                  <Stack direction="row" spacing={1} alignItems="center" sx={{ minWidth: 0 }}>
                    <Typography variant="body2" fontWeight={500} noWrap title={f.displayName}>
                      {f.displayName}
                    </Typography>
                    <Box sx={{ flexShrink: 0, display: "flex" }}>
                      <AiReviewChip reviewedBy={f.reviewedBy} />
                    </Box>
                  </Stack>
                  {/* Only the type: scope, IDs and the rest are on the agent's page. Two agents
                      that look alike also show their platform ID, so they do not read as one. */}
                  <Typography variant="caption" color="text.secondary" component="p" noWrap>
                    {kindLabel(f.kind, f.provider)}
                    {lookalikes.has(lookalikeKey(f)) ? ` · ${f.externalId}` : ""}
                  </Typography>
                </ListingTable.Cell>
                <ListingTable.Cell>
                  <Stack direction="row" spacing={1} alignItems="center">
                    <ProviderLogo provider={f.provider} size={18} />
                    <Typography variant="body2" noWrap>
                      {providerLabel(f.provider)}
                    </Typography>
                  </Stack>
                </ListingTable.Cell>
                <ListingTable.Cell sx={{ maxWidth: 240 }}>
                  <Typography variant="body2" color="text.secondary" noWrap title={sourceLabel(f)}>
                    {sourceLabel(f)}
                  </Typography>
                </ListingTable.Cell>
                <ListingTable.Cell>
                  <Typography variant="body2" color="text.secondary" noWrap>
                    {formatRelativeTime(f.lastSeenAt)}
                  </Typography>
                  {!f.present && !deleted && (
                    <Chip
                      size="small"
                      variant="outlined"
                      color="warning"
                      label="No longer listed"
                      sx={{ mt: 0.5 }}
                    />
                  )}
                </ListingTable.Cell>
                <ListingTable.Cell>
                  {deleted ? (
                    <Chip size="small" variant="outlined" label="Deleted" />
                  ) : (
                    <OnboardingChip onboarded={f.onboarded} />
                  )}
                </ListingTable.Cell>
                {canDelete && (
                  <ListingTable.Cell align="right" onClick={(e) => e.stopPropagation()}>
                    {!deleted && (
                      <Tooltip title="Delete agent">
                        <span>
                          <IconButton
                            size="small"
                            color="error"
                            aria-label={`Delete ${f.displayName}`}
                            disabled={remove.isPending}
                            onClick={() => handleDelete(f)}
                          >
                            <Trash2 size={16} />
                          </IconButton>
                        </span>
                      </Tooltip>
                    )}
                  </ListingTable.Cell>
                )}
              </ListingTable.Row>
            );
          })}
        </ListingTable.Body>
      </ListingTable>
      {total > ROWS_PER_PAGE_OPTIONS[0] && (
        <TablePagination
          rowsPerPageOptions={ROWS_PER_PAGE_OPTIONS}
          component="div"
          count={total}
          rowsPerPage={rowsPerPage}
          page={Math.min(page, lastPage)}
          onPageChange={(_, newPage) => setPage(newPage)}
          onRowsPerPageChange={(e) => {
            setRowsPerPage(parseInt(e.target.value, 10));
            setPage(0);
          }}
        />
      )}
    </ResourceListShell>
  );
}

export default FindingsTab;
