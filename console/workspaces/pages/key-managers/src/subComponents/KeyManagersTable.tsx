/**
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

import { useEffect, useMemo, useState, type ReactNode } from "react";
import {
  Avatar,
  Box,
  Button,
  Chip,
  CircularProgress,
  ListingTable,
  Stack,
  TablePagination,
  Tooltip,
  Typography,
} from "@wso2/oxygen-ui";
import { KeyRound, Search, Trash } from "@wso2/oxygen-ui-icons-react";
import { generatePath, useNavigate, useParams } from "react-router-dom";
import {
  extractServerErrorMessage,
  useGetSettings,
  useListKeyManagers,
} from "@agent-management-platform/api-client";
import {
  formatRelativeTime,
  isListEmpty,
  ResourceListShell,
} from "@agent-management-platform/shared-component";
import { useKeyManagerFeatures } from "@agent-management-platform/feature-management";
import { FadeIn } from "@agent-management-platform/views";
import { absoluteRouteMap, KEY_MANAGER_TYPE_PROVISION } from "@agent-management-platform/types";
import { typeLabel } from "../form/keyManagerForm";
import { useConfirmDeleteKeyManager } from "../hooks/useConfirmDeleteKeyManager";

const viewPath = absoluteRouteMap.children.org.children.keyManagers.children.view.path;

interface KeyManagersTableProps {
  /** The create button for the empty state; the page header has it otherwise. */
  addAction?: ReactNode;
}

export function KeyManagersTable({ addAction }: KeyManagersTableProps) {
  const { orgId = "" } = useParams<{ orgId: string }>();
  const navigate = useNavigate();
  const { canDelete } = useKeyManagerFeatures();
  const confirmDelete = useConfirmDeleteKeyManager(orgId);
  const [search, setSearch] = useState("");
  const [page, setPage] = useState(0);
  const [rowsPerPage, setRowsPerPage] = useState(5);
  const [hoveredName, setHoveredName] = useState<string | null>(null);

  const { data, isLoading, error } = useListKeyManagers({ orgName: orgId });
  // Only labels the Type column; without it the column shows the type itself.
  const types = useGetSettings({ orgName: orgId }, { silent: true }).data?.keyManagerConfiguration;

  const keyManagers = useMemo(() => data?.list ?? [], [data]);
  const filtered = useMemo(() => {
    const q = search.trim().toLowerCase();
    if (!q) return keyManagers;
    return keyManagers.filter((km) =>
      [km.displayName, km.name, km.issuer, km.tokenEndpoint, typeLabel(km.type, types)]
        .join(" ")
        .toLowerCase()
        .includes(q),
    );
  }, [keyManagers, search, types]);

  useEffect(() => {
    if (page !== 0 && page * rowsPerPage >= filtered.length) setPage(0);
  }, [filtered.length, page, rowsPerPage]);

  const paginated = filtered.slice(page * rowsPerPage, page * rowsPerPage + rowsPerPage);

  return (
    <ResourceListShell
      resourceName="key-managers"
      searchValue={search}
      onSearchChange={setSearch}
      searchPlaceholder="Search key managers"
      searchDisabled={isLoading}
      error={
        error
          ? new Error(
              `Failed to load key managers. ${
                extractServerErrorMessage(error) ?? "Please try again."
              }`,
            )
          : undefined
      }
      isLoading={isLoading}
      loadingPlaceholder={
        <Box sx={{ display: "flex", justifyContent: "center", alignItems: "center", py: 8 }}>
          <CircularProgress aria-label="Loading key managers" />
        </Box>
      }
      isEmpty={isListEmpty({ isLoading, count: keyManagers.length, isFiltered: !!search.trim() })}
      isSearchEmpty={filtered.length === 0}
      emptyState={{
        illustration: <KeyRound size={64} />,
        title: "No key managers yet",
        description:
          "A key manager is the server that issues OAuth2 tokens to your applications. " +
          "Add one to create OAuth2 clients on it.",
        action: addAction,
      }}
      searchEmptyState={{
        illustration: <Search size={64} />,
        title: "No key managers match your search",
        description: "Try a different keyword or clear the search filter.",
      }}
    >
      <ListingTable variant="card">
        <ListingTable.Head>
          <ListingTable.Row>
            <ListingTable.Cell width="300px">Name</ListingTable.Cell>
            <ListingTable.Cell width="200px">Type</ListingTable.Cell>
            <ListingTable.Cell width="160px" align="right">
              Last Updated
            </ListingTable.Cell>
          </ListingTable.Row>
        </ListingTable.Head>
        <ListingTable.Body>
          {paginated.map((km) => (
            <ListingTable.Row
              key={km.name}
              variant="card"
              hover
              clickable
              onClick={() => navigate(generatePath(viewPath, { orgId, keyManagerId: km.name }))}
              onMouseEnter={() => setHoveredName(km.name)}
              onMouseLeave={() => setHoveredName(null)}
              onFocus={() => setHoveredName(km.name)}
              onBlur={() => setHoveredName(null)}
            >
              <ListingTable.Cell>
                <Stack direction="row" alignItems="center" spacing={2}>
                  <Avatar variant="light" sx={{ height: 36, width: 36, flexShrink: 0 }}>
                    <KeyRound size={18} />
                  </Avatar>
                  <Stack sx={{ minWidth: 0 }}>
                    <Typography variant="body2" fontWeight={500} noWrap>
                      {km.displayName}
                    </Typography>
                    <Typography variant="caption" color="text.secondary" noWrap>
                      {km.name}
                    </Typography>
                  </Stack>
                </Stack>
              </ListingTable.Cell>
              {/* The identity server product, or identity server managed when clients are
                  created there. */}
              <ListingTable.Cell>
                <Tooltip
                  title={
                    km.type !== KEY_MANAGER_TYPE_PROVISION
                      ? "The platform creates OAuth2 clients here for you."
                      : "OAuth2 clients are created in the identity server and imported here."
                  }
                >
                  <Chip label={typeLabel(km.type, types)} size="small" variant="outlined" />
                </Tooltip>
              </ListingTable.Cell>
              <ListingTable.Cell align="right" onClick={(e) => e.stopPropagation()}>
                <Stack
                  direction="row"
                  alignItems="center"
                  justifyContent="flex-end"
                  sx={{ minHeight: 32 }}
                >
                  {hoveredName === km.name && canDelete ? (
                    <FadeIn>
                      <Button
                        variant="outlined"
                        color="error"
                        size="small"
                        startIcon={<Trash size={14} />}
                        aria-label={`Delete ${km.displayName}`}
                        onClick={() => confirmDelete(km)}
                      >
                        Delete
                      </Button>
                    </FadeIn>
                  ) : (
                    <Typography variant="caption" color="text.secondary">
                      {formatRelativeTime(km.updatedAt)}
                    </Typography>
                  )}
                </Stack>
              </ListingTable.Cell>
            </ListingTable.Row>
          ))}
        </ListingTable.Body>
      </ListingTable>
      {filtered.length > 5 && (
        <TablePagination
          component="div"
          count={filtered.length}
          page={page}
          rowsPerPage={rowsPerPage}
          onPageChange={(_e, newPage) => setPage(newPage)}
          onRowsPerPageChange={(e) => {
            setRowsPerPage(parseInt(e.target.value, 10));
            setPage(0);
          }}
          rowsPerPageOptions={[5, 10, 25]}
        />
      )}
    </ResourceListShell>
  );
}
