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

import { useMemo, useState } from "react";
import {
  Box,
  Button,
  IconButton,
  ListingTable,
  SearchBar,
  Stack,
  Tooltip,
  Typography,
} from "@wso2/oxygen-ui";
import { Plus, Store, Trash2 } from "@wso2/oxygen-ui-icons-react";
import { generatePath, useNavigate, useParams } from "react-router-dom";
import {
  formatRelativeTime,
  isListEmpty,
  ResourceListShell,
  useConfirmationDialog,
} from "@agent-management-platform/shared-component";
import { useDeleteAPIPortal, useListAPIPortals } from "@agent-management-platform/api-client";
import { useResourceAccess } from "@agent-management-platform/feature-management";
import { absoluteRouteMap, type APIPortal } from "@agent-management-platform/types";
import { PageLayout } from "@agent-management-platform/views";

/** The organization's API portals: where MCP servers can be published. */
export function APIPortalsList() {
  const { orgId } = useParams<{ orgId: string }>();
  const navigate = useNavigate();
  const { canWrite } = useResourceAccess("api_portal");
  const { data, isLoading, error } = useListAPIPortals({ orgName: orgId });
  const { mutate: remove } = useDeleteAPIPortal();
  const { addConfirmation } = useConfirmationDialog();
  const [search, setSearch] = useState("");

  const portals = useMemo(() => data?.portals ?? [], [data]);
  const filtered = useMemo(() => {
    const q = search.trim().toLowerCase();
    if (!q) return portals;
    return portals.filter(
      (p) =>
        p.name.toLowerCase().includes(q) ||
        p.handle.toLowerCase().includes(q) ||
        p.url.toLowerCase().includes(q),
    );
  }, [portals, search]);

  const portalNode = absoluteRouteMap.children.org.children.apiPortals;
  const openCreate = () => navigate(generatePath(portalNode.children.create.path, { orgId }));
  const openPortal = (p: APIPortal) =>
    navigate(generatePath(portalNode.children.view.path, { orgId, portalHandle: p.handle }));

  const confirmDelete = (p: APIPortal) =>
    addConfirmation({
      analytics: { entity: "api-portal", action: "delete" },
      title: "Delete API Portal?",
      description:
        `This removes "${p.name}" from this control plane. ` +
        "The portal itself keeps running, and listings already published there stay; remove them in the portal if needed.",
      confirmButtonText: "Delete",
      confirmButtonColor: "error",
      confirmButtonIcon: <Trash2 size={16} />,
      onConfirm: () => remove({ orgName: orgId, portalHandle: p.handle }),
    });

  const addButton = canWrite ? (
    <Button
      variant="contained"
      startIcon={<Plus size={16} />}
      onClick={openCreate}
      sx={{ whiteSpace: "nowrap", flexShrink: 0 }}
    >
      Add API Portal
    </Button>
  ) : undefined;

  const isEmpty = isListEmpty({ isLoading, count: portals.length, isFiltered: !!search.trim() });
  return (
    <PageLayout
      title="Portals"
      description="The API Portal & AI Hub instances this control plane publishes MCP servers and agents to."
      disableIcon
      // With no portals yet, the empty state carries the only add button.
      actions={!isEmpty ? addButton : undefined}
    >
      <ResourceListShell
        resourceName="api-portals"
        disablePaper
        searchValue={search}
        onSearchChange={setSearch}
        toolbar={
          <Box sx={{ width: { xs: "100%", md: 400 } }}>
            <SearchBar
              placeholder="Search"
              size="small"
              fullWidth
              value={search}
              onChange={(e: React.ChangeEvent<HTMLInputElement>) => setSearch(e.target.value)}
            />
          </Box>
        }
        error={error ? new Error("Couldn't load API Portals. Reload to try again.") : undefined}
        isLoading={isLoading}
        isEmpty={isEmpty}
        // While a search is active, no rows is a no-match, even once the last portal is gone.
        isSearchEmpty={!isLoading && !!search.trim() && filtered.length === 0}
        emptyState={{
          illustration: <Store size={64} />,
          title: "No API Portals yet",
          description: "Add one with its URL and a Portal Access Key from the portal's Settings.",
          action: addButton,
        }}
        searchEmptyState={{
          illustration: <Store size={64} />,
          title: "No API Portals match your search",
          description: "Try other search keywords.",
        }}
      >
        <ListingTable>
          <ListingTable.Head>
            <ListingTable.Row>
              <ListingTable.Cell>Portal</ListingTable.Cell>
              <ListingTable.Cell>URL</ListingTable.Cell>
              <ListingTable.Cell>Created</ListingTable.Cell>
              <ListingTable.Cell align="right" />
            </ListingTable.Row>
          </ListingTable.Head>
          <ListingTable.Body>
            {filtered.map((p) => (
              <ListingTable.Row
                key={p.handle}
                hover
                sx={{ cursor: "pointer" }}
                onClick={() => openPortal(p)}
              >
                <ListingTable.Cell>
                  <Box sx={{ minWidth: 0, maxWidth: 320 }}>
                    <Typography variant="body2" fontWeight={600} noWrap title={p.name}>
                      {p.name}
                    </Typography>
                    <Typography variant="caption" color="text.secondary" noWrap display="block">
                      {p.handle}
                    </Typography>
                  </Box>
                </ListingTable.Cell>
                <ListingTable.Cell>
                  <Typography variant="body2" sx={{ fontFamily: "monospace", wordBreak: "break-all" }}>
                    {p.url}
                  </Typography>
                  {p.publicUrl && (
                    <Typography variant="caption" color="text.secondary" display="block">
                      Browser: {p.publicUrl}
                    </Typography>
                  )}
                </ListingTable.Cell>
                <ListingTable.Cell>
                  <Typography variant="body2" color="text.secondary">
                    {formatRelativeTime(p.createdAt)}
                  </Typography>
                </ListingTable.Cell>
                <ListingTable.Cell align="right" onClick={(e) => e.stopPropagation()}>
                  {canWrite && (
                    <Stack direction="row" spacing={0.5} justifyContent="flex-end">
                      <Tooltip title="Delete">
                        <IconButton
                          size="small"
                          aria-label={`Delete ${p.name}`}
                          onClick={() => confirmDelete(p)}
                        >
                          <Trash2 size={16} />
                        </IconButton>
                      </Tooltip>
                    </Stack>
                  )}
                </ListingTable.Cell>
              </ListingTable.Row>
            ))}
          </ListingTable.Body>
        </ListingTable>
      </ResourceListShell>
    </PageLayout>
  );
}
