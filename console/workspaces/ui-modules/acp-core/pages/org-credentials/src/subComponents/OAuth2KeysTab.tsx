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
import { Box, Button, CircularProgress, IconButton, SearchBar, Stack, Tooltip } from "@wso2/oxygen-ui";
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
  useListIdentityProviders,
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
  useIdentityProviderFeatures,
} from "@agent-management-platform/feature-management";
import {
  RESOURCE_ROW_ACTIONS,
  RESOURCE_ROW_ACTIONS_SX,
  RESOURCE_ROW_TIME,
  ResourceTable,
  returnToState,
  TabActions,
  useSnackBar,
} from "@agent-management-platform/views";
import {
  absoluteRouteMap,
  IDENTITY_PROVIDER_TYPE_PROVISION,
  type OAuth2Key,
} from "@agent-management-platform/types";
import { OAuth2KeyDrawer } from "./OAuth2KeyDrawer";
import { OAuth2KeyTokenDialog } from "./OAuth2KeyTokenDialog";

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
  const { canView: canViewIdentityProviders, canCreate: canCreateIdentityProviders } =
    useIdentityProviderFeatures();
  const { addConfirmation } = useConfirmationDialog();
  const [search, setSearch] = useState("");
  const [open, setOpen] = useState<OAuth2Key | null>(null);
  const [tokenFor, setTokenFor] = useState<OAuth2Key | null>(null);
  const { pushSnackBar } = useSnackBar();
  const { data, isLoading, error } = useListOAuth2Keys({ orgName: orgId });
  // Only for the create buttons; the list names each key's identity provider itself.
  // Without identity provider read access the list stays unread, and nothing is said about it.
  const { data: idps } = useListIdentityProviders(
    { orgName: orgId },
    { enabled: canViewIdentityProviders, silent: true },
  );
  // mutate, not mutateAsync: a refusal is shown by the mutation's own error notification.
  const { mutate: deleteKey } = useDeleteOAuth2Key();

  const keys = useMemo(() => data?.list ?? [], [data]);
  const filtered = useMemo(() => {
    const q = search.trim().toLowerCase();
    if (!q) return keys;
    return keys.filter((k) =>
      [k.displayName, k.consumerKey, k.identityProviderDisplayName].join(" ").toLowerCase().includes(q),
    );
  }, [keys, search]);

  const keyRoutes = absoluteRouteMap.children.org.children.credentials.children.oauth2Keys.children;
  const go = (path: string) =>
    navigate(generatePath(path, { orgId }), { state: returnToState(location) });
  // As on the API Portal: Import only when an identity provider takes existing applications, and
  // Register disabled while there is no identity provider at all.
  const hasExternal = (idps?.list ?? []).some((i) => i.type === IDENTITY_PROVIDER_TYPE_PROVISION);
  const noIdentityProvider = idps !== undefined && idps.list.length === 0;
  // Identity providers whose clients are all created in the identity server take imports only.
  const cannotRegister =
    idps !== undefined && idps.list.every((i) => i.type === IDENTITY_PROVIDER_TYPE_PROVISION);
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
          noIdentityProvider
            ? "Add an identity provider first"
            : cannotRegister
              ? "Your identity providers create their clients themselves: import one instead"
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
    navigate(generatePath(keyRoutes.edit.path, { orgId, keyId: key.id }), {
      state: returnToState(location),
    });

  // A failed delete is reported once: as the offer below when the identity provider could not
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

  // A registered client is deleted at the identity provider too; an imported one is only forgotten.
  // When the identity provider cannot delete the client, or cannot be reached, the key would
  // otherwise stay forever: offer to delete only the platform's record. A failed delete says
  // nothing certain about the client, so the text doesn't claim it is still there.
  const offerKeepClient = (key: OAuth2Key, failure: unknown) =>
    addConfirmation({
      analytics: { entity: "oauth2-key", action: "delete-record-only" },
      title: "Delete Only the Platform's Record?",
      description:
        `Deleting "${key.displayName}" didn't finish` +
        (extractServerErrorMessage(failure) ? `: ${extractServerErrorMessage(failure)} ` : ". ") +
        `The client may still exist at ${key.identityProviderDisplayName}. Cancel to try deleting it again, or ` +
        "delete only the platform's record. If the client is still there, anything using its credentials " +
        `keeps working until it is deleted at ${key.identityProviderDisplayName}.`,
      confirmButtonText: "Delete record only",
      confirmButtonColor: "error",
      confirmButtonIcon: <Trash size={16} />,
      onConfirm: () =>
        deleteKey(
          { orgName: orgId, keyId: key.id, keepClient: true },
          { onError: (refusal) => reportDeleteFailure(key, refusal) },
        ),
    });

  // Unknown without identity provider read access: then the text assumes neither.
  const identityProviderType = (key: OAuth2Key) =>
    idps?.list.find((i) => i.id === key.identityProviderId)?.type;
  const confirmDelete = (key: OAuth2Key) =>
    addConfirmation({
      analytics: { entity: "oauth2-key", action: "delete" },
      title: "Delete OAuth2 Client",
      description: identityProviderType(key) === undefined
        ? `This deletes the OAuth2 client "${key.displayName}". A client the platform registered ` +
          "is deleted at the identity provider too, and anything using its credentials stops " +
          "working. This cannot be undone."
        : identityProviderType(key) === IDENTITY_PROVIDER_TYPE_PROVISION
        ? `This removes the platform's record of "${key.displayName}". The client stays in ` +
          `${key.identityProviderDisplayName}, and anything using its credentials keeps working. This cannot be undone.`
        : `This deletes the OAuth2 client "${key.displayName}" at the identity provider, not ` +
          "just the platform's record of it. Anything using these credentials will stop working " +
          "immediately. This cannot be undone.",
      confirmButtonText: "Delete",
      confirmButtonColor: "error",
      confirmButtonIcon: <Trash size={16} />,
      onConfirm: () =>
        deleteKey(
          { orgName: orgId, keyId: key.id },
          // Only a delete the identity provider refused to confirm, or that could not reach it, is
          // offered as a record-only delete. An imported client is never deleted there.
          {
            onError: (failure) => {
              const status = errorStatus(failure);
              if (
                (status === 409 || status === 502) &&
                identityProviderType(key) !== IDENTITY_PROVIDER_TYPE_PROVISION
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
        contentSpacing={1}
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
          description: noIdentityProvider
            ? canCreateIdentityProviders
              ? "OAuth2 clients are registered on an identity provider. Add one first."
              : "OAuth2 clients are registered on an identity provider, and there is none yet. " +
                "Ask an administrator to add one."
            : cannotRegister
              ? "Your identity providers create their OAuth2 clients themselves. Import one by " +
                "its consumer key."
              : "Register an OAuth2 client on one of your identity providers to get a consumer key " +
                "and secret for requesting access tokens.",
          action: noIdentityProvider
            ? canCreateIdentityProviders && (
                <Button
                  variant="contained"
                  onClick={() => go(absoluteRouteMap.children.org.children.idps.children.add.path)}
                >
                  Go to identity providers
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
        <ResourceTable>
          <ResourceTable.Head>
            <ResourceTable.Row variant="table">
              <ResourceTable.Cell>Name</ResourceTable.Cell>
              <ResourceTable.Cell width="20%">Identity Provider</ResourceTable.Cell>
              <ResourceTable.Cell width="25%">Consumer Key</ResourceTable.Cell>
              {/* Wide enough for the row actions (Get token, Edit, Delete) that replace the
                  time on hover, so revealing them doesn't resize the columns. */}
              <ResourceTable.Cell width="200px" align="right" sx={{ minWidth: 200 }}>
                Created
              </ResourceTable.Cell>
            </ResourceTable.Row>
          </ResourceTable.Head>
          <ResourceTable.Body>
            {filtered.map((key) => (
              <ResourceTable.Row
                key={key.id}
                hover
                clickable
                sx={RESOURCE_ROW_ACTIONS_SX}
                onClick={() => setOpen(key)}
              >
                <ResourceTable.Cell>
                  <ResourceTable.Name name={key.displayName} />
                </ResourceTable.Cell>
                <ResourceTable.Cell>
                  <ResourceTable.Text>{key.identityProviderDisplayName}</ResourceTable.Text>
                </ResourceTable.Cell>
                <ResourceTable.Cell>
                  <Stack direction="row" alignItems="center" spacing={0.5} sx={{ minWidth: 0 }}>
                    <ResourceTable.Text>
                      <Box component="span" sx={{ fontFamily: "monospace" }}>
                        {key.consumerKey}
                      </Box>
                    </ResourceTable.Text>
                    <Tooltip title="Copy consumer key">
                      <IconButton
                        size="small"
                        aria-label="Copy consumer key"
                        onClick={(event) => {
                          event.stopPropagation();
                          copyConsumerKey(key);
                        }}
                      >
                        <Copy size={14} />
                      </IconButton>
                    </Tooltip>
                  </Stack>
                </ResourceTable.Cell>
                <ResourceTable.Cell align="right">
                  <Stack direction="row" alignItems="center" justifyContent="flex-end" spacing={1}>
                    {key.createdAt && (
                      <ResourceTable.Time className={RESOURCE_ROW_TIME}>
                        {formatRelativeTime(key.createdAt)}
                      </ResourceTable.Time>
                    )}
                    {/* In the tab order even while hidden: tabbing to it reveals it. */}
                    <Stack
                      direction="row"
                      spacing={0.5}
                      alignItems="center"
                      className={RESOURCE_ROW_ACTIONS}
                    >
                      {/* The API Portal's Get token icon (bi-shield-check). */}
                      {canGetOAuth2KeyTokens && (
                        <Tooltip title="Get token">
                          <IconButton
                            size="small"
                            aria-label={`Get a token with ${key.displayName}`}
                            onClick={(event) => {
                              event.stopPropagation();
                              setTokenFor(key);
                            }}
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
                            onClick={(event) => {
                              event.stopPropagation();
                              updateKey(key);
                            }}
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
                          onClick={(event) => {
                            event.stopPropagation();
                            confirmDelete(key);
                          }}
                        >
                          Delete
                        </Button>
                      )}
                    </Stack>
                  </Stack>
                </ResourceTable.Cell>
              </ResourceTable.Row>
            ))}
          </ResourceTable.Body>
        </ResourceTable>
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
