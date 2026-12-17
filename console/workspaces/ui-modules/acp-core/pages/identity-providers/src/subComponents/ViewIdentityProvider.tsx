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
import { useGetIdentityProvider, useGetSettings } from "@agent-management-platform/api-client";
import { copyToClipboard } from "@agent-management-platform/shared-component";
import { useIdentityProviderFeatures } from "@agent-management-platform/feature-management";
import {
  CreatedMetadata,
  LoadErrorNotice,
  PageLayout,
  returnToState,
  useSnackBar,
} from "@agent-management-platform/views";
import { absoluteRouteMap, type IdentityProvider } from "@agent-management-platform/types";
import { AUTH_METHODS, typeLabel } from "../form/identityProviderForm";
import { useConfirmDeleteIdentityProvider } from "../hooks/useConfirmDeleteIdentityProvider";

const identityProviderRoutes = absoluteRouteMap.children.org.children.idps;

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
function authSummary(idp: IdentityProvider): string {
  const p = idp.provisioning;
  if (!p) return "";
  const method = AUTH_METHODS.find((m) => m.value === p.authMethod)?.label ?? p.authMethod;
  const who = p.clientId ?? p.username ?? p.headerName;
  return who ? `${method} · ${who}` : method;
}

function Details({
  idp,
  grantLabels,
}: {
  idp: IdentityProvider;
  grantLabels: Map<string, string>;
}) {
  const p = idp.provisioning;
  const half = { xs: 12, md: 6 } as const;
  const grants = p?.supportedGrantTypes.length
    ? p.supportedGrantTypes.map((g) => grantLabels.get(g) ?? g).join(", ")
    : "Every grant type this identity provider supports";
  return (
    <Grid container spacing={2}>
      {idp.description && (
        <Grid size={12}>
          <Detail label="Description" value={idp.description} />
        </Grid>
      )}
      <Grid size={half}>
        <Detail label="Token Endpoint" value={idp.tokenEndpoint} copyable />
      </Grid>
      <Grid size={half}>
        <Detail
          label="OAuth2 Clients"
          value={p ? "Managed in the platform" : "Managed in the identity server"}
        />
      </Grid>
      {p && idp.authorizationEndpoint && (
        <Grid size={half}>
          <Detail label="Authorization Endpoint" value={idp.authorizationEndpoint} copyable />
        </Grid>
      )}
      {idp.issuer && (
        <Grid size={half}>
          <Detail label="Issuer" value={idp.issuer} copyable />
        </Grid>
      )}
      {idp.agentId?.enabled && (
        <>
          <Grid size={half}>
            <Detail label="Agent Identity" value="Agents take their identity from this identity provider" />
          </Grid>
          <Grid size={half}>
            <Detail label="Claims That Identify an Agent" value={(idp.agentId.claims ?? []).join(", ")} />
          </Grid>
        </>
      )}
      {idp.jwksUri && (
        <>
          <Grid size={half}>
            <Detail label="JWKS URI" value={idp.jwksUri} copyable />
          </Grid>
          <Grid size={half}>
            <Detail
              label="JWKS TLS Verification"
              value={idp.jwksSkipTlsVerify ? "Skipped" : "Verified"}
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
            <Detail label="Platform Credential" value={authSummary(idp)} />
          </Grid>
          {!!p.scopes?.length && (
            <Grid size={half}>
              <Detail label="Scopes" value={p.scopes.join(" ")} />
            </Grid>
          )}
          {p.resource && (
            <Grid size={half}>
              <Detail label="Resource Indicator" value={p.resource} copyable />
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
          <Typography variant="subtitle2">Delete This Identity Provider</Typography>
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
 * An identity provider's page (`identity-providers/view/:identityProviderId`): settings, Edit,
 * Delete.
 */
export function ViewIdentityProvider() {
  const { orgId = "", identityProviderId = "" } = useParams<{ orgId: string; identityProviderId: string }>();
  const navigate = useNavigate();
  const location = useLocation();
  const { canUpdate, canDelete } = useIdentityProviderFeatures();
  const listPath = generatePath(identityProviderRoutes.path, { orgId });
  const idp = useGetIdentityProvider({ orgName: orgId, identityProviderId });
  // Only labels the type; without it the chip shows the type itself.
  const types = useGetSettings({ silent: true }).data?.identityProviderConfiguration;
  const grantLabels = new Map(
    (types ?? []).flatMap((p) => p.grantTypes.map((g) => [g.value, g.label] as const)),
  );
  const confirmDelete = useConfirmDeleteIdentityProvider(orgId, () =>
    navigate(listPath, { replace: true }),
  );
  const data = idp.data;

  return (
    <PageLayout
      title={data?.displayName ?? "Identity Provider"}
      backHref={listPath}
      backLabel="Back to identity providers"
      isLoading={idp.isLoading}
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
                generatePath(identityProviderRoutes.children.view.children.edit.path, {
                  orgId,
                  identityProviderId,
                }),
                { state: returnToState(location) },
              )
            }
          >
            Edit identity provider
          </Button>
        ) : undefined
      }
    >
      {data ? (
        <Stack spacing={3}>
          <Details idp={data} grantLabels={grantLabels} />
          {canDelete && <DangerZone onDelete={() => confirmDelete(data)} />}
        </Stack>
      ) : idp.isLoading ? (
        <Box display="flex" justifyContent="center" alignItems="center" minHeight={240}>
          <CircularProgress aria-label="Loading identity provider" />
        </Box>
      ) : (
        <LoadErrorNotice
          entityLabel="identity provider"
          error={idp.error}
          onRetry={() => void idp.refetch()}
          backHref={listPath}
          backLabel="Back to identity providers"
        />
      )}
    </PageLayout>
  );
}

export default ViewIdentityProvider;
