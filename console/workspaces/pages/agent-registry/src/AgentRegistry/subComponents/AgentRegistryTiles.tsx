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
import { Box, ListingCard, Stack, TablePagination, Typography } from "@wso2/oxygen-ui";
import { Bot } from "@wso2/oxygen-ui-icons-react";
import { formatRelativeTime } from "@agent-management-platform/shared-component";
import type { AgentRegistryEntry } from "@agent-management-platform/types";
import { isDeployedByAgentManager, lastDeployedAt, NOT_APPLICABLE } from "../agentRegistryFilters";
import { agentTypeText, type ServerPaging, shadowSourceText, useOpenAgent } from "./agentRow";
import { UnknownOwnerLabel } from "./UnknownOwnerLabel";

// Multiples of the columns at each breakpoint, so a full page has no ragged last row.
export const TILES_PER_PAGE_OPTIONS = [12, 24, 48];

// Same columns as the Projects page.
const GRID_TEMPLATE = {
  xs: "repeat(1, minmax(0, 1fr))",
  md: "repeat(2, minmax(0, 1fr))",
  lg: "repeat(3, minmax(0, 1fr))",
  xl: "repeat(4, minmax(0, 1fr))",
};

/** Two short lines under the title; ListingCard clips its description to two lines. */
function TileLines({ first, second }: { first: React.ReactNode; second: string }) {
  return (
    <Stack spacing={0.5} component="span" sx={{ display: "flex" }}>
      <Typography variant="body2" color="text.secondary" component="span" noWrap>
        {first}
      </Typography>
      <Typography variant="caption" color="text.secondary" component="span" noWrap>
        {second}
      </Typography>
    </Stack>
  );
}

/** A managed agent: project and owner, its type, and when it was last deployed. */
function ManagedTile({ orgId, agent }: { orgId: string; agent: AgentRegistryEntry }) {
  const openAgent = useOpenAgent(orgId);
  const deployedAt = lastDeployedAt(agent);
  return (
    <ListingCard
      title={agent.displayName}
      description={
        <TileLines
          first={
            <>
              {agent.projectDisplayName} ·{" "}
              {agent.createdBy ? agent.createdBy.displayName : <UnknownOwnerLabel />}
            </>
          }
          second={agentTypeText(agent)}
        />
      }
      icon={<Bot size={20} />}
      updatedLabel="Last deployed"
      // External agents are never deployed by Agent Manager.
      updatedTime={
        deployedAt
          ? formatRelativeTime(deployedAt)
          : isDeployedByAgentManager(agent)
            ? "never"
            : NOT_APPLICABLE
      }
      updatedDateTime={deployedAt ?? undefined}
      onClick={() => openAgent(agent)}
    />
  );
}

/** An unmanaged (shadow) agent: its platform and source, its scope, when last seen. */
function UnmanagedTile({ orgId, agent }: { orgId: string; agent: AgentRegistryEntry }) {
  const openAgent = useOpenAgent(orgId);
  const discovery = agent.discovery;
  return (
    <ListingCard
      title={agent.displayName}
      description={
        discovery ? (
          <TileLines
            first={`${discovery.providerDisplayName} · ${shadowSourceText(discovery)}`}
            second={discovery.scope}
          />
        ) : undefined
      }
      icon={<Bot size={20} />}
      updatedLabel="Last scanned"
      updatedTime={discovery ? formatRelativeTime(discovery.lastSeenAt) : "—"}
      updatedDateTime={discovery?.lastSeenAt}
      onClick={() => openAgent(agent)}
    />
  );
}

export interface AgentRegistryTilesProps {
  orgId: string;
  agents: AgentRegistryEntry[];
  /** Set when the server pages the list: `agents` is then the page shown. */
  paging?: ServerPaging;
}

/** The registry's agents as a grid of tiles. A managed agent's tile opens its overview. */
export function AgentRegistryTiles({ orgId, agents, paging }: AgentRegistryTilesProps) {
  const [ownPage, setOwnPage] = useState(0);
  const [ownTilesPerPage, setOwnTilesPerPage] = useState(TILES_PER_PAGE_OPTIONS[0]);

  // A new filter can leave the current page past the end, so go back to the first page.
  useEffect(() => {
    setOwnPage(0);
  }, [agents]);

  const page = paging ? paging.page : ownPage;
  const tilesPerPage = paging ? paging.rowsPerPage : ownTilesPerPage;
  const count = paging ? paging.total : agents.length;
  const setPage = (next: number) =>
    paging ? paging.onChange(next, tilesPerPage) : setOwnPage(next);
  const setTilesPerPage = (next: number) => {
    if (paging) {
      paging.onChange(0, next);
    } else {
      setOwnTilesPerPage(next);
      setOwnPage(0);
    }
  };

  // A server-paged list is given only the page shown.
  const pageOfAgents = useMemo(
    () => (paging ? agents : agents.slice(page * tilesPerPage, (page + 1) * tilesPerPage)),
    [paging, agents, page, tilesPerPage],
  );

  return (
    <Box>
      <Box sx={{ display: "grid", gridTemplateColumns: GRID_TEMPLATE, gap: 2 }}>
        {pageOfAgents.map((agent) =>
          agent.management === "managed" ? (
            <ManagedTile key={`${agent.projectName}/${agent.name}`} orgId={orgId} agent={agent} />
          ) : (
            <UnmanagedTile
              key={agent.discovery?.findingId ?? agent.name}
              orgId={orgId}
              agent={agent}
            />
          ),
        )}
      </Box>
      {count > TILES_PER_PAGE_OPTIONS[0] && (
        <TablePagination
          rowsPerPageOptions={TILES_PER_PAGE_OPTIONS}
          labelRowsPerPage="Tiles per page:"
          component="div"
          count={count}
          rowsPerPage={tilesPerPage}
          page={page}
          onPageChange={(_, newPage) => setPage(newPage)}
          onRowsPerPageChange={(e) => {
            setTilesPerPage(parseInt(e.target.value, 10));
          }}
        />
      )}
    </Box>
  );
}
