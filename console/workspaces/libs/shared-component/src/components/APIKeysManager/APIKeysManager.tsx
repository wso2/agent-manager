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

import { useState, useEffect} from "react";
import {
  AdapterDateFns,
  Alert,
  Box,
  Button,
  Chip,
  DatePickers,
  Form,
  ListingTable,
  MenuItem,
  SearchBar,
  Skeleton,
  Stack,
  TextField,
  Typography,
} from "@wso2/oxygen-ui";
import {
  Key,
  KeyRound,
  Plus,
  Search,
  ServerCrash,
  Trash2 as DeleteIcon,
} from "@wso2/oxygen-ui-icons-react";
import { endOfDay, format } from "date-fns";
import {
  DrawerContent,
  DrawerHeader,
  DrawerWrapper,
  RESOURCE_ROW_ACTIONS,
  RESOURCE_ROW_ACTIONS_SX,
  RESOURCE_ROW_TIME,
  ResourceTable,
  StateNotice,
  TabActions,
  TextInput,
} from "@agent-management-platform/views";
import { capitalize } from "../../utils/format";
import { monospaceInputSx } from "../AgentIdentityCredentials/AgentIdentityCredentials";
import { useConfirmationDialog } from "../ConfirmationDialog/ConfirmationDialogProvider";
import { type APIKeyInfo, type SecurityConfig, INPUT_LIMITS } from "@agent-management-platform/types";
import {
  ConsoleAction,
  useTrack,
} from "@agent-management-platform/api-client";

/**
 * Returns true when API-key authentication is enabled in a resource's security
 * config. Mirrors the shape persisted by the LLM provider / MCP proxy Security
 * tabs (security.apiKey.enabled === true).
 */
export function isApiKeyAuthEnabled(security?: SecurityConfig | null): boolean {
  return security?.enabled !== false && security?.apiKey?.enabled === true;
}

/** The gateway silently drops keys whose name is shorter than this (models.MinAPIKeyNameLength). */
const MIN_API_KEY_NAME_LENGTH = 3;

/**
 * Mirrors the service's utils.GenerateHandle, which names a key from its display
 * name. An empty result is fine: the service then picks a random name.
 */
function toAPIKeyName(displayName: string): string {
  return displayName
    .replace(/[A-Z]/g, (c) => c.toLowerCase())
    .replace(/[ _-]/g, "-")
    .replace(/[^a-z0-9-]/g, "")
    .replace(/^-+|-+$/g, "");
}

export interface CreateAPIKeyInput {
  displayName: string;
  /** RFC3339 expiry timestamp. */
  expiresAt: string;
  /** The owner chosen in the drawer, when the manager holds several owners' keys. */
  ownerId?: string;
}

/** A key, and which of the manager's owners it belongs to when there are several. */
export interface ManagedAPIKey extends APIKeyInfo {
  ownerId?: string;
}

/** A resource whose keys the manager lists, such as an LLM service provider. */
export interface APIKeyOwner {
  id: string;
  label: string;
  /** Whether the user may create and revoke this owner's keys. Defaults to true. */
  manageable?: boolean;
}

export interface APIKeysManagerProps {
  /** The user-managed keys to display. */
  keys: ManagedAPIKey[] | undefined;
  isLoading: boolean;
  isError?: boolean;
  /** True while a create request is in flight. */
  isCreating: boolean;
  /** True while a revoke request is in flight. */
  isRevoking?: boolean;
  /** Empty-state copy, e.g. "Create an API key to authenticate requests to this agent." */
  emptyDescription: string;
  /** Creates a key and resolves with the one-time plaintext key (or undefined). */
  onCreate: (input: CreateAPIKeyInput) => Promise<string | undefined>;
  /** Revokes the key with the given name. */
  onRevoke: (keyName: string, key: ManagedAPIKey) => void;
  /** Hides create and revoke, for users who can't manage keys. */
  readOnly?: boolean;
  /**
   * Set when the keys belong to several resources: the table names each key's owner
   * and the create drawer asks for one.
   */
  owners?: APIKeyOwner[];
  /** What an owner is called, such as "LLM service provider". */
  ownerLabel?: string;
  /** Shows no keys as a list's empty state, as on a listing page, instead of a notice. */
  listEmptyState?: boolean;
  /** Shows a search bar over the keys with this placeholder, as on a listing page. */
  searchPlaceholder?: string;
}

/** The owner select's placeholder value, which no owner has. */
const CHOOSE_OWNER = "__choose__";

function CreateAPIKeyDrawer({
  open,
  onClose,
  isCreating,
  onCreate,
  onCreated,
  owners,
  ownerLabel,
}: {
  open: boolean;
  onClose: () => void;
  isCreating: boolean;
  onCreate: (input: CreateAPIKeyInput) => Promise<string | undefined>;
  onCreated: (key: string) => void;
  owners?: APIKeyOwner[];
  ownerLabel: string;
}) {
  const defaultExpiry = () => {
    const d = new Date();
    d.setMonth(d.getMonth() + 1);
    return d;
  };
  const [displayName, setDisplayName] = useState("");
  const [expiresAt, setExpiresAt] = useState<Date | null>(defaultExpiry);
  const [chosenOwnerId, setOwnerId] = useState("");
  // A single owner is preselected: there is nothing to choose.
  const ownerId = chosenOwnerId || (owners?.length === 1 ? owners[0].id : "");

  const trimmedDisplayName = displayName.trim();
  const isValidExpiry = !!expiresAt && !Number.isNaN(expiresAt.getTime());
  const keyNameLength = toAPIKeyName(trimmedDisplayName).length;
  const isNameTooShort = keyNameLength > 0 && keyNameLength < MIN_API_KEY_NAME_LENGTH;
  const canSubmit =
    trimmedDisplayName.length > 0 && !isNameTooShort && isValidExpiry && (!owners || !!ownerId);

  const handleClose = () => {
    setDisplayName("");
    setExpiresAt(defaultExpiry());
    setOwnerId("");
    onClose();
  };

  const handleCreate = async () => {
    if (!canSubmit || !expiresAt) return;
    // Interpret the picked date as the end of that day in the user's local time
    // zone (not UTC), so the selected calendar day is preserved regardless of
    // the user's offset. toISOString() then yields the correct RFC3339 instant.
    const expiresAtRFC3339 = endOfDay(expiresAt).toISOString();
    try {
      const key = await onCreate({
        displayName: trimmedDisplayName,
        expiresAt: expiresAtRFC3339,
        ownerId: owners ? ownerId : undefined,
      });
      if (key) onCreated(key);
      handleClose();
    } catch {
      // The error is surfaced by the mutation's notification handler; keep the
      // dialog open so the user can retry.
    }
  };

  return (
    <DrawerWrapper open={open} onClose={handleClose}>
      <DrawerHeader icon={<Key size={24} />} title="Create API Key" onClose={handleClose} />
      <DrawerContent>
        <DatePickers.LocalizationProvider dateAdapter={AdapterDateFns}>
          <Stack spacing={3}>
            <Form.Section>
              <Form.Stack spacing={2}>
                {owners && (
                  <Form.ElementWrapper label={ownerLabel} name="ownerId">
                    <TextInput
                      select
                      id="ownerId"
                      size="small"
                      fullWidth
                      value={ownerId || CHOOSE_OWNER}
                      onChange={(e) => setOwnerId(e.target.value)}
                      disabled={isCreating}
                    >
                      {/* A sentinel rather than "": MUI shows "" as a blank box. */}
                      {/* Sentence case, as menu items are; the field's label names the owner. */}
                      <MenuItem value={CHOOSE_OWNER} disabled>
                        Choose one
                      </MenuItem>
                      {owners.map((owner) => (
                        <MenuItem key={owner.id} value={owner.id}>
                          {owner.label}
                        </MenuItem>
                      ))}
                    </TextInput>
                  </Form.ElementWrapper>
                )}
                <Form.ElementWrapper label="Display name" name="displayName">
                  <TextField
                    slotProps={{ htmlInput: { maxLength: INPUT_LIMITS.NAME } }}
                    id="displayName"
                    value={displayName}
                    onChange={(e) => setDisplayName(e.target.value)}
                    fullWidth
                    size="small"
                    placeholder="production key"
                    disabled={isCreating}
                    error={isNameTooShort}
                    helperText={
                      isNameTooShort
                        ? `Use at least ${MIN_API_KEY_NAME_LENGTH} letters or digits`
                        : undefined
                    }
                  />
                </Form.ElementWrapper>
                <Form.ElementWrapper label="Expires" name="expiresAt">
                  <DatePickers.DatePicker
                    value={expiresAt}
                    onChange={(value) => setExpiresAt(value)}
                    minDate={new Date()}
                    disabled={isCreating}
                    slotProps={{
                      textField: {
                        size: "small",
                        fullWidth: true,
                        error: !isValidExpiry,
                        helperText: "Key expires at the end of the selected day",
                      },
                    }}
                  />
                </Form.ElementWrapper>
              </Form.Stack>
            </Form.Section>

            <Box display="flex" justifyContent="flex-end" gap={1}>
              <Button variant="outlined" color="inherit" onClick={handleClose} disabled={isCreating}>
                Cancel
              </Button>
              <Button
                variant="contained"
                onClick={() => void handleCreate()}
                disabled={isCreating || !canSubmit}
              >
                {isCreating ? "Creating..." : "Create"}
              </Button>
            </Box>
          </Stack>
        </DatePickers.LocalizationProvider>
      </DrawerContent>
    </DrawerWrapper>
  );
}

function NewKeyBanner({
  apiKey,
  onDismiss,
}: {
  apiKey: string;
  onDismiss: () => void;
}) {
  const { track } = useTrack();
  // A key was put on screen. Worth counting on its own — it says the
  // issue flow completed all the way to the user actually receiving the
  // secret, which the create call alone does not. The key is never reported.
  useEffect(() => {
    track(ConsoleAction.SecretRevealed, {
      secret_type: "api-key",
      surface: "issue-banner",
    });
  }, [track]);

  return (
    <Alert
      severity="info"
      onClose={onDismiss}
      sx={{ mb: 2, "& .MuiAlert-message": { flexGrow: 1 } }}
    >
      <Typography variant="subtitle2" sx={{ mb: 1 }}>
        You will only see this key once. Copy it now.
      </Typography>
      <TextInput
        size="small"
        fullWidth
        value={apiKey}
        copyable
        copyTooltipText="Copy API key"
        slotProps={{ input: { readOnly: true } }}
        sx={monospaceInputSx}
      />
    </Alert>
  );
}

/**
 * Presentational manager for an artifact's user-managed API keys: empty state,
 * create dialog (display name + expiry), one-time key banner, key list and
 * revoke. Data and mutations are supplied by the parent so the same UI can back
 * agents, LLM providers and MCP proxies without duplicating it.
 */
export function APIKeysManager({
  keys,
  isLoading,
  isError = false,
  isCreating,
  isRevoking = false,
  emptyDescription,
  onCreate,
  onRevoke,
  readOnly = false,
  owners,
  ownerLabel = "Owner",
  listEmptyState = false,
  searchPlaceholder,
}: APIKeysManagerProps) {
  const [createOpen, setCreateOpen] = useState(false);
  const [search, setSearch] = useState("");
  const [newKeyValue, setNewKeyValue] = useState<string | null>(null);
  const { addConfirmation } = useConfirmationDialog();

  if (isLoading) {
    return <Skeleton variant="rectangular" width="100%" height={200} />;
  }

  const hasKeys = !!keys && keys.length > 0;

  const ownerOf = (key: ManagedAPIKey) => owners?.find((owner) => owner.id === key.ownerId);
  const ownerName = (key: ManagedAPIKey) => ownerOf(key)?.label ?? key.ownerId ?? "";
  // With several owners, each one says whether the user may manage its keys.
  const createOwners = owners?.filter((owner) => owner.manageable !== false);
  const canCreate = !readOnly && (!createOwners || createOwners.length > 0);
  const canRevoke = (key: ManagedAPIKey) => !readOnly && ownerOf(key)?.manageable !== false;

  const term = search.trim().toLowerCase();
  const shownKeys = term
    ? (keys ?? []).filter((key) =>
        [key.displayName, key.name, ownerName(key), key.maskedApiKey]
          .join(" ")
          .toLowerCase()
          .includes(term),
      )
    : (keys ?? []);

  const handleRevoke = (key: ManagedAPIKey) => {
    addConfirmation({
      analytics: { entity: "api-key", action: "revoke" },
      title: "Revoke API Key",
      description: `Are you sure you want to revoke "${key.displayName || key.name}"? Any requests using this key will stop working immediately. This action cannot be undone.`,
      confirmButtonText: "Revoke",
      confirmButtonColor: "error",
      confirmButtonIcon: <DeleteIcon size={16} />,
      onConfirm: () => onRevoke(key.name, key),
    });
  };

  const createButton = !canCreate ? undefined : (
    <Button
      variant="contained"
      startIcon={<Plus size={16} />}
      onClick={() => setCreateOpen(true)}
    >
      Create API key
    </Button>
  );

  return (
    <Box>
      {newKeyValue && (
        <NewKeyBanner
          apiKey={newKeyValue}
          onDismiss={() => setNewKeyValue(null)}
        />
      )}

      {isError ? (
        <StateNotice
          icon={ServerCrash}
          tone="error"
          title="Couldn't load API keys"
          description="The key list failed to load. Reload the page to try again."
          actions={
            <Button variant="outlined" onClick={() => window.location.reload()}>
              Reload page
            </Button>
          }
        />
      ) : hasKeys ? (
        // The console's card listing (ResourceTable), as the other resource lists use.
        <Stack spacing={1}>
          {/* Next to the tabs in a tabbed card; above the list elsewhere. */}
          {createButton && (
            <TabActions>
              <Stack direction="row" justifyContent="flex-end">
                {createButton}
              </Stack>
            </TabActions>
          )}
          {searchPlaceholder && (
            <SearchBar
              placeholder={searchPlaceholder}
              size="small"
              width="standard"
              value={search}
              onChange={(e: React.ChangeEvent<HTMLInputElement>) => setSearch(e.target.value)}
            />
          )}
          {shownKeys.length === 0 ? (
            <ListingTable.EmptyState
              illustration={<Search size={64} />}
              title="No API keys found"
              description="Try a different keyword or clear the search filter."
            />
          ) : (
            <ResourceTable>
              <ResourceTable.Head>
                <ResourceTable.Row variant="table">
                  <ResourceTable.Cell width="25%">Name</ResourceTable.Cell>
                  {owners && <ResourceTable.Cell width="20%">{ownerLabel}</ResourceTable.Cell>}
                  <ResourceTable.Cell width="25%">Key</ResourceTable.Cell>
                  <ResourceTable.Cell width="120px">Status</ResourceTable.Cell>
                  <ResourceTable.Cell width="200px" align="right">
                    Expires
                  </ResourceTable.Cell>
                </ResourceTable.Row>
              </ResourceTable.Head>
              <ResourceTable.Body>
                {shownKeys.map((key) => (
                  <ResourceTable.Row
                    key={`${key.ownerId ?? ""}/${key.name}`}
                    hover
                    sx={canRevoke(key) ? RESOURCE_ROW_ACTIONS_SX : undefined}
                  >
                    <ResourceTable.Cell>
                      <ResourceTable.Name name={key.displayName || key.name} />
                    </ResourceTable.Cell>
                    {owners && (
                      <ResourceTable.Cell>
                        <ResourceTable.Text>{ownerName(key)}</ResourceTable.Text>
                      </ResourceTable.Cell>
                    )}
                    <ResourceTable.Cell>
                      <ResourceTable.Text>
                        <Box component="span" sx={{ fontFamily: "monospace" }}>
                          {key.maskedApiKey}
                        </Box>
                      </ResourceTable.Text>
                    </ResourceTable.Cell>
                    <ResourceTable.Cell>
                      <Chip
                        label={capitalize(key.status)}
                        size="small"
                        variant="outlined"
                        color={key.status === "active" ? "success" : "default"}
                      />
                    </ResourceTable.Cell>
                    {/* The time column, last as in the other listings, gives way to the row's
                        action on hover or focus. */}
                    <ResourceTable.Cell align="right">
                      <Stack direction="row" alignItems="center" justifyContent="flex-end">
                        <ResourceTable.Time
                          className={canRevoke(key) ? RESOURCE_ROW_TIME : undefined}
                        >
                          {key.expiresAt
                            ? format(new Date(key.expiresAt), "dd/MM/yyyy HH:mm:ss")
                            : "Never expires"}
                        </ResourceTable.Time>
                        {/* In the tab order even while hidden: tabbing to it reveals it. */}
                        {canRevoke(key) && (
                          <Box className={RESOURCE_ROW_ACTIONS}>
                            <Button
                              variant="outlined"
                              color="error"
                              size="small"
                              startIcon={<DeleteIcon size={14} />}
                              onClick={() => handleRevoke(key)}
                              disabled={isRevoking}
                              aria-label="Revoke API key"
                            >
                              Revoke
                            </Button>
                          </Box>
                        )}
                      </Stack>
                    </ResourceTable.Cell>
                  </ResourceTable.Row>
                ))}
              </ResourceTable.Body>
            </ResourceTable>
          )}
        </Stack>
      ) : listEmptyState ? (
        <ListingTable.Container disablePaper>
          <ListingTable.EmptyState
            illustration={<KeyRound size={64} />}
            title={canCreate ? "Create your first API key" : "No API keys"}
            description={canCreate ? emptyDescription : "No API keys have been created."}
            action={createButton}
          />
        </ListingTable.Container>
      ) : (
        <StateNotice
          icon={Key}
          title={canCreate ? "Create your first API key" : "No API keys"}
          description={canCreate ? emptyDescription : "No API keys have been created."}
          actions={createButton}
        />
      )}

      <CreateAPIKeyDrawer
        open={createOpen}
        onClose={() => setCreateOpen(false)}
        isCreating={isCreating}
        onCreate={onCreate}
        onCreated={(key) => setNewKeyValue(key)}
        owners={createOwners}
        ownerLabel={ownerLabel}
      />
    </Box>
  );
}

export default APIKeysManager;
