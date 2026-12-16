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

import { useEffect, useMemo, useState } from "react";
import {
  Avatar,
  Box,
  Button,
  CircularProgress,
  IconButton,
  ListingTable,
  SearchBar,
  Stack,
  TablePagination,
  Tooltip,
  Typography,
} from "@wso2/oxygen-ui";
import {
  Copy,
  Edit,
  KeyRound,
  Link,
  Plus,
  Search,
  ShieldCheck,
  Trash,
} from "@wso2/oxygen-ui-icons-react";
import { generatePath, useLocation, useNavigate, useParams } from "react-router-dom";
import {
  extractServerErrorMessage,
  useDeleteOAuth2Key,
  useListKeyManagers,
  useListOAuth2Keys,
} from "@agent-management-platform/api-client";
import {
  copyToClipboard,
  formatRelativeTime,
  isListEmpty,
  ResourceListShell,
  useConfirmationDialog,
} from "@agent-management-platform/shared-component";
import {
  useCredentialsFeatures,
  useKeyManagerFeatures,
} from "@agent-management-platform/feature-management";
import {
  FadeIn,
  returnToState,
  TabActions,
  useSnackBar,
} from "@agent-management-platform/views";
import {
  absoluteRouteMap,
  KEY_MANAGER_TYPE_PROVISION,
  type OAuth2Key,
} from "@agent-management-platform/types";
import { OAuth2KeyDrawer } from "./OAuth2KeyDrawer";
import { OAuth2KeyTokenDialog } from "./OAuth2KeyTokenDialog";

const KEY_MANAGER_ADD_PATH = absoluteRouteMap.children.org.children.keyManagers.children.add.path;

/** The HTTP status of a failed request, when the error carries one. */
function errorStatus(error: unknown): number | undefined {
  const status = (error as { status?: unknown } | null)?.status;
  return typeof status === "number" ? status : undefined;
}

export function OAuth2KeysTab() {
  const { orgId = "" } = useParams<{ orgId: string }>();
  const navigate = useNavigate();
  const location = useLocation();
  const { canCreateOAuth2Keys, canUpdateOAuth2Keys, canDeleteOAuth2Keys, canGetOAuth2KeyTokens } =
    useCredentialsFeatures();
  const {
    canView: canViewKeyManagers,
    canCreate: canCreateKeyManagers,
    canUpdate: canUpdateKeyManagers,
  } = useKeyManagerFeatures();
  const { addConfirmation } = useConfirmationDialog();
  const [search, setSearch] = useState("");
  const [page, setPage] = useState(0);
  const [rowsPerPage, setRowsPerPage] = useState(5);
  const [hoveredName, setHoveredName] = useState<string | null>(null);
  const [open, setOpen] = useState<OAuth2Key | null>(null);
  const [tokenFor, setTokenFor] = useState<OAuth2Key | null>(null);
  const { pushSnackBar } = useSnackBar();
  const { data, isLoading, error } = useListOAuth2Keys({ orgName: orgId });
  // Only for the create buttons; the list names each key's key manager itself.
  // Without key manager read access the list stays unread, and nothing is said about it.
  const { data: keyManagers } = useListKeyManagers(
    { orgName: orgId },
    { enabled: canViewKeyManagers, silent: true },
  );
  // mutate, not mutateAsync: a refusal is shown by the mutation's own error notification.
  const { mutate: deleteKey } = useDeleteOAuth2Key();

  const keys = useMemo(() => data?.list ?? [], [data]);
  const filtered = useMemo(() => {
    const q = search.trim().toLowerCase();
    if (!q) return keys;
    return keys.filter((k) =>
      [k.displayName, k.consumerKey, k.keyManagerDisplayName].join(" ").toLowerCase().includes(q),
    );
  }, [keys, search]);

  useEffect(() => {
    if (page !== 0 && page * rowsPerPage >= filtered.length) setPage(0);
  }, [filtered.length, page, rowsPerPage]);

  const paginated = filtered.slice(page * rowsPerPage, page * rowsPerPage + rowsPerPage);

  const keyRoutes = absoluteRouteMap.children.org.children.credentials.children.oauth2Keys.children;
  const go = (path: string) =>
    navigate(generatePath(path, { orgId }), { state: returnToState(location) });
  // As on the API Portal: Import only when a key manager takes existing applications, and
  // Register disabled while there is no key manager at all.
  const hasExternal = (keyManagers?.list ?? []).some((i) => i.type === KEY_MANAGER_TYPE_PROVISION);
  const noKeyManager = keyManagers !== undefined && keyManagers.list.length === 0;
  // Key managers whose clients are all created in the identity server take imports only.
  const cannotRegister =
    keyManagers !== undefined &&
    keyManagers.list.every((i) => i.type === KEY_MANAGER_TYPE_PROVISION);
  const addButton = canCreateOAuth2Keys ? (
    <Stack direction="row" spacing={1} sx={{ flexShrink: 0 }}>
      {hasExternal && (
        <Button
          variant="outlined"
          startIcon={<Link size={16} />}
          sx={{ whiteSpace: "nowrap" }}
          onClick={() => go(keyRoutes.import.path)}
        >
          Import OAuth2 client
        </Button>
      )}
      <Tooltip
        title={
          noKeyManager
            ? "Add a key manager first"
            : cannotRegister
              ? "Your key managers create their clients themselves: import one instead"
              : ""
        }
      >
        <span>
          <Button
            variant="contained"
            startIcon={<Plus size={16} />}
            sx={{ whiteSpace: "nowrap" }}
            disabled={cannotRegister}
            onClick={() => go(keyRoutes.add.path)}
          >
            Register OAuth2 client
          </Button>
        </span>
      </Tooltip>
    </Stack>
  ) : undefined;

  const copyConsumerKey = (key: OAuth2Key) =>
    void copyToClipboard(key.consumerKey).then((copied) =>
      pushSnackBar(
        copied
          ? { message: "Consumer key copied to clipboard", type: "success" }
          : { message: "Could not copy to the clipboard.", type: "error" },
      ),
    );

  const updateKey = (key: OAuth2Key) =>
    navigate(generatePath(keyRoutes.edit.path, { orgId, keyId: key.name }), {
      state: returnToState(location),
    });

  // A failed delete is reported once: as the offer below when the key manager could not
  // confirm the delete (409) or could not be reached (502), otherwise here. An expired session is
  // handled by the sign-in flow, so it is not reported again.
  const reportDeleteFailure = (key: OAuth2Key, failure: unknown) => {
    if (errorStatus(failure) === 401) return;
    pushSnackBar({
      message:
        errorStatus(failure) === 404
          ? `"${key.displayName}" was already deleted.`
          : extractServerErrorMessage(failure) ?? `Failed to delete "${key.displayName}".`,
      type: "error",
    });
  };

  // A registered client is deleted at the key manager too; an imported one is only forgotten.
  // When the key manager cannot delete the client, or cannot be reached, the key would
  // otherwise stay forever: offer to delete only the platform's record. That leaves a client
  // nothing here can revoke, so it is offered only to key manager administrators, as the API
  // allows. A failed delete says nothing certain about the client, so the text doesn't claim
  // it is still there.
  const offerKeepClient = (key: OAuth2Key, failure: unknown) =>
    addConfirmation({
      analytics: { entity: "oauth2-key", action: "delete-record-only" },
      title: "Delete Only the Platform's Record?",
      description:
        `Deleting "${key.displayName}" didn't finish` +
        (extractServerErrorMessage(failure) ? `: ${extractServerErrorMessage(failure)} ` : ". ") +
        `The client may still exist at ${key.keyManagerDisplayName}. Cancel to try deleting it again, or ` +
        "delete only the platform's record. If the client is still there, anything using its credentials " +
        `keeps working until it is deleted at ${key.keyManagerDisplayName}.`,
      confirmButtonText: "Delete record only",
      confirmButtonColor: "error",
      confirmButtonIcon: <Trash size={16} />,
      onConfirm: () =>
        deleteKey(
          { orgName: orgId, keyName: key.name, keepClient: true },
          { onError: (refusal) => reportDeleteFailure(key, refusal) },
        ),
    });

  // Unknown without key manager read access: then the text assumes neither.
  const keyManagerType = (key: OAuth2Key) =>
    keyManagers?.list.find((i) => i.name === key.keyManager)?.type;
  const confirmDelete = (key: OAuth2Key) =>
    addConfirmation({
      analytics: { entity: "oauth2-key", action: "delete" },
      title: "Delete OAuth2 Client",
      description: keyManagerType(key) === undefined
        ? `This deletes the OAuth2 client "${key.displayName}". A client the platform registered ` +
          "is deleted at the key manager too, and anything using its credentials stops " +
          "working. This cannot be undone."
        : keyManagerType(key) === KEY_MANAGER_TYPE_PROVISION
        ? `This removes the platform's record of "${key.displayName}". The client stays in ` +
          `${key.keyManagerDisplayName}, and anything using its credentials keeps working. This cannot be undone.`
        : `This deletes the OAuth2 client "${key.displayName}" at the key manager, not ` +
          "just the platform's record of it. Anything using these credentials will stop working " +
          "immediately. This cannot be undone.",
      confirmButtonText: "Delete",
      confirmButtonColor: "error",
      confirmButtonIcon: <Trash size={16} />,
      onConfirm: () =>
        deleteKey(
          { orgName: orgId, keyName: key.name },
          // Only a delete the key manager refused to confirm, or that could not reach it, is
          // offered as a record-only delete, and only to a key manager administrator. An
          // imported client is never deleted there.
          {
            onError: (failure) => {
              const status = errorStatus(failure);
              if (
                (status === 409 || status === 502) &&
                keyManagerType(key) !== KEY_MANAGER_TYPE_PROVISION &&
                canUpdateKeyManagers
              ) {
                offerKeepClient(key, failure);
              } else {
                reportDeleteFailure(key, failure);
              }
            },
          },
        ),
    });


  // The list sits in a tabbed card, so its create buttons go next to the tabs.
  const toolbar = (
    <>
      <SearchBar
        placeholder="Search OAuth2 clients"
        size="small"
        width="standard"
        value={search}
        onChange={(e: React.ChangeEvent<HTMLInputElement>) => setSearch(e.target.value)}
      />
      <TabActions>{addButton}</TabActions>
    </>
  );

  return (
    <>
      <ResourceListShell
        resourceName="oauth2-keys"
        disablePaper
        loadingPlaceholder={
          <Box display="flex" justifyContent="center" alignItems="center" minHeight={240}>
            <CircularProgress aria-label="Loading OAuth2 clients" />
          </Box>
        }
        searchValue={search}
        onSearchChange={setSearch}
        toolbar={toolbar}
        error={
          error
            ? new Error(
                extractServerErrorMessage(error) ??
                  "Unable to load OAuth2 clients. Refresh the page or try again later.",
              )
            : undefined
        }
        isLoading={isLoading}
        isEmpty={isListEmpty({ isLoading, count: keys.length, isFiltered: !!search.trim() })}
        isSearchEmpty={filtered.length === 0}
        emptyState={{
          illustration: <KeyRound size={64} />,
          title: "No OAuth2 clients yet",
          description: noKeyManager
            ? canCreateKeyManagers
              ? "OAuth2 clients are registered on a key manager. Add one first."
              : "OAuth2 clients are registered on a key manager, and there is none yet. " +
                "Ask an administrator to add one."
            : cannotRegister
              ? "Your key managers create their OAuth2 clients themselves. Import one by " +
                "its consumer key."
              : "Register an OAuth2 client on one of your key managers to get a consumer key " +
                "and secret for requesting access tokens.",
          action: noKeyManager
            ? canCreateKeyManagers && (
                <Button
                  variant="contained"
                  onClick={() => go(KEY_MANAGER_ADD_PATH)}
                >
                  Go to key managers
                </Button>
              )
            : addButton,
        }}
        searchEmptyState={{
          illustration: <Search size={64} />,
          title: "No OAuth2 clients found",
          description: "Try a different keyword or clear the search filter.",
        }}
      >
        <ListingTable variant="card">
          <ListingTable.Head>
            <ListingTable.Row>
              <ListingTable.Cell width="300px">Name</ListingTable.Cell>
              <ListingTable.Cell width="200px">Key Manager</ListingTable.Cell>
              <ListingTable.Cell width="260px">Consumer Key</ListingTable.Cell>
              {/* Wide enough for the row actions that replace the time on hover. */}
              <ListingTable.Cell width="220px" align="right">
                Created
              </ListingTable.Cell>
            </ListingTable.Row>
          </ListingTable.Head>
          <ListingTable.Body>
            {paginated.map((key) => (
              <ListingTable.Row
                key={key.name}
                variant="card"
                hover
                clickable
                onClick={() => setOpen(key)}
                onMouseEnter={() => setHoveredName(key.name)}
                onMouseLeave={() => setHoveredName(null)}
                onFocus={() => setHoveredName(key.name)}
                onBlur={() => setHoveredName(null)}
              >
                <ListingTable.Cell>
                  <Stack direction="row" alignItems="center" spacing={2}>
                    <Avatar variant="light" sx={{ height: 36, width: 36, flexShrink: 0 }}>
                      <KeyRound size={18} />
                    </Avatar>
                    <Typography variant="body2" fontWeight={500} noWrap>
                      {key.displayName}
                    </Typography>
                  </Stack>
                </ListingTable.Cell>
                <ListingTable.Cell>
                  <Typography variant="body2" noWrap>
                    {key.keyManagerDisplayName}
                  </Typography>
                </ListingTable.Cell>
                <ListingTable.Cell onClick={(e) => e.stopPropagation()}>
                  <Stack direction="row" alignItems="center" spacing={0.5} sx={{ minWidth: 0 }}>
                    <Typography
                      variant="caption"
                      color="text.secondary"
                      noWrap
                      sx={{ fontFamily: "monospace" }}
                    >
                      {key.consumerKey}
                    </Typography>
                    <Tooltip title="Copy consumer key">
                      <IconButton
                        size="small"
                        aria-label="Copy consumer key"
                        onClick={() => copyConsumerKey(key)}
                      >
                        <Copy size={14} />
                      </IconButton>
                    </Tooltip>
                  </Stack>
                </ListingTable.Cell>
                <ListingTable.Cell align="right" onClick={(e) => e.stopPropagation()}>
                  <Stack
                    direction="row"
                    alignItems="center"
                    justifyContent="flex-end"
                    sx={{ minHeight: 32 }}
                  >
                    {hoveredName === key.name ? (
                      <FadeIn>
                        <Stack direction="row" spacing={0.5} alignItems="center">
                          {/* The API Portal's Get token icon (bi-shield-check). */}
                          {canGetOAuth2KeyTokens && (
                            <Tooltip title="Get token">
                              <IconButton
                                size="small"
                                aria-label={`Get a token with ${key.displayName}`}
                                onClick={() => setTokenFor(key)}
                              >
                                <ShieldCheck size={16} />
                              </IconButton>
                            </Tooltip>
                          )}
                          {canUpdateOAuth2Keys && (
                            <Tooltip title="Edit">
                              <IconButton
                                size="small"
                                aria-label={`Edit ${key.displayName}`}
                                onClick={() => updateKey(key)}
                              >
                                <Edit size={16} />
                              </IconButton>
                            </Tooltip>
                          )}
                          {/* Delete as every listing has it: an outlined button with its label. */}
                          {canDeleteOAuth2Keys && (
                            <Button
                              variant="outlined"
                              color="error"
                              size="small"
                              startIcon={<Trash size={14} />}
                              aria-label={`Delete ${key.displayName}`}
                              onClick={() => confirmDelete(key)}
                            >
                              Delete
                            </Button>
                          )}
                        </Stack>
                      </FadeIn>
                    ) : (
                      <Typography variant="caption" color="text.secondary">
                        {formatRelativeTime(key.createdAt)}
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
      {/* The drawer carries the row's actions too: on a touch screen, a tap opens it. */}
      <OAuth2KeyDrawer
        orgName={orgId}
        oauth2Key={open}
        onClose={() => setOpen(null)}
        onGetToken={
          canGetOAuth2KeyTokens
            ? (key) => {
                setOpen(null);
                setTokenFor(key);
              }
            : undefined
        }
        onEdit={canUpdateOAuth2Keys ? updateKey : undefined}
        onDelete={
          canDeleteOAuth2Keys
            ? (key) => {
                setOpen(null);
                confirmDelete(key);
              }
            : undefined
        }
      />
      <OAuth2KeyTokenDialog
        orgName={orgId}
        oauth2Key={tokenFor}
        onClose={() => setTokenFor(null)}
      />
    </>
  );
}
