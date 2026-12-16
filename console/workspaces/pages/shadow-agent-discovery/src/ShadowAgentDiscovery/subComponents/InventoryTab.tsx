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

import { useEffect, useRef, useState } from "react";
import { Alert, Button, Stack, Typography } from "@wso2/oxygen-ui";
import {
  useCreateShadowConnection,
  useRefreshShadowConnections,
  useUploadShadowInventory,
} from "@agent-management-platform/api-client";
import { formatRelativeTime } from "@agent-management-platform/shared-component";
import type {
  ShadowConnectionResponse,
  ShadowInventoryField,
  ShadowInventoryUploadResponse,
} from "@agent-management-platform/types";
import { CUSTOM_PLATFORM } from "../shadowUi";
import {
  InventoryFilePanel,
  inventoryUploadErrorMessage,
  useInventoryFile,
} from "./InventoryFilePanel";
import { BusyWaitStatus, BusyWaitStopped, useBusyRetry } from "./BusyRetry";

/** The name of the inventory source the first upload creates. */
export const INVENTORY_SOURCE_NAME = "Your inventory";

/** When the source last changed: its last upload, else when it was created. */
function uploadedOrCreated(c: ShadowConnectionResponse): number {
  return Date.parse(c.lastUploadAt ?? c.createdAt) || 0;
}

/**
 * The inventory source uploads go to: the one with the newest upload, or, when none has
 * one, the newest created. Undefined when the org has none.
 */
export function newestInventorySource(
  sources: ShadowConnectionResponse[],
): ShadowConnectionResponse | undefined {
  return [...sources].sort(
    (a, b) =>
      Number(!!b.lastUploadAt) - Number(!!a.lastUploadAt) ||
      uploadedOrCreated(b) - uploadedOrCreated(a),
  )[0];
}

/** "Your inventory", or "Your inventory 2" and so on when a source already has the name. */
export function freeInventoryName(connections: ShadowConnectionResponse[]): string {
  const taken = new Set(connections.map((c) => c.name.trim().toLowerCase()));
  let name = INVENTORY_SOURCE_NAME;
  for (let i = 2; taken.has(name.toLowerCase()); i++) name = `${INVENTORY_SOURCE_NAME} ${i}`;
  return name;
}

/** Why the inventory source the first upload needs could not be created, in plain words. */
function inventorySourceErrorMessage(e: unknown): string {
  switch ((e as { status?: number } | null)?.status) {
    case 409:
      return "A source with the same name was added at the same time. Try again.";
    case 403:
      return "You don't have permission to add an inventory source.";
    default:
      return "The file was not uploaded: its inventory source could not be created. Try again.";
  }
}

/**
 * The Inventory sub-tab of the Sources tab: upload a file that lists your agents and see
 * what it gave. Files go to one inventory source, created by the first upload. When an org
 * has more than one (from when each inventory was a source of its own), files go to the one
 * with the newest upload.
 */
export function InventoryTab({
  orgName,
  canManage,
  sources,
  connections,
  fields,
}: {
  orgName: string | undefined;
  canManage: boolean;
  /** The org's Bring your own inventory sources. */
  sources: ShadowConnectionResponse[];
  /** Every source of the org: a new inventory source needs a name none of them has. */
  connections: ShadowConnectionResponse[];
  fields: ShadowInventoryField[];
}) {
  // The tab reports the outcome itself: no "Source created" notice for the hidden source.
  const create = useCreateShadowConnection(orgName, { silent: true });
  const upload = useUploadShadowInventory(orgName);
  const retry = useBusyRetry();
  const refreshConnections = useRefreshShadowConnections(orgName);
  const state = useInventoryFile();
  const [result, setResult] = useState<ShadowInventoryUploadResponse | null>(null);
  const [error, setError] = useState<string | null>(null);
  const target = newestInventorySource(sources);
  // The source this tab created, until the list shows it: an upload that failed right
  // after the create goes to it again, not to a second new source.
  const [createdId, setCreatedId] = useState<string | null>(null);
  useEffect(() => {
    if (target) setCreatedId(null);
  }, [target]);
  // Set while the list refreshes after a stale target, so Upload waits for the new list.
  const [refreshing, setRefreshing] = useState(false);
  const uploading = create.isPending || upload.isPending;
  const busy = uploading || refreshing || !!retry.waiting;
  // Set from the click until the upload ends, so a quick second click sends nothing.
  const inFlight = useRef(false);

  // The list was stale (the source is gone, or another tab just added one): refresh it and
  // forget the created source, so the next Upload goes to what the refreshed list shows.
  // Upload stays disabled until the list is back; the chosen file is kept for the retry.
  const recover = () => {
    setCreatedId(null);
    setRefreshing(true);
    void refreshConnections().finally(() => {
      inFlight.current = false;
      setRefreshing(false);
    });
  };

  // While Agent Manager is busy, the same file is sent again after a wait.
  const send = (connectionId: string, file: File) =>
    void retry
      .run(
        () =>
          new Promise<ShadowInventoryUploadResponse>((resolve, reject) =>
            upload.mutate({ connectionId, file }, { onSuccess: resolve, onError: reject }),
          ),
      )
      .then(
        (r) => {
          inFlight.current = false;
          setResult(r);
          // The variables hold the whole file.
          upload.reset();
        },
        (e) => {
          if (e instanceof BusyWaitStopped) {
            // Stopped waiting: the file stays chosen for a later upload.
            inFlight.current = false;
            return;
          }
          if ((e as { status?: number } | null)?.status === 404) recover();
          else inFlight.current = false;
          setError(inventoryUploadErrorMessage(e));
        },
      );

  const submit = () => {
    const file = state.file;
    if (!file || busy || inFlight.current) return;
    inFlight.current = true;
    setError(null);
    const id = target?.id ?? createdId;
    if (id) {
      send(id, file);
      return;
    }
    create.mutate(
      {
        name: freeInventoryName(connections),
        provider: CUSTOM_PLATFORM,
        endpoints: {},
        settings: {},
      },
      {
        onSuccess: (c) => {
          setCreatedId(c.id);
          send(c.id, file);
        },
        onError: (e) => {
          if ((e as { status?: number } | null)?.status === 409) recover();
          else inFlight.current = false;
          setError(inventorySourceErrorMessage(e));
        },
      },
    );
  };

  const again = () => {
    state.reset();
    setResult(null);
    setError(null);
  };

  return (
    <Stack spacing={2.5}>
      <Stack spacing={0.5}>
        <Typography variant="body2" color="text.secondary">
          Agents from the files you upload, in the Agent Manager format (JSON, CSV or Excel).
        </Typography>
        {target?.lastUploadAt && (
          <Typography variant="body2" color="text.secondary">
            Last upload: {formatRelativeTime(target.lastUploadAt)}
          </Typography>
        )}
      </Stack>
      {canManage ? (
        <Stack spacing={1.5}>
          <InventoryFilePanel
            orgName={orgName}
            fields={fields}
            state={state}
            result={result}
            error={error}
            status={
              retry.waiting && <BusyWaitStatus waiting={retry.waiting} onStop={retry.stop} />
            }
            disabled={busy || !!result}
          />
          <Stack direction="row" spacing={1.5}>
            {result ? (
              <Button variant="outlined" onClick={again}>
                Upload another file
              </Button>
            ) : (
              <Button variant="contained" onClick={submit} disabled={!state.file || busy}>
                {uploading ? "Uploading…" : "Upload"}
              </Button>
            )}
          </Stack>
        </Stack>
      ) : (
        <Alert severity="info">
          You need permission to manage Shadow Agent Discovery to upload an inventory file.
        </Alert>
      )}
    </Stack>
  );
}

export default InventoryTab;
