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

import { useEffect, useState } from "react";
import {
  Box,
  Button,
  IconButton,
  ListingTable,
  SearchBar,
  Stack,
  TablePagination,
  Tooltip,
  Typography,
} from "@wso2/oxygen-ui";
import { ExternalLink, Plus, Store, Trash2 } from "@wso2/oxygen-ui-icons-react";
import { generatePath, Link, useNavigate, useParams } from "react-router-dom";
import {
  formatRelativeTime,
  isListEmpty,
  ResourceListShell,
  useConfirmationDialog,
} from "@agent-management-platform/shared-component";
import { useDeleteAPIPortal, useListAPIPortals } from "@agent-management-platform/api-client";
import { useFeatureAccess } from "@agent-management-platform/feature-management";
import { absoluteRouteMap, type APIPortal } from "@agent-management-platform/types";
import { PageLayout } from "@agent-management-platform/views";
import { portalBrowserUrl } from "./apiPortalSetup";

const SEARCH_DEBOUNCE_MS = 300;
/** AI Hubs per page, as on the subscription plans list. */
const PAGE_SIZE_OPTIONS = [5, 10, 15, 20];

/** The value, once it has stopped changing for `delay` ms. */
function useDebouncedValue<T>(value: T, delay: number): T {
  const [debounced, setDebounced] = useState(value);
  useEffect(() => {
    const timer = setTimeout(() => setDebounced(value), delay);
    return () => clearTimeout(timer);
  }, [value, delay]);
  return debounced;
}

/** The organization's API portals: where MCP servers can be published. */
export function APIPortalsList() {
  const { orgId } = useParams<{ orgId: string }>();
  const navigate = useNavigate();
  const canCreate = useFeatureAccess("api_portal_create");
  const canDelete = useFeatureAccess("api_portal_delete");
  const [search, setSearch] = useState("");
  // The server searches by name and handle, and pages, as the API Control Plane's portal list does.
  const debouncedSearch = useDebouncedValue(search.trim(), SEARCH_DEBOUNCE_MS);
  const [page, setPage] = useState(0);
  const [rowsPerPage, setRowsPerPage] = useState(PAGE_SIZE_OPTIONS[0]);
  const { data, isLoading, error, isPlaceholderData } = useListAPIPortals({
    orgName: orgId,
    query: debouncedSearch || undefined,
    limit: rowsPerPage,
    offset: page * rowsPerPage,
  });
  const total = data?.total ?? 0;
  const lastPage = Math.max(0, Math.ceil(total / rowsPerPage) - 1);
  // A new search starts from the first page.
  useEffect(() => setPage(0), [debouncedSearch]);
  // A deletion or a search that shrinks the list can leave `page` past the end.
  useEffect(() => {
    if (!isPlaceholderData && page > lastPage) setPage(lastPage);
  }, [page, lastPage, isPlaceholderData]);
  const { mutateAsync: remove } = useDeleteAPIPortal();
  // Portals being deleted: their delete button stays off until the row is gone from the
  // reloaded list (not just until the request returns), so the same deletion isn't sent
  // twice; a failed one is turned back on to retry.
  // Portals whose delete is running ("pending") or has succeeded but may still be listed
  // until the list reloads ("done"). Their delete stays off.
  const [deleting, setDeleting] = useState<ReadonlyMap<string, "pending" | "done">>(new Map());
  const markDeleting = (handle: string, state?: "pending" | "done") =>
    setDeleting((current) => {
      const next = new Map(current);
      if (state) next.set(handle, state);
      else next.delete(handle);
      return next;
    });
  useEffect(() => {
    // Forget finished deletes the reloaded list no longer has, so a portal added again with
    // the same handle can be deleted. A running delete is kept even when its row is on
    // another page or outside the search.
    if (isPlaceholderData) return;
    const listed = new Set((data?.portals ?? []).map((p) => p.handle));
    setDeleting((current) => {
      const kept = [...current].filter(([h, s]) => s === "pending" || listed.has(h));
      return kept.length === current.size ? current : new Map(kept);
    });
  }, [data, isPlaceholderData, deleting]);
  const { addConfirmation } = useConfirmationDialog();

  const portals = data?.portals ?? [];
  const searching = !!search.trim() || !!debouncedSearch;

  const portalNode = absoluteRouteMap.children.org.children.apiPortals;
  const openCreate = () => navigate(generatePath(portalNode.children.create.path, { orgId }));
  const portalPath = (p: APIPortal) =>
    generatePath(portalNode.children.view.path, { orgId, portalHandle: p.handle });
  const openPortal = (p: APIPortal) => navigate(portalPath(p));

  const confirmDelete = (p: APIPortal) =>
    addConfirmation({
      analytics: { entity: "api-portal", action: "delete" },
      title: "Delete AI Hub?",
      description:
        `This removes "${p.name}" from this control plane. ` +
        "Its webhook secret is deleted too, so events from the portal are no longer accepted. " +
        "The portal itself keeps running, and listings already published there stay; remove them in the portal if needed.",
      // It can't be undone: the name is typed, as for deleting its webhook secret.
      confirmationText: p.name,
      confirmButtonText: "Delete",
      confirmButtonColor: "error",
      confirmButtonIcon: <Trash2 size={16} />,
      onConfirm: () => {
        markDeleting(p.handle, "pending");
        // Each delete settles on its own (per-call callbacks only fire for the latest call);
        // the hook shows the failure.
        remove({ orgName: orgId, portalHandle: p.handle }).then(
          () => markDeleting(p.handle, "done"),
          () => markDeleting(p.handle, undefined),
        );
      },
    });

  const addButton = canCreate ? (
    <Button
      variant="contained"
      startIcon={<Plus size={16} />}
      onClick={openCreate}
      sx={{ whiteSpace: "nowrap", flexShrink: 0 }}
    >
      Add AI Hub
    </Button>
  ) : undefined;

  const isEmpty = isListEmpty({ isLoading, count: portals.length, isFiltered: searching });
  return (
    <PageLayout
      title="AI Hubs"
      description="The AI Hubs this control plane publishes MCP servers and agents to."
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
              placeholder="Search AI Hubs"
              size="small"
              fullWidth
              value={search}
              onChange={(e: React.ChangeEvent<HTMLInputElement>) => setSearch(e.target.value)}
            />
          </Box>
        }
        error={error ? new Error("Couldn't load AI Hubs. Reload to try again.") : undefined}
        isLoading={isLoading}
        isEmpty={isEmpty}
        // Also when the last portal goes while a search is typed: the search matched nothing.
        isSearchEmpty={!isLoading && searching && portals.length === 0}
        emptyState={{
          illustration: <Store size={64} />,
          title: "No AI Hubs yet",
          description: "Add one with its URL and a Portal Access Key from the portal's Settings.",
          action: addButton,
        }}
        searchEmptyState={{
          illustration: <Store size={64} />,
          title: "No AI Hubs match your search",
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
            {portals.map((p) => (
              <ListingTable.Row
                key={p.handle}
                hover
                sx={{ cursor: "pointer" }}
                onClick={() => openPortal(p)}
              >
                <ListingTable.Cell>
                  <Box sx={{ minWidth: 0, maxWidth: 320 }}>
                    {/* A link, so the keyboard can open the portal too. */}
                    <Typography
                      variant="body2"
                      fontWeight={600}
                      noWrap
                      title={p.name}
                      component={Link}
                      to={portalPath(p)}
                      onClick={(e: React.MouseEvent) => e.stopPropagation()}
                      sx={{ display: "block", color: "inherit", textDecoration: "none" }}
                    >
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
                  <Stack direction="row" spacing={0.5} justifyContent="flex-end">
                    <Tooltip title="Open AI Hub">
                      <IconButton
                        size="small"
                        aria-label={`Open ${p.name}`}
                        component="a"
                        href={portalBrowserUrl(p)}
                        target="_blank"
                        rel="noopener noreferrer"
                      >
                        <ExternalLink size={16} />
                      </IconButton>
                    </Tooltip>
                    {canDelete && (
                      <Tooltip title="Delete">
                        <IconButton
                          size="small"
                          aria-label={`Delete ${p.name}`}
                          // Rows of the previous search stay on screen until the new ones load.
                          disabled={isPlaceholderData || deleting.has(p.handle)}
                          onClick={() => confirmDelete(p)}
                        >
                          <Trash2 size={16} />
                        </IconButton>
                      </Tooltip>
                    )}
                  </Stack>
                </ListingTable.Cell>
              </ListingTable.Row>
            ))}
          </ListingTable.Body>
        </ListingTable>
        {total > PAGE_SIZE_OPTIONS[0] && (
          <TablePagination
            component="div"
            count={total}
            getItemAriaLabel={(type) => (type === "next" ? "Next page" : "Previous page")}
            labelDisplayedRows={({ count, from, to }) => `${from}–${to} of ${count.toLocaleString()}`}
            labelRowsPerPage="AI Hubs per page"
            onPageChange={(_, next) => setPage(next)}
            onRowsPerPageChange={(event) => {
              setRowsPerPage(parseInt(event.target.value, 10));
              setPage(0);
            }}
            page={Math.min(page, lastPage)}
            rowsPerPage={rowsPerPage}
            rowsPerPageOptions={PAGE_SIZE_OPTIONS}
          />
        )}
      </ResourceListShell>
    </PageLayout>
  );
}
