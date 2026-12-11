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
  Box,
  Button,
  Card,
  CardContent,
  Grid,
  Skeleton,
  Stack,
  Typography,
} from "@wso2/oxygen-ui";
import { Clock, Edit, SearchX, Trash2 } from "@wso2/oxygen-ui-icons-react";
import { generatePath, Link, useNavigate, useParams } from "react-router-dom";
import { PageLayout, PageMetaItem, StateNotice } from "@agent-management-platform/views";
import {
  formatRelativeTime,
  getErrorMessage,
  useConfirmationDialog,
} from "@agent-management-platform/shared-component";
import {
  apiPortalErrorMessage,
  useDeleteAPIPortal,
  useGetAPIPortal,
} from "@agent-management-platform/api-client";
import { useFeatureAccess } from "@agent-management-platform/feature-management";
import { absoluteRouteMap, type APIPortal } from "@agent-management-platform/types";
import { ConnectPortalCard } from "./subComponents/ConnectPortalCard";
import { ConnectionStatus, useConnectionStatus } from "./subComponents/ConnectionStatus";
import { portalBrowserUrl } from "./apiPortalSetup";

function Field({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <Box sx={{ minWidth: 0 }}>
      <Typography variant="caption" color="text.secondary" display="block">
        {label}
      </Typography>
      <Typography variant="body2" sx={{ wordBreak: "break-all" }}>
        {children}
      </Typography>
    </Box>
  );
}

/** One API portal: its details, how to connect it, and delete. */
export function APIPortalDetail() {
  const { orgId, portalHandle = "" } = useParams<{ orgId: string; portalHandle: string }>();
  const navigate = useNavigate();
  const canUpdate = useFeatureAccess("api_portal_update");
  const canDelete = useFeatureAccess("api_portal_delete");
  const portalNode = absoluteRouteMap.children.org.children.apiPortals;
  const listPath = generatePath(portalNode.path, { orgId });
  const editPath = generatePath(portalNode.children.edit.path, { orgId, portalHandle });

  const { data: portal, isLoading, error } = useGetAPIPortal({ orgName: orgId, portalHandle });
  const remove = useDeleteAPIPortal();
  const connection = useConnectionStatus({ orgId, portalHandle });
  const { addConfirmation } = useConfirmationDialog();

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
      onConfirm: () =>
        remove.mutate({ orgName: orgId, portalHandle }, { onSuccess: () => navigate(listPath) }),
    });

  if (isLoading) {
    return (
      <PageLayout title="AI Hub" disableIcon backHref={listPath} backLabel="Back to AI Hubs">
        <Skeleton variant="rounded" height={320} />
      </PageLayout>
    );
  }
  if (!portal) {
    return (
      <PageLayout title="AI Hub" disableIcon backHref={listPath} backLabel="Back to AI Hubs">
        <StateNotice
          icon={SearchX}
          tone="error"
          title={error ? "Couldn't load the AI Hub" : "AI Hub not found"}
          description={
            error ? (apiPortalErrorMessage(error) ?? getErrorMessage(error)) : "It may have been removed."
          }
        />
      </PageLayout>
    );
  }

  return (
    <PageLayout
      title={portal.name}
      disableIcon
      backHref={listPath}
      backLabel="Back to AI Hubs"
      description={portal.description || undefined}
      meta={
        <PageMetaItem icon={<Clock size={12} />}>
          Added {formatRelativeTime(portal.createdAt)}
        </PageMetaItem>
      }
      actions={
        canUpdate ? (
          <Button variant="contained" startIcon={<Edit size={16} />} component={Link} to={editPath}>
            Edit
          </Button>
        ) : undefined
      }
    >
      <Stack spacing={3}>
        {connection.data && !connection.data.ok && (
          <Alert severity="error">{connection.data.message}</Alert>
        )}
        {connection.isError && (
          <Alert severity="error">
            Couldn&apos;t check the connection:{" "}
            {apiPortalErrorMessage(connection.error) ?? getErrorMessage(connection.error)}
          </Alert>
        )}
        <Card variant="outlined">
          <CardContent>
            <Grid container spacing={2}>
              <Grid size={{ xs: 12, md: 6 }}>
                <Box>
                  <Typography variant="caption" color="text.secondary" display="block">
                    Connection
                  </Typography>
                  <ConnectionStatus orgId={orgId} portalHandle={portal.handle} />
                </Box>
              </Grid>
              <Grid size={{ xs: 12, md: 6 }}>
                <Field label="Handle">{portal.handle}</Field>
              </Grid>
              <Grid size={{ xs: 12, md: 6 }}>
                <Field label="Portal URL">{portal.url}</Field>
              </Grid>
              <Grid size={{ xs: 12, md: 6 }}>
                <Field label="Public URL">{portalBrowserUrl(portal)}</Field>
              </Grid>
            </Grid>
          </CardContent>
        </Card>

        <ConnectPortalCard
          orgId={orgId}
          portalId={portal.id}
          portalHandle={portal.handle}
          portalName={portal.name}
        />

        {canDelete && (
          <Card variant="outlined" sx={{ borderColor: "error.main" }}>
            <CardContent
              sx={{
                display: "flex",
                flexDirection: { xs: "column", sm: "row" },
                alignItems: { xs: "flex-start", sm: "center" },
                justifyContent: "space-between",
                gap: 2,
                "&:last-child": { pb: 2 },
              }}
            >
              <Box>
                <Typography variant="body2" fontWeight={500}>
                  Delete this AI Hub
                </Typography>
                <Typography variant="body2" color="text.secondary">
                  Removes it from this control plane, with its webhook secret. The portal
                  keeps running, and its published listings stay there.
                </Typography>
              </Box>
              <Button
                variant="outlined"
                color="error"
                startIcon={<Trash2 size={16} />}
                disabled={remove.isPending}
                onClick={() => confirmDelete(portal)}
                sx={{ flexShrink: 0 }}
              >
                {remove.isPending ? "Deleting…" : "Delete"}
              </Button>
            </CardContent>
          </Card>
        )}
      </Stack>
    </PageLayout>
  );
}
