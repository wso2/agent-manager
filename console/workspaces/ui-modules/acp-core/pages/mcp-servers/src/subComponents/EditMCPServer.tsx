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

import { useCallback, useState } from "react";
import { generatePath, Navigate, useNavigate, useParams } from "react-router-dom";
import { useGetMCPServer, useUpdateMCPServer } from "@agent-management-platform/api-client";
import { absoluteRouteMap, INPUT_LIMITS, type MCPServer } from "@agent-management-platform/types";
import { PageLayout, TextInput, useReturnTo } from "@agent-management-platform/views";
import { useFeatureAccess } from "@agent-management-platform/feature-management";
import {
  getErrorMessage,
  managedLockReason,
  useUnsavedChangesGuard,
} from "@agent-management-platform/shared-component";
import { Alert, Button, Grid, Skeleton, Stack } from "@wso2/oxygen-ui";

const versionOf = (server: MCPServer) => {
  const v = server.serverInfo?.version;
  return typeof v === "string" ? v.trim() : "";
};

/** Changes an MCP server's name, version and description. */
export function EditMCPServer() {
  const { orgId = "", mcpServerId = "" } = useParams<{ orgId: string; mcpServerId: string }>();
  const navigate = useNavigate();
  const canUpdate = useFeatureAccess("mcp_server_update");
  const viewPath = generatePath(
    absoluteRouteMap.children.org.children.mcpServers.children.view.path,
    { orgId, mcpServerId },
  );
  const returnTo = useReturnTo(viewPath);
  const { data: server, isLoading, error } = useGetMCPServer({ orgName: orgId, mcpServerId });

  if (!canUpdate) {
    return <Navigate to={viewPath} replace />;
  }

  return (
    <PageLayout
      title={server ? `Edit ${server.name}` : "Edit MCP server"}
      backHref={returnTo}
      backLabel="Back to the MCP server"
      disableIcon
    >
      {error ? (
        <Alert severity="error">{getErrorMessage(error)}</Alert>
      ) : isLoading || !server ? (
        <Stack spacing={2} sx={{ maxWidth: { lg: "66%" } }}>
          <Skeleton variant="rounded" height={56} />
          <Skeleton variant="rounded" height={120} />
        </Stack>
      ) : (
        <EditMCPServerForm
          orgId={orgId}
          server={server}
          onDone={(allowNavigation) => allowNavigation(() => navigate(returnTo))}
        />
      )}
    </PageLayout>
  );
}

function EditMCPServerForm({
  orgId,
  server,
  onDone,
}: {
  orgId: string;
  server: MCPServer;
  onDone: (allowNavigation: (fn: () => void) => void) => void;
}) {
  const update = useUpdateMCPServer();
  // A module manages the server: only its description can change here.
  const locked = Boolean(server.managed);

  const [name, setName] = useState(server.name);
  const [version, setVersion] = useState(versionOf(server));
  const [description, setDescription] = useState(server.description ?? "");
  const [touched, setTouched] = useState(false);

  const isDirty =
    name !== server.name ||
    version !== versionOf(server) ||
    description !== (server.description ?? "");
  const { allowNavigation } = useUnsavedChangesGuard(isDirty);

  const handleSave = useCallback(async () => {
    const body: MCPServer = {
      ...server,
      name: name.trim(),
      description: description.trim() || undefined,
      serverInfo: { ...server.serverInfo, version: version.trim() || undefined },
    };
    try {
      await update.mutateAsync({ params: { orgName: orgId, mcpServerId: server.id }, body });
      onDone(allowNavigation);
    } catch {
      // The mutation reports the error.
    }
  }, [allowNavigation, description, name, onDone, orgId, server, update, version]);

  const nameError = touched && !name.trim() ? "Enter a name" : undefined;
  const canSave = isDirty && Boolean(name.trim()) && !update.isPending;

  return (
    <Stack spacing={2.5} sx={{ maxWidth: { lg: "66%" } }}>
      {server.managed && <Alert severity="info">{managedLockReason(server.managed)}</Alert>}
      <Grid container spacing={2}>
        <Grid size={{ xs: 12, md: 8 }}>
          <TextInput
            label="Name"
            placeholder="e.g. GitHub"
            maxLength={INPUT_LIMITS.NAME}
            hideCharacterCount
            value={name}
            disabled={locked}
            onChange={(e) => setName(e.target.value)}
            onBlur={() => setTouched(true)}
            error={Boolean(nameError)}
            helperText={nameError}
          />
        </Grid>
        <Grid size={{ xs: 12, md: 4 }}>
          <TextInput
            label="Version"
            placeholder="e.g. v1.0.0"
            maxLength={INPUT_LIMITS.NAME}
            hideCharacterCount
            value={version}
            disabled={locked}
            onChange={(e) => setVersion(e.target.value)}
          />
        </Grid>
        <Grid size={{ xs: 12 }}>
          <TextInput
            label="Description (optional)"
            placeholder="e.g. Reads and updates GitHub issues"
            maxLength={INPUT_LIMITS.DESCRIPTION}
            hideCharacterCount
            multiline
            minRows={3}
            value={description}
            onChange={(e) => setDescription(e.target.value)}
          />
        </Grid>
      </Grid>
      <Stack direction="row" spacing={1}>
        <Button variant="outlined" onClick={() => onDone(allowNavigation)}>
          Cancel
        </Button>
        <Button variant="contained" disabled={!canSave} onClick={() => void handleSave()}>
          Save changes
        </Button>
      </Stack>
    </Stack>
  );
}

export default EditMCPServer;
