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

import { useState } from "react";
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
  useRotateWebhookSecret,
  useWebhookSecret,
} from "@agent-management-platform/api-client";
import { useFeatureAccess } from "@agent-management-platform/feature-management";
import {
  CodeBlock,
  formatRelativeTime,
  useConfirmationDialog,
} from "@agent-management-platform/shared-component";
import { TextInput } from "@agent-management-platform/views";
import type { WebhookSecret } from "@agent-management-platform/types";
import { webhookTargetUrl } from "./apiPortalSetup";

export interface PortalEventsProps {
  orgId?: string;
  /** The portal registration's id (UUID): the webhook secret's id, so a later portal with
   * the same handle never picks up this one's secret. */
  portalId: string;
  portalName: string;
  /** The portal organization's handle, shown as the example reference (a portal's default one). */
  portalOrgHandle?: string;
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

/**
 * Portal events, as Step 3 of the API Control Plane's setup (wso2/api-platform#4338):
 * issue the portal's webhook secret here (the AI Hub's /webhook-secrets, named by the
 * portal's id), then add the webhook in the portal by hand. Nothing here writes
 * to the portal.
 */
export function PortalEvents({
  orgId,
  portalId,
  portalName,
  portalOrgHandle,
}: PortalEventsProps) {
  const canRead = useFeatureAccess("webhook_secret_read");
  const canCreate = useFeatureAccess("webhook_secret_create");
  const canRotate = useFeatureAccess("webhook_secret_rotate");
  const canDelete = useFeatureAccess("webhook_secret_delete");
  const secretQuery = useWebhookSecret({ orgName: orgId, secretId: portalId }, canRead);
  const create = useCreateWebhookSecret();
  const rotate = useRotateWebhookSecret();
  const removeVersion = useDeleteWebhookSecretVersion();
  const removeSecret = useDeleteWebhookSecret();
  const { addConfirmation } = useConfirmationDialog();
  // The value lives in component state only: shown once, right after it is issued,
  // and gone when the page is left.
  const [issued, setIssued] = useState<string>();
  // The org.ref_id the portal sends (its organization's control plane reference). The
  // receiver accepts it besides this organization's id; it is set when the secret is made.
  const [orgRef, setOrgRef] = useState("");

  if (!canRead) {
    return <Alert severity="info">You need permission to view webhook secrets.</Alert>;
  }

  const busy =
    create.isPending || rotate.isPending || removeVersion.isPending || removeSecret.isPending;
  const existing = secretQuery.data ?? undefined;
  const onIssued = (s: WebhookSecret) => setIssued(s.secret);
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
      // The value shown above may be the version just deleted: don't keep offering it.
      onConfirm: () =>
        removeVersion.mutate(
          { orgName: orgId, secretId: portalId, version },
          { onSuccess: () => setIssued(undefined) },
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
          { orgName: orgId, secretId: portalId },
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
        rotate.mutate({ orgName: orgId, secretId: portalId }, { onSuccess: onIssued })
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
        <Typography variant="caption" color="text.secondary">
          {existing.orgRef ? (
            <>
              Accepts events for this organization&apos;s ID or <code>{existing.orgRef}</code>.
            </>
          ) : (
            <>Accepts events for this organization&apos;s ID.</>
          )}
        </Typography>
      </Stack>
    );
  } else {
    secretStep = (
      <Stack spacing={1.5} alignItems="flex-start">
        {canCreate && (
          <Stack sx={{ width: "100%", maxWidth: 420 }}>
            <TextInput
              label="Portal reference (optional)"
              placeholder={`e.g. ${portalOrgHandle || "default"}`}
              value={orgRef}
              onChange={(e: React.ChangeEvent<HTMLInputElement>) => setOrgRef(e.target.value)}
              helperText="Only if the portal's Control plane reference isn't this organization's ID."
              disabled={busy}
            />
          </Stack>
        )}
        {canCreate && (
          <Button
            size="small"
            variant="outlined"
            startIcon={<KeyRound size={14} />}
            disabled={busy}
            onClick={() =>
              create.mutate(
                {
                  id: portalId,
                  name: portalName,
                  ...(orgRef.trim() ? { orgRef: orgRef.trim() } : {}),
                },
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
            <CodeBlock code={issued} language="text" fieldId="webhook-secret" />
          </>
        )}
        {secretStep}
      </Step>
      <Step n={2} title="In the portal, add a webhook">
        <Typography variant="body2" color="text.secondary">
          Settings → Webhooks → Add webhook. Use this target URL and the secret, with the
          subscription plan and subscription events.
        </Typography>
        <CodeBlock code={webhookTargetUrl()} language="text" fieldId="webhook-target-url" />
        <Typography variant="caption" color="text.secondary">
          Replace <code>{"<agent-manager-internal-url>"}</code> with this control plane&apos;s
          internal address as the portal reaches it.
        </Typography>
      </Step>
    </Stack>
  );
}
