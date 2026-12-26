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

import {
  Box,
  Button,
  Card,
  Chip,
  CircularProgress,
  Grid,
  IconButton,
  Stack,
  Tooltip,
  Typography,
} from "@wso2/oxygen-ui";
import { Copy, Edit, Trash } from "@wso2/oxygen-ui-icons-react";
import { generatePath, useLocation, useNavigate, useParams } from "react-router-dom";
import { useGetKeyManager, useGetSettings } from "@agent-management-platform/api-client";
import { copyToClipboard } from "@agent-management-platform/shared-component";
import { useKeyManagerFeatures } from "@agent-management-platform/feature-management";
import {
  CreatedMetadata,
  LoadErrorNotice,
  PageLayout,
  returnToState,
  useSnackBar,
} from "@agent-management-platform/views";
import { absoluteRouteMap, type KeyManager } from "@agent-management-platform/types";
import { AUTH_METHODS, typeLabel } from "../form/keyManagerForm";
import { useConfirmDeleteKeyManager } from "../hooks/useConfirmDeleteKeyManager";

const keyManagerRoutes = absoluteRouteMap.children.org.children.keyManagers;

interface DetailProps {
  label: string;
  value: string;
  /** Monospace, with a copy button. */
  copyable?: boolean;
}

function Detail({ label, value, copyable }: DetailProps) {
  const { pushSnackBar } = useSnackBar();
  const copy = () =>
    void copyToClipboard(value).then((copied) =>
      pushSnackBar(
        copied
          ? { message: `${label} copied to clipboard`, type: "success" }
          : { message: `Failed to copy ${label.toLowerCase()}`, type: "error" },
      ),
    );
  return (
    <Card variant="outlined" sx={{ p: 2, height: "100%" }}>
      <Stack spacing={0.5}>
        <Typography variant="caption" color="text.secondary" sx={{ fontWeight: 500 }}>
          {label}
        </Typography>
        <Stack direction="row" alignItems="center" spacing={0.5}>
          <Typography
            variant="body2"
            sx={{ fontFamily: copyable ? "monospace" : undefined, wordBreak: "break-all" }}
          >
            {value}
          </Typography>
          {copyable && (
            <Tooltip title={`Copy ${label.toLowerCase()}`}>
              <IconButton size="small" aria-label={`Copy ${label.toLowerCase()}`} onClick={copy}>
                <Copy size={14} />
              </IconButton>
            </Tooltip>
          )}
        </Stack>
      </Stack>
    </Card>
  );
}

/** The platform's credential for registering applications, without the secret. */
function authSummary(km: KeyManager): string {
  const p = km.provisioning;
  if (!p) return "";
  const method = AUTH_METHODS.find((m) => m.value === p.auth.method)?.label ?? p.auth.method;
  const who = p.auth.clientId ?? p.auth.username ?? p.auth.headerName;
  return who ? `${method} · ${who}` : method;
}

function Details({
  km,
  grantLabels,
}: {
  km: KeyManager;
  grantLabels: Map<string, string>;
}) {
  const p = km.provisioning;
  const half = { xs: 12, md: 6 } as const;
  const grants = p?.supportedGrantTypes?.length
    ? p.supportedGrantTypes.map((g) => grantLabels.get(g) ?? g).join(", ")
    : "Every grant type this key manager supports";
  return (
    <Grid container spacing={2}>
      {km.description && (
        <Grid size={12}>
          <Detail label="Description" value={km.description} />
        </Grid>
      )}
      <Grid size={half}>
        <Detail label="Token Endpoint" value={km.tokenEndpoint} copyable />
      </Grid>
      <Grid size={half}>
        <Detail
          label="OAuth2 Clients"
          value={p ? "Managed in the platform" : "Managed in the identity server"}
        />
      </Grid>
      {p && km.authorizationEndpoint && (
        <Grid size={half}>
          <Detail label="Authorization Endpoint" value={km.authorizationEndpoint} copyable />
        </Grid>
      )}
      {km.issuer && (
        <Grid size={half}>
          <Detail label="Issuer" value={km.issuer} copyable />
        </Grid>
      )}
      {km.jwksUri && (
        <>
          <Grid size={half}>
            <Detail label="JWKS URI" value={km.jwksUri} copyable />
          </Grid>
          <Grid size={half}>
            <Detail
              label="JWKS TLS Verification"
              value={km.jwksSkipTlsVerify ? "Skipped (not secure)" : "Verified"}
            />
          </Grid>
        </>
      )}
      {p && (
        <>
          <Grid size={half}>
            <Detail label="Grant Types Developers Can Use" value={grants} />
          </Grid>
          <Grid size={half}>
            <Detail label="Registration Endpoint" value={p.registrationEndpoint} copyable />
          </Grid>
          <Grid size={half}>
            <Detail label="Platform Credential" value={authSummary(km)} />
          </Grid>
          {!!p.auth.scopes?.length && (
            <Grid size={half}>
              <Detail label="Scopes" value={p.auth.scopes.join(" ")} />
            </Grid>
          )}
          {p.auth.resource && (
            <Grid size={half}>
              <Detail label="Resource Indicator" value={p.auth.resource} copyable />
            </Grid>
          )}
        </>
      )}
    </Grid>
  );
}

/** Deleting is the one destructive action, so it sits apart at the bottom of the page. */
function DangerZone({ onDelete }: { onDelete: () => void }) {
  return (
    <Card variant="outlined" sx={{ p: 2, borderColor: "error.main" }}>
      <Stack
        direction={{ xs: "column", sm: "row" }}
        spacing={2}
        alignItems={{ sm: "center" }}
        justifyContent="space-between"
      >
        <Stack spacing={0.5}>
          <Typography variant="subtitle2">Delete This Key Manager</Typography>
          <Typography variant="body2" color="text.secondary">
            Its OAuth2 clients must be deleted first.
          </Typography>
        </Stack>
        <Button
          variant="outlined"
          color="error"
          size="small"
          startIcon={<Trash size={14} />}
          onClick={onDelete}
          sx={{ alignSelf: { xs: "flex-start", sm: "center" }, flexShrink: 0 }}
        >
          Delete
        </Button>
      </Stack>
    </Card>
  );
}

/**
 * A key manager's page (`key-managers/view/:keyManagerId`): settings, Edit,
 * Delete.
 */
export function ViewKeyManager() {
  const { orgId = "", keyManagerId = "" } = useParams<{ orgId: string; keyManagerId: string }>();
  const navigate = useNavigate();
  const location = useLocation();
  const { canUpdate, canDelete } = useKeyManagerFeatures();
  const listPath = generatePath(keyManagerRoutes.path, { orgId });
  const km = useGetKeyManager({ orgName: orgId, keyManagerName: keyManagerId });
  // Only labels the type; without it the chip shows the type itself.
  const types = useGetSettings({ orgName: orgId }, { silent: true }).data?.keyManagerConfiguration;
  const grantLabels = new Map(
    (types ?? []).flatMap((p) => p.grantTypes.map((g) => [g.value, g.label] as const)),
  );
  const confirmDelete = useConfirmDeleteKeyManager(orgId, () =>
    navigate(listPath, { replace: true }),
  );
  const data = km.data;

  return (
    <PageLayout
      title={data?.displayName ?? "Key Manager"}
      backHref={listPath}
      backLabel="Back to key managers"
      isLoading={km.isLoading}
      titleTail={
        data ? (
          <Stack direction="row" spacing={1} sx={{ ml: 1 }}>
            <Chip
              label={typeLabel(data.type, types)}
              size="small"
              variant="outlined"
            />
          </Stack>
        ) : undefined
      }
      meta={<CreatedMetadata createdAt={data?.createdAt} />}
      actions={
        data && canUpdate ? (
          <Button
            variant="contained"
            size="small"
            startIcon={<Edit size={16} />}
            onClick={() =>
              navigate(
                generatePath(keyManagerRoutes.children.view.children.edit.path, {
                  orgId,
                  keyManagerId,
                }),
                { state: returnToState(location) },
              )
            }
          >
            Edit key manager
          </Button>
        ) : undefined
      }
    >
      {data ? (
        <Stack spacing={3}>
          <Details km={data} grantLabels={grantLabels} />
          {canDelete && <DangerZone onDelete={() => confirmDelete(data)} />}
        </Stack>
      ) : km.isLoading ? (
        <Box display="flex" justifyContent="center" alignItems="center" minHeight={240}>
          <CircularProgress aria-label="Loading key manager" />
        </Box>
      ) : (
        <LoadErrorNotice
          entityLabel="key manager"
          error={km.error}
          onRetry={() => void km.refetch()}
          backHref={listPath}
          backLabel="Back to key managers"
        />
      )}
    </PageLayout>
  );
}

export default ViewKeyManager;
