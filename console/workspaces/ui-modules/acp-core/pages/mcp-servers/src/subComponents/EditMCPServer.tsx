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

import { useCallback, useEffect, useMemo, useState } from "react";
import { generatePath, Navigate, useNavigate, useParams } from "react-router-dom";
import {
  useFetchMCPServerInfo,
  useGetMCPServer,
  useUpdateMCPServer,
} from "@agent-management-platform/api-client";
import {
  absoluteRouteMap,
  INPUT_LIMITS,
  type MCPServer,
  type MCPServerInfoFetchResponse,
  type UpstreamAuth,
} from "@agent-management-platform/types";
import { PageLayout, TextInput, useReturnTo } from "@agent-management-platform/views";
import { useFeatureAccess } from "@agent-management-platform/feature-management";
import {
  getErrorMessage,
  managedLockReason,
  useUnsavedChangesGuard,
} from "@agent-management-platform/shared-component";
import {
  Alert,
  Button,
  Card,
  CardContent,
  CircularProgress,
  Form,
  Grid,
  Skeleton,
  Stack,
  Typography,
} from "@wso2/oxygen-ui";
import { MCPServerCapabilities } from "./MCPServerCapabilities";

/**
 * Changes a registered MCP server: its name, URL, credential and the tools it offers. The
 * stored credential is never shown; left untouched, the redacted value the server returned is
 * sent back, which keeps it. Clearing the header removes it.
 */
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
        <Stack spacing={2}>
          <Skeleton variant="rounded" height={56} />
          <Skeleton variant="rounded" height={160} />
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
  const fetchInfo = useFetchMCPServerInfo();
  const update = useUpdateMCPServer();
  // fetch-server-info is part of registering a server: it needs mcp_server:create.
  const canFetch = useFeatureAccess("mcp_server_create");
  const storedAuth = server.upstream.auth;

  const [name, setName] = useState(server.name);
  const [description, setDescription] = useState(server.description ?? "");
  const [url, setUrl] = useState(server.upstream.url);
  const [authHeader, setAuthHeader] = useState(storedAuth?.header ?? "");
  // Empty means "keep the stored value" while a stored credential exists.
  const [authValue, setAuthValue] = useState("");
  const [info, setInfo] = useState<MCPServerInfoFetchResponse | null>(null);
  const [fetchError, setFetchError] = useState<string | null>(null);

  const urlChanged = url.trim() !== server.upstream.url;
  const keepsStoredValue = Boolean(storedAuth?.header) && !authValue;
  const isDirty =
    name !== server.name ||
    description !== (server.description ?? "") ||
    urlChanged ||
    authHeader !== (storedAuth?.header ?? "") ||
    Boolean(authValue) ||
    Boolean(info);
  const { allowNavigation } = useUnsavedChangesGuard(isDirty);

  // A new URL needs the tools fetched from it again.
  useEffect(() => {
    if (urlChanged) setInfo(null);
  }, [urlChanged]);

  const auth = useMemo<UpstreamAuth | undefined>(() => {
    const header = authHeader.trim();
    if (!header) return undefined;
    return {
      type: "api-key",
      header,
      value: authValue.trim() || storedAuth?.value || "",
    };
  }, [authHeader, authValue, storedAuth?.value]);

  const handleFetch = useCallback(async () => {
    setFetchError(null);
    if (authHeader.trim() && keepsStoredValue) {
      setFetchError("Enter the credential value again to fetch the tools.");
      return;
    }
    try {
      const result = await fetchInfo.mutateAsync({
        params: { orgName: orgId },
        body: { url: url.trim(), ...(auth ? { auth } : {}) },
      });
      setInfo(result);
    } catch (err) {
      setInfo(null);
      setFetchError(getErrorMessage(err));
    }
  }, [auth, authHeader, fetchInfo, keepsStoredValue, orgId, url]);

  const handleSave = useCallback(async () => {
    const body: MCPServer = {
      ...server,
      name: name.trim(),
      description: description.trim() || undefined,
      upstream: { url: url.trim(), ...(auth ? { auth } : {}) },
      ...(info
        ? {
            mcpSpecVersions: info.supportedVersions,
            tools: info.tools ?? [],
            prompts: info.prompts ?? [],
            resources: info.resources ?? [],
            serverInfo: info.serverInfo,
          }
        : {}),
    };
    try {
      await update.mutateAsync({ params: { orgName: orgId, mcpServerId: server.id }, body });
      onDone(allowNavigation);
    } catch {
      // The mutation reports the error.
    }
  }, [allowNavigation, auth, description, info, name, onDone, orgId, server, update, url]);

  const canSave =
    Boolean(name.trim() && url.trim()) && (!urlChanged || Boolean(info)) && !update.isPending;
  const capabilities = info ?? server;
  // A module manages the server: only its description can change here.
  const locked = Boolean(server.managed);

  return (
    <Form.Stack spacing={3}>
      {server.managed && <Alert severity="info">{managedLockReason(server.managed)}</Alert>}
      <Grid container spacing={2}>
        <Grid size={{ xs: 12, md: 6, xl: 4 }}>
          <TextInput
            label="Name"
            maxLength={INPUT_LIMITS.NAME}
            value={name}
            onChange={(e) => setName(e.target.value)}
            disabled={locked}
            helperText={`Handle: ${server.id}`}
          />
        </Grid>
        <Grid size={{ xs: 12, xl: 8 }}>
          <TextInput
            label="Description (optional)"
            maxLength={INPUT_LIMITS.DESCRIPTION}
            multiline
            minRows={2}
            value={description}
            onChange={(e) => setDescription(e.target.value)}
          />
        </Grid>
        <Grid size={{ xs: 12, xl: 8 }}>
          <TextInput
            label="URL"
            maxLength={INPUT_LIMITS.URL}
            value={url}
            onChange={(e) => setUrl(e.target.value)}
            disabled={locked}
            helperText={urlChanged && !info ? "Fetch the tools from the new URL to save it." : undefined}
          />
        </Grid>
        <Grid size={{ xs: 12, md: 6, xl: 4 }}>
          <TextInput
            label="Header"
            placeholder="e.g. Authorization (optional)"
            maxLength={INPUT_LIMITS.KEY}
            value={authHeader}
            onChange={(e) => setAuthHeader(e.target.value)}
            disabled={locked}
            helperText={storedAuth?.header && !authHeader.trim() ? "The credential is removed on save." : undefined}
          />
        </Grid>
        <Grid size={{ xs: 12, md: 6, xl: 4 }}>
          <TextInput
            label="Value"
            type="password"
            showPasswordToggle
            maxLength={INPUT_LIMITS.SECRET}
            value={authValue}
            disabled={locked || !authHeader.trim()}
            onChange={(e) => setAuthValue(e.target.value)}
            helperText={storedAuth?.header ? "Leave empty to keep the stored value." : undefined}
          />
        </Grid>
      </Grid>
      <Stack direction="row" spacing={1.5} alignItems="center">
        <Button
          variant="outlined"
          onClick={() => void handleFetch()}
          disabled={locked || !canFetch || !url.trim() || fetchInfo.isPending}
          startIcon={fetchInfo.isPending ? <CircularProgress size={16} /> : undefined}
        >
          Fetch tools again
        </Button>
        {!canFetch && (
          <Typography variant="caption" color="text.secondary">
            Fetching the tools needs the permission to create MCP servers.
          </Typography>
        )}
      </Stack>
      {fetchError && <Alert severity="error">{fetchError}</Alert>}
      <Card variant="outlined">
        <CardContent>
          <Stack spacing={2}>
            <Typography variant="subtitle1">
              {info ? "What the server offers now" : "What the server offers"}
            </Typography>
            <MCPServerCapabilities
              tools={capabilities.tools}
              prompts={capabilities.prompts}
              resources={capabilities.resources}
            />
          </Stack>
        </CardContent>
      </Card>
      <Stack direction="row" spacing={1}>
        <Button variant="contained" disabled={!canSave} onClick={() => void handleSave()}>
          Save changes
        </Button>
        <Button variant="outlined" onClick={() => onDone(allowNavigation)}>
          Cancel
        </Button>
      </Stack>
    </Form.Stack>
  );
}

export default EditMCPServer;
