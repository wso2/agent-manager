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
  Alert,
  Button,
  IconButton,
  Skeleton,
  Stack,
  Table,
  TableBody,
  TableCell,
  TableContainer,
  TableHead,
  TableRow,
  Tooltip,
  Typography,
} from "@wso2/oxygen-ui";
import { KeyRound, RefreshCw, Trash2 } from "@wso2/oxygen-ui-icons-react";
import {
  useCreateWebhookSecret,
  useDeleteWebhookSecret,
  useDeleteWebhookSecretVersion,
  usePortalWebhookSecret,
  useRotateWebhookSecret,
} from "@agent-management-platform/api-client";
import { useFeatureAccess } from "@agent-management-platform/feature-management";
import {
  CommandBlock,
  formatRelativeTime,
  useConfirmationDialog,
} from "@agent-management-platform/shared-component";
import { globalConfig, type WebhookSecret } from "@agent-management-platform/types";
import { AGENT_MANAGER_PLACEHOLDER, webhookTargetUrl } from "../apiPortalSetup";

export interface PortalEventsProps {
  orgId?: string;
  /** The portal's id: the webhook secret's referenceId, which finds it. */
  portalId: string;
  /** The portal's handle: the id a new webhook secret gets. */
  portalHandle: string;
  /** The portal's name: the webhook secret's name. */
  portalName: string;
}

/** A numbered step: number, short title, then its content. */
function Step({
  n,
  title,
  action,
  children,
}: {
  n: number;
  title: string;
  action?: React.ReactNode;
  children?: React.ReactNode;
}) {
  return (
    <Stack direction="row" spacing={1.5}>
      <Typography variant="body2" color="text.secondary" sx={{ minWidth: 16 }}>
        {n}.
      </Typography>
      <Stack spacing={1} sx={{ minWidth: 0, flex: 1 }}>
        <Stack direction="row" alignItems="center" justifyContent="space-between" spacing={1}>
          <Typography variant="body2" fontWeight={500}>
            {title}
          </Typography>
          {action}
        </Stack>
        {children}
      </Stack>
    </Stack>
  );
}

/** A value just issued, and the version it belongs to. */
interface IssuedSecret {
  version: number;
  /** The version's hash: a secret deleted and made again elsewhere starts at v1 too. */
  hash?: string;
  value: string;
  /** When it was issued: a list read after this is the one to trust. */
  at: number;
}

/**
 * Portal events, following the API Control Plane's proposed portal setup (api-platform #4338,
 * not merged yet): issue the portal's webhook
 * secret here (the AI Hub's /webhook-secrets; id = the portal's handle, name = the
 * portal's name, referenceId = the portal's id), then add the webhook in the portal by
 * hand. The secret is found by the portal's id, so one made through /webhook-secrets for
 * anything else never shows here. Nothing here writes to the portal.
 */
export function PortalEvents({
  orgId,
  portalId,
  portalHandle,
  portalName,
}: PortalEventsProps) {
  const canRead = useFeatureAccess("webhook_secret_read");
  const canCreate = useFeatureAccess("webhook_secret_create");
  const canRotate = useFeatureAccess("webhook_secret_rotate");
  const canDelete = useFeatureAccess("webhook_secret_delete");
  const secretQuery = usePortalWebhookSecret({ orgName: orgId, portalId }, canRead);
  const create = useCreateWebhookSecret();
  const rotate = useRotateWebhookSecret();
  const removeVersion = useDeleteWebhookSecretVersion();
  const removeSecret = useDeleteWebhookSecret();
  const { addConfirmation } = useConfirmationDialog();
  // The value lives in component state only: shown once, right after it is issued,
  // and gone when the page is left.
  const [issued, setIssued] = useState<IssuedSecret>();
  // The issued version, as the server lists it. A list read before it was issued may lack it
  // (the refresh the create or rotation starts replaces any read already running). One read
  // after it that lacks it means the version, or the whole secret, was deleted elsewhere:
  // drop the stale value, and with no secret left offer "Generate" again.
  const live = Boolean(
    issued &&
      secretQuery.data?.versions.some(
        (v) => v.version === issued.version && (!issued.hash || v.hash === issued.hash),
      ),
  );
  const settled = secretQuery.isSuccess && !secretQuery.isFetching;
  const readSinceIssued = Boolean(issued && secretQuery.dataUpdatedAt > issued.at);
  useEffect(() => {
    if (issued && !live && settled && readSinceIssued) setIssued(undefined);
  }, [issued, live, settled, readSinceIssued]);
  // How the portal reaches this control plane. Not the gateways' address: a portal may
  // reach it differently, so without this setting the URL keeps a placeholder.
  const internalUrl = globalConfig?.portalControlPlaneUrl?.trim();
  const targetUrl = webhookTargetUrl(internalUrl);

  if (!canRead) {
    return <Alert severity="info">You need permission to view webhook secrets.</Alert>;
  }

  const busy =
    create.isPending || rotate.isPending || removeVersion.isPending || removeSecret.isPending;
  const existing = secretQuery.data ?? undefined;
  // The secret's own id, for rotating and deleting it.
  const secretId = existing?.id ?? portalHandle;
  // The reply lists the versions newest first: the value is the first one's.
  const onIssued = (s: WebhookSecret) =>
    setIssued(
      s.secret
        ? {
            version: s.versions[0]?.version ?? 0,
            hash: s.versions[0]?.hash,
            value: s.secret,
            at: Date.now(),
          }
        : undefined,
    );
  const confirmDelete = (version: number, masked: string) =>
    addConfirmation({
      analytics: { entity: "webhook-secret-version", action: "delete" },
      title: `Delete version ${version}?`,
      description:
        `Events signed with ${masked} will be refused from then on. Make sure ` +
        `${portalName}'s webhook already uses another version first.`,
      confirmButtonText: "Delete",
      confirmButtonColor: "error",
      confirmButtonIcon: <Trash2 size={16} />,
      // Stop offering the value shown above only if it is the version just deleted.
      onConfirm: () =>
        removeVersion.mutate(
          { orgName: orgId, secretId, version },
          {
            onSuccess: () =>
              setIssued((current) => (current?.version === version ? undefined : current)),
          },
        ),
    });

  // The API keeps at least one version, so deleting the last one deletes the secret.
  const confirmDeleteSecret = () =>
    addConfirmation({
      analytics: { entity: "webhook-secret", action: "delete" },
      title: "Delete the webhook secret?",
      description:
        `It's the only version. Events from ${portalName} will be refused until you ` +
        `generate a new secret and add it to the portal's webhook.`,
      confirmButtonText: "Delete",
      confirmButtonColor: "error",
      confirmButtonIcon: <Trash2 size={16} />,
      confirmationText: portalName,
      onConfirm: () =>
        removeSecret.mutate(
          { orgName: orgId, secretId },
          { onSuccess: () => setIssued(undefined) },
        ),
    });

  const rotateButton = existing && canRotate && (
    <Button
      size="small"
      variant="outlined"
      startIcon={<RefreshCw size={14} />}
      disabled={busy}
      onClick={() =>
        rotate.mutate({ orgName: orgId, secretId }, { onSuccess: onIssued })
      }
    >
      {rotate.isPending ? "Rotating…" : "Rotate"}
    </Button>
  );

  let secretStep: React.ReactNode;
  if (secretQuery.isLoading) {
    secretStep = <Skeleton variant="rounded" height={36} width={240} />;
  } else if (secretQuery.isError) {
    secretStep = <Alert severity="error">Couldn&apos;t load the webhook secret. Try again shortly.</Alert>;
  } else if (issued && !existing) {
    // Just issued; the secret's masked version shows once it is read back.
    secretStep = null;
  } else if (existing) {
    const several = existing.versions.length > 1;
    secretStep = (
      <Stack spacing={1} alignItems="flex-start" sx={{ width: "100%" }}>
        <TableContainer sx={{ border: 1, borderColor: "divider", borderRadius: 1 }}>
          <Table size="small">
            <TableHead>
              <TableRow>
                <TableCell>Version</TableCell>
                <TableCell>Secret</TableCell>
                <TableCell>Created</TableCell>
                <TableCell>Created by</TableCell>
                {canDelete && <TableCell align="right" />}
              </TableRow>
            </TableHead>
            <TableBody>
              {existing.versions.map((v) => (
                <TableRow key={v.version}>
                  <TableCell>v{v.version}</TableCell>
                  <TableCell sx={{ fontFamily: "monospace" }}>{v.maskedSecret}</TableCell>
                  <TableCell>{formatRelativeTime(v.createdAt)}</TableCell>
                  <TableCell>{v.createdBy || "—"}</TableCell>
                  {canDelete && (
                    <TableCell align="right">
                      <Tooltip title="Delete">
                        <span>
                          <IconButton
                            size="small"
                            color="error"
                            aria-label={`Delete version ${v.version}`}
                            disabled={busy}
                            onClick={() =>
                              several
                                ? confirmDelete(v.version, v.maskedSecret)
                                : confirmDeleteSecret()
                            }
                            sx={{ border: 1, borderColor: "divider", borderRadius: 1 }}
                          >
                            <Trash2 size={14} />
                          </IconButton>
                        </span>
                      </Tooltip>
                    </TableCell>
                  )}
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </TableContainer>
        {several && (
          <Typography variant="caption" color="text.secondary">
            All versions work. Delete the old ones once the portal uses the newest secret.
          </Typography>
        )}
      </Stack>
    );
  } else {
    secretStep = (
      <Stack spacing={1.5} alignItems="flex-start">
        {canCreate && (
          <Button
            size="small"
            variant="outlined"
            startIcon={<KeyRound size={14} />}
            disabled={busy}
            onClick={() =>
              create.mutate(
                { id: portalHandle, name: portalName, referenceId: portalId },
                { onSuccess: onIssued },
              )
            }
          >
            {create.isPending ? "Generating…" : "Generate webhook secret"}
          </Button>
        )}
      </Stack>
    );
  }

  return (
    <Stack spacing={2}>
      <Step n={1} title="Get a webhook secret" action={rotateButton || undefined}>
        {issued && (
          <>
            <Alert severity="warning">Copy it now. It won&apos;t be shown again.</Alert>
            <CommandBlock display={issued.value} language="text" copyLabel="webhook secret" analyticsId="webhook-secret" />
          </>
        )}
        {secretStep}
      </Step>
      <Step n={2} title="In the portal, add a webhook">
        <Typography variant="body2" color="text.secondary">
          Settings → Webhooks → Add webhook. Use this target URL and the secret, with the
          subscription plan and subscription events.
        </Typography>
        <CommandBlock display={targetUrl} language="text" copyLabel="target URL" analyticsId="webhook-target-url" />
        {!internalUrl && (
          <Typography variant="caption" color="text.secondary">
            Replace <code>{AGENT_MANAGER_PLACEHOLDER}</code> with this control plane&apos;s
            internal address as the portal reaches it.
          </Typography>
        )}
      </Step>
    </Stack>
  );
}
