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
import {
  Box,
  Checkbox,
  IconButton,
  ListingTable,
  Stack,
  TablePagination,
  Tooltip,
  Typography,
} from "@wso2/oxygen-ui";
import { Trash2 } from "@wso2/oxygen-ui-icons-react";
import { EntityAvatar } from "@agent-management-platform/views";
import {
  formatRelativeTime,
  useConfirmationDialog,
} from "@agent-management-platform/shared-component";
import { useDeleteUnmanagedAgent } from "@agent-management-platform/api-client";
import { ProviderLogo } from "@agent-management-platform/shadow-agent-discovery";
import type {
  AgentRegistryEntry,
  AgentRegistryManagement,
} from "@agent-management-platform/types";
import { isDeployedByAgentManager, lastDeployedAt, NOT_APPLICABLE } from "../agentRegistryFilters";
import { agentTypeText, type ServerPaging, shadowSourceText, useOpenAgent } from "./agentRow";
import { UnknownOwnerLabel } from "./UnknownOwnerLabel";
import { deleteAgentConfirmation } from "../../UnmanagedAgent/deleteConfirmation";

export const ROWS_PER_PAGE_OPTIONS = [10, 25, 50];

const NO_SELECTION: readonly string[] = [];

/** The finding ID an unmanaged agent is deleted and selected by. */
function findingIdOf(agent: AgentRegistryEntry): string | undefined {
  return agent.management === "unmanaged" ? agent.discovery?.findingId : undefined;
}

/** Avatar, name and one line under it. */
function AgentCell({ agent, detail }: { agent: AgentRegistryEntry; detail?: string }) {
  return (
    <Stack direction="row" alignItems="center" spacing={2} sx={{ minWidth: 0 }}>
      <EntityAvatar
        name={agent.displayName}
        color="primary.main"
        shape="circular"
        size={32}
        sx={{ flexShrink: 0 }}
      />
      <Box sx={{ minWidth: 0 }}>
        <Typography variant="body1" noWrap title={agent.displayName} sx={{ maxWidth: 260 }}>
          {agent.displayName}
        </Typography>
        {detail && (
          <Typography
            variant="caption"
            color="text.secondary"
            noWrap
            component="div"
            title={detail}
            sx={{ maxWidth: 260 }}
          >
            {detail}
          </Typography>
        )}
      </Box>
    </Stack>
  );
}

function TimeText({ value, empty }: { value: string | null | undefined; empty: string }) {
  return (
    <Typography variant="body2" color="text.secondary" noWrap>
      {value ? formatRelativeTime(value) : empty}
    </Typography>
  );
}

/** Managed agents: name, project, owner (the creator), and when it was last deployed (N/A for
 * external agents, which Agent Manager never deploys). */
function ManagedRows({ orgId, agents }: { orgId: string; agents: AgentRegistryEntry[] }) {
  const openAgent = useOpenAgent(orgId);
  return (
    <ListingTable variant="card">
      <ListingTable.Head>
        <ListingTable.Row>
          <ListingTable.Cell>Agent</ListingTable.Cell>
          <ListingTable.Cell>Project</ListingTable.Cell>
          <ListingTable.Cell>Created By</ListingTable.Cell>
          <ListingTable.Cell align="right">Last deployed</ListingTable.Cell>
        </ListingTable.Row>
      </ListingTable.Head>
      <ListingTable.Body>
        {agents.map((agent) => (
          <ListingTable.Row
            key={`${agent.projectName}/${agent.name}`}
            variant="card"
            hover
            clickable
            onClick={() => openAgent(agent)}
          >
            <ListingTable.Cell>
              <AgentCell agent={agent} detail={agentTypeText(agent)} />
            </ListingTable.Cell>
            <ListingTable.Cell>
              <Typography variant="body2" noWrap>
                {agent.projectDisplayName}
              </Typography>
            </ListingTable.Cell>
            <ListingTable.Cell>
              <Typography variant="body2" noWrap>
                {agent.createdBy ? agent.createdBy.displayName : <UnknownOwnerLabel />}
              </Typography>
            </ListingTable.Cell>
            <ListingTable.Cell align="right">
              {/* External agents are never deployed by Agent Manager. */}
              <TimeText
                value={lastDeployedAt(agent)}
                empty={isDeployedByAgentManager(agent) ? "Never" : NOT_APPLICABLE}
              />
            </ListingTable.Cell>
          </ListingTable.Row>
        ))}
      </ListingTable.Body>
    </ListingTable>
  );
}

interface UnmanagedRowsProps {
  orgId: string;
  agents: AgentRegistryEntry[];
  /** Adds a checkbox and a delete button to each row. */
  canDelete: boolean;
  selected: readonly string[];
  onSelectedChange: (ids: string[]) => void;
  /** A selection delete is running: the selection and the row deletes are locked. */
  busy: boolean;
}

/** The widest the Connector text gets before it is cut short (the full text is its title). */
const CONNECTOR_MAX_WIDTH = 240;

/**
 * Unmanaged (shadow) agents: the agent (its scope under it), its source (the platform it
 * was found on), the connectors that found it (Connector) and when a scan last saw it.
 * A manager can also select rows, for Delete in the toolbar, or delete one row.
 */
function UnmanagedRows({
  orgId,
  agents,
  canDelete,
  selected,
  onSelectedChange,
  busy,
}: UnmanagedRowsProps) {
  const openAgent = useOpenAgent(orgId);
  const { addConfirmation } = useConfirmationDialog();
  // An agent another admin already deleted counts as deleted: the list refreshes, no error.
  const remove = useDeleteUnmanagedAgent(orgId);
  const rowIds = agents.flatMap((agent) => findingIdOf(agent) ?? []);
  const selectedCount = rowIds.filter((id) => selected.includes(id)).length;
  const allSelected = rowIds.length > 0 && selectedCount === rowIds.length;

  const toggle = (id: string) =>
    onSelectedChange(
      selected.includes(id) ? selected.filter((s) => s !== id) : [...selected, id],
    );
  const confirmDelete = (agent: AgentRegistryEntry, findingId: string) =>
    addConfirmation(deleteAgentConfirmation(agent.displayName, () => remove.mutate(findingId)));

  return (
    <ListingTable variant="card">
      <ListingTable.Head>
        <ListingTable.Row>
          {canDelete && (
            <ListingTable.Cell padding="checkbox">
              <Checkbox
                size="small"
                checked={allSelected}
                indeterminate={selectedCount > 0 && !allSelected}
                disabled={busy || rowIds.length === 0}
                onChange={() => onSelectedChange(allSelected ? [] : rowIds)}
                slotProps={{ input: { "aria-label": "Select all agents on this page" } }}
              />
            </ListingTable.Cell>
          )}
          <ListingTable.Cell>Agent</ListingTable.Cell>
          <ListingTable.Cell>Source</ListingTable.Cell>
          <ListingTable.Cell>Connector</ListingTable.Cell>
          <ListingTable.Cell align="right">Last scanned</ListingTable.Cell>
          {canDelete && <ListingTable.Cell align="right" aria-label="Actions" />}
        </ListingTable.Row>
      </ListingTable.Head>
      <ListingTable.Body>
        {agents.map((agent) => {
          const discovery = agent.discovery;
          const detail = discovery
            ? discovery.scope
            : undefined;
          const findingId = findingIdOf(agent);
          return (
            <ListingTable.Row
              key={discovery?.findingId ?? agent.name}
              variant="card"
              hover
              clickable
              onClick={() => openAgent(agent)}
            >
              {canDelete && (
                // Selecting a row must not open it.
                <ListingTable.Cell padding="checkbox" onClick={(e) => e.stopPropagation()}>
                  {findingId && (
                    <Checkbox
                      size="small"
                      checked={selected.includes(findingId)}
                      disabled={busy}
                      onChange={() => toggle(findingId)}
                      slotProps={{ input: { "aria-label": `Select ${agent.displayName}` } }}
                    />
                  )}
                </ListingTable.Cell>
              )}
              <ListingTable.Cell>
                <AgentCell agent={agent} detail={detail} />
              </ListingTable.Cell>
              <ListingTable.Cell>
                {discovery ? (
                  <Stack direction="row" spacing={1} alignItems="center">
                    <ProviderLogo provider={discovery.provider} size={18} />
                    <Typography variant="body2" noWrap>
                      {discovery.providerDisplayName}
                    </Typography>
                  </Stack>
                ) : (
                  <Typography variant="body2">—</Typography>
                )}
              </ListingTable.Cell>
              <ListingTable.Cell>
                <Typography
                  variant="body2"
                  color="text.secondary"
                  noWrap
                  title={discovery ? shadowSourceText(discovery) : undefined}
                  sx={{ maxWidth: CONNECTOR_MAX_WIDTH }}
                >
                  {discovery ? shadowSourceText(discovery) : "—"}
                </Typography>
              </ListingTable.Cell>
              <ListingTable.Cell align="right">
                <TimeText value={discovery?.lastSeenAt} empty="—" />
              </ListingTable.Cell>
              {canDelete && (
                <ListingTable.Cell align="right" onClick={(e) => e.stopPropagation()}>
                  {findingId && (
                    <Tooltip title="Delete agent">
                      <span>
                        <IconButton
                          size="small"
                          color="error"
                          aria-label={`Delete ${agent.displayName}`}
                          disabled={busy || remove.isPending}
                          onClick={() => confirmDelete(agent, findingId)}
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
  );
}

export interface AgentRegistryTableProps {
  orgId: string;
  management: AgentRegistryManagement;
  agents: AgentRegistryEntry[];
  /** Unmanaged rows get a checkbox and a delete button (Shadow Agent Discovery managers). */
  canDelete?: boolean;
  /** The selected unmanaged agents' finding IDs; only rows on the shown page stay in it. */
  selected?: readonly string[];
  onSelectedChange?: (ids: string[]) => void;
  /** A selection delete is running: checkboxes and row deletes are disabled. */
  busy?: boolean;
  /** Set when the server pages the list: `agents` is then the page shown. */
  paging?: ServerPaging;
}

/** The registry's agents, one row each, with the columns of the chosen management. */
export function AgentRegistryTable({
  orgId,
  management,
  agents,
  canDelete = false,
  selected = NO_SELECTION,
  onSelectedChange,
  busy = false,
  paging,
}: AgentRegistryTableProps) {
  const [ownPage, setOwnPage] = useState(0);
  const [ownRowsPerPage, setOwnRowsPerPage] = useState(ROWS_PER_PAGE_OPTIONS[0]);

  // A new filter can leave the current page past the end, so go back to the first page.
  useEffect(() => {
    setOwnPage(0);
  }, [agents]);

  const page = paging ? paging.page : ownPage;
  const rowsPerPage = paging ? paging.rowsPerPage : ownRowsPerPage;
  const count = paging ? paging.total : agents.length;
  const setPage = (next: number) =>
    paging ? paging.onChange(next, rowsPerPage) : setOwnPage(next);
  const setRowsPerPage = (next: number) => {
    if (paging) {
      paging.onChange(0, next);
    } else {
      setOwnRowsPerPage(next);
      setOwnPage(0);
    }
  };

  // A server-paged list is given only the page shown.
  const pageOfAgents = useMemo(
    () => (paging ? agents : agents.slice(page * rowsPerPage, (page + 1) * rowsPerPage)),
    [paging, agents, page, rowsPerPage],
  );

  // Delete acts only on rows the user can see: a selected agent that a filter, a refresh or
  // another page hides drops out of the selection.
  useEffect(() => {
    if (!onSelectedChange || selected.length === 0) return;
    const shown = new Set(pageOfAgents.flatMap((agent) => findingIdOf(agent) ?? []));
    if (selected.some((id) => !shown.has(id))) {
      onSelectedChange(selected.filter((id) => shown.has(id)));
    }
  }, [pageOfAgents, selected, onSelectedChange]);

  return (
    // Scrolls inside its own box on narrow screens, so the page never scrolls sideways.
    <Box sx={{ overflowX: "auto" }}>
      <Box sx={{ minWidth: 720 }}>
        {management === "managed" ? (
          <ManagedRows orgId={orgId} agents={pageOfAgents} />
        ) : (
          <UnmanagedRows
            orgId={orgId}
            agents={pageOfAgents}
            canDelete={canDelete}
            selected={selected}
            onSelectedChange={onSelectedChange ?? (() => undefined)}
            busy={busy}
          />
        )}
      </Box>
      {count > ROWS_PER_PAGE_OPTIONS[0] && (
        <TablePagination
          rowsPerPageOptions={ROWS_PER_PAGE_OPTIONS}
          component="div"
          count={count}
          rowsPerPage={rowsPerPage}
          page={page}
          onPageChange={(_, newPage) => setPage(newPage)}
          onRowsPerPageChange={(e) => {
            setRowsPerPage(parseInt(e.target.value, 10));
          }}
        />
      )}
    </Box>
  );
}
