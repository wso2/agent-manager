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

import {
  Alert,
  AlertTitle,
  Box,
  Button,
  Checkbox,
  Chip,
  Divider,
  FormControlLabel,
  Stack,
  Typography,
} from "@wso2/oxygen-ui";
import { RefreshCw, Wrench } from "@wso2/oxygen-ui-icons-react";
import { StateNotice } from "@agent-management-platform/views";
import type { MCPProxyDefinition } from "@agent-management-platform/types";
import {
  countEntries,
  entryDescription,
  entryKey,
  entryName,
  entryUri,
  LISTING_KINDS,
  type ListingKind,
  type ServerChange,
  type ServerChangeKind,
} from "../listing";

const KIND_LABEL: Record<ListingKind, string> = {
  tools: "Tools",
  resources: "Resources",
  prompts: "Prompts",
};

const ONE_OF_KIND: Record<ListingKind, string> = {
  tools: "tool",
  resources: "resource",
  prompts: "prompt",
};

const CHANGE_LABEL: Record<ServerChangeKind, string> = {
  new: "New",
  changed: "Changed",
  removed: "Removed",
};

const CHANGE_COLOR: Record<ServerChangeKind, "success" | "info" | "error"> = {
  new: "success",
  changed: "info",
  removed: "error",
};

interface ListingToolsTabProps {
  definition: MCPProxyDefinition;
  onChange: (next: MCPProxyDefinition) => void;
  /**
   * What the MCP server offered when the listing was last synced with it: the entries
   * to choose from. Without it (the read-only published view) the listing's own
   * entries are shown.
   */
  syncedDefinition?: MCPProxyDefinition;
  /** What the MCP server offers now, to mark entries it no longer offers. */
  serverDefinition?: MCPProxyDefinition;
  /** What changed on the server since the sync; shown until the user syncs. */
  changes: ServerChange[];
  /** The server offers an entirely different set: replacing, not syncing, is offered. */
  newEntrySet: boolean;
  /** Takes the server's changes into the listing (new entries ticked). */
  onSync: () => void;
  /** Asks, then replaces the listing's entries with everything the server offers. */
  onReplace: () => void;
  /** Lists everything the server offers, for a listing that lists nothing. */
  onLoadFromServer: () => void;
  /** The MCP server couldn't be read, so its tools can't be compared or loaded. */
  serverUnreadable?: boolean;
  disabled: boolean;
}

type Row = {
  entry: Record<string, unknown>;
  name: string;
  selected: boolean;
  onServer: boolean;
};

/**
 * The rows of one kind: the entries the listing was synced with, in that order, then
 * listed entries it doesn't have. Entries the server offered since show only among the
 * changes until the user syncs.
 */
function rowsOf(
  kind: ListingKind,
  definition: MCPProxyDefinition,
  syncedDefinition: MCPProxyDefinition | undefined,
  serverDefinition: MCPProxyDefinition | undefined,
): Row[] {
  const listed = definition[kind] ?? [];
  const keyOf = (entry: Record<string, unknown>) => entryKey(kind, entry);
  const served = new Set((serverDefinition?.[kind] ?? []).map(keyOf));
  const onServer = (key: string) => !serverDefinition || served.has(key);
  if (!syncedDefinition) {
    return listed.map((entry) => ({
      entry,
      name: entryName(entry),
      selected: true,
      onServer: true,
    }));
  }
  const listedByKey = new Map(listed.map((entry) => [keyOf(entry), entry]));
  const known = syncedDefinition[kind] ?? [];
  const knownKeys = new Set(known.map(keyOf));
  return [
    ...known.map((entry) => {
      const key = keyOf(entry);
      // A listed entry keeps its own text until the listing is synced again.
      return {
        entry: listedByKey.get(key) ?? entry,
        name: entryName(entry),
        selected: listedByKey.has(key),
        onServer: onServer(key),
      };
    }),
    ...listed
      .filter((entry) => !knownKeys.has(keyOf(entry)))
      .map((entry) => ({
        entry,
        name: entryName(entry),
        selected: true,
        onServer: onServer(keyOf(entry)),
      })),
  ];
}

/**
 * The tools, resources and prompts the listing shows, chosen from what the MCP
 * server serves: one checkbox each, "select all" per kind. Entries the listing
 * has but the server no longer serves are marked; unticking one drops it.
 */
export function ListingToolsTab({
  definition,
  onChange,
  syncedDefinition,
  serverDefinition,
  changes,
  newEntrySet,
  onSync,
  onReplace,
  onLoadFromServer,
  serverUnreadable = false,
  disabled,
}: ListingToolsTabProps) {
  const selectable = !!syncedDefinition;
  const setKind = (kind: ListingKind, rows: Row[]) =>
    onChange({
      ...definition,
      [kind]: rows.filter((r) => r.selected).map((r) => r.entry),
    });

  const loadButton = (
    <Button
      variant="outlined"
      size="small"
      startIcon={<RefreshCw size={16} />}
      onClick={onLoadFromServer}
      disabled={disabled}
    >
      Load from the MCP server
    </Button>
  );

  const kinds = LISTING_KINDS.map((kind) => ({
    kind,
    rows: rowsOf(kind, definition, syncedDefinition, serverDefinition),
  })).filter(({ rows }) => rows.length > 0);

  return (
    <Stack spacing={2}>
      {selectable && (
        <Typography variant="body2" color="text.secondary">
          Choose the tools, resources and prompts of this MCP server to list on
          the AI Hub.
        </Typography>
      )}
      {serverUnreadable && (
        <Alert severity="warning">
          {"The MCP server's tools couldn't be read, so changes on it can't be shown. "}
          Check that you can view the MCP server, or try again later.
        </Alert>
      )}
      {newEntrySet ? (
        <Alert
          severity="warning"
          action={
            <Button
              size="small"
              startIcon={<RefreshCw size={14} />}
              onClick={onReplace}
              disabled={disabled}
            >
              Replace…
            </Button>
          }
        >
          <AlertTitle>The MCP server offers a completely different set</AlertTitle>
          None of its tools, resources or prompts are the ones this listing was made
          from, for example after its endpoint changed. Replace the listing&apos;s with
          them?
        </Alert>
      ) : (
        changes.length > 0 && (
          <Alert
            severity="info"
            action={
              <Button
                size="small"
                startIcon={<RefreshCw size={14} />}
                onClick={onSync}
                disabled={disabled}
              >
                Sync
              </Button>
            }
          >
            <AlertTitle>The MCP server changed since this listing was synced</AlertTitle>
            <Typography variant="body2" sx={{ mb: 1 }}>
              Sync adds the new ones (ticked), updates the changed ones and drops the
              removed ones. What you left out stays out.
            </Typography>
            <Stack direction="row" useFlexGap spacing={0.5} sx={{ flexWrap: "wrap" }}>
              {changes.map((c, i) => (
                <Chip
                  key={`${c.change}-${c.kind}-${c.name}-${i}`}
                  size="small"
                  variant="outlined"
                  color={CHANGE_COLOR[c.change]}
                  label={`${CHANGE_LABEL[c.change]} ${ONE_OF_KIND[c.kind]}: ${c.name}`}
                />
              ))}
            </Stack>
          </Alert>
        )
      )}
      {kinds.length === 0 ? (
        <StateNotice
          icon={Wrench}
          compact
          contained={false}
          tone="warning"
          title="Nothing to list"
          description={`A listing needs at least one tool, resource or prompt.${
            serverUnreadable ? "" : " Load them from the MCP server."
          }`}
          actions={changes.length > 0 || serverUnreadable ? undefined : loadButton}
        />
      ) : (
        <>
          {selectable && countEntries(definition) === 0 && (
            <Alert severity="warning">
              Select at least one tool, resource or prompt to publish.
            </Alert>
          )}
          {kinds.map(({ kind, rows }) => {
            const selected = rows.filter((r) => r.selected).length;
            // Select all works on what the server still offers, so its state follows those.
            const offered = rows.filter((r) => r.onServer);
            const toggled = offered.length > 0 ? offered : rows;
            const allTicked = toggled.every((r) => r.selected);
            return (
              <Box key={kind}>
                <Stack
                  direction="row"
                  spacing={1}
                  alignItems="center"
                  useFlexGap
                  sx={{ mb: 1, flexWrap: "wrap" }}
                >
                  {selectable ? (
                    <FormControlLabel
                      sx={{ mr: 0 }}
                      control={
                        <Checkbox
                          size="small"
                          checked={allTicked}
                          indeterminate={!allTicked && selected > 0}
                          disabled={disabled}
                          onChange={(e) =>
                            setKind(
                              kind,
                              rows
                                // Select all ticks the server's entries and leaves entries
                                // it no longer serves as they are; clearing drops them all.
                                .filter((r) => r.onServer || (e.target.checked && r.selected))
                                .map((r) => ({
                                  ...r,
                                  selected: r.onServer ? e.target.checked : r.selected,
                                })),
                            )
                          }
                          slotProps={{
                            input: {
                              "aria-label": `Select all ${KIND_LABEL[kind].toLowerCase()}`,
                            },
                          }}
                        />
                      }
                      label={
                        <Typography variant="subtitle2">
                          {KIND_LABEL[kind]}
                        </Typography>
                      }
                    />
                  ) : (
                    <Typography variant="subtitle2">
                      {KIND_LABEL[kind]}
                    </Typography>
                  )}
                  <Chip
                    size="small"
                    variant="outlined"
                    label={
                      selectable
                        ? `Selected: ${selected} of ${rows.length}`
                        : rows.length
                    }
                  />
                </Stack>
                <Stack
                  divider={<Divider flexItem />}
                  sx={{ border: 1, borderColor: "divider", borderRadius: 1 }}
                >
                  {rows.map((row, index) => {
                    const description = entryDescription(row.entry);
                    // Two resources can share a name; the URI tells them apart.
                    const uri = kind === "resources" ? entryUri(row.entry) : "";
                    return (
                      <Stack
                        key={`${row.name}-${index}`}
                        direction="row"
                        spacing={1}
                        alignItems="center"
                        sx={{ px: selectable ? 1 : 2, py: 1 }}
                      >
                        {selectable && (
                          <Checkbox
                            size="small"
                            checked={row.selected}
                            disabled={disabled}
                            onChange={(e) =>
                              setKind(
                                kind,
                                rows.map((r, i) =>
                                  i === index
                                    ? { ...r, selected: e.target.checked }
                                    : r,
                                ),
                              )
                            }
                            slotProps={{
                              input: {
                                "aria-label": `List ${row.name || "this entry"}`,
                              },
                            }}
                          />
                        )}
                        <Box sx={{ minWidth: 0, flex: 1 }}>
                          <Stack
                            direction="row"
                            spacing={1}
                            alignItems="center"
                            useFlexGap
                            sx={{ flexWrap: "wrap" }}
                          >
                            <Typography
                              variant="body2"
                              sx={{ fontWeight: 500, wordBreak: "break-all" }}
                            >
                              {row.name || "(no name)"}
                            </Typography>
                            {!row.onServer && (
                              <Chip
                                size="small"
                                color="warning"
                                variant="outlined"
                                label="Not on this MCP server"
                              />
                            )}
                          </Stack>
                          {uri && uri !== row.name && (
                            <Typography
                              variant="caption"
                              color="text.secondary"
                              display="block"
                              sx={{ overflowWrap: "anywhere" }}
                            >
                              {uri}
                            </Typography>
                          )}
                          {description && (
                            <Typography
                              variant="caption"
                              color="text.secondary"
                              sx={{
                                display: "-webkit-box",
                                WebkitLineClamp: 2,
                                WebkitBoxOrient: "vertical",
                                overflow: "hidden",
                              }}
                            >
                              {description}
                            </Typography>
                          )}
                        </Box>
                      </Stack>
                    );
                  })}
                </Stack>
              </Box>
            );
          })}
        </>
      )}
    </Stack>
  );
}
