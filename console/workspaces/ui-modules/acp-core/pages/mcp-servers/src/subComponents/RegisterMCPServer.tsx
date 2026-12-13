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

import { useCallback, useMemo, useState } from "react";
import { generatePath, Navigate, useNavigate, useParams } from "react-router-dom";
import {
  useCreateMCPServer,
  useFetchMCPServerInfo,
} from "@agent-management-platform/api-client";
import {
  absoluteRouteMap,
  INPUT_LIMITS,
  type MCPServerInfoFetchResponse,
  type UpstreamAuth,
} from "@agent-management-platform/types";
import { PageLayout, TextInput } from "@agent-management-platform/views";
import { useFeatureAccess } from "@agent-management-platform/feature-management";
import {
  getErrorMessage,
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
  Stack,
  Typography,
} from "@wso2/oxygen-ui";
import { MCPServerCapabilities } from "./MCPServerCapabilities";

// Matches the service's handle rules: lowercase letters, digits and hyphens.
const MAX_HANDLE_LENGTH = 100;

export function toHandle(value: string): string {
  return value
    .trim()
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "")
    .slice(0, MAX_HANDLE_LENGTH);
}

/**
 * Registers an MCP server: its URL and credential, and the tools, prompts and resources it
 * reports (fetched before it is registered).
 */
export function RegisterMCPServer() {
  const { orgId = "" } = useParams<{ orgId: string }>();
  const navigate = useNavigate();
  // Registering, and the fetch-server-info it starts with, need mcp_server:create.
  const canWrite = useFeatureAccess("mcp_server_create");
  const fetchInfo = useFetchMCPServerInfo();
  const create = useCreateMCPServer();

  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const [url, setUrl] = useState("");
  const [authHeader, setAuthHeader] = useState("");
  const [authValue, setAuthValue] = useState("");
  const [info, setInfo] = useState<MCPServerInfoFetchResponse | null>(null);
  const [fetchError, setFetchError] = useState<string | null>(null);

  const listPath = generatePath(absoluteRouteMap.children.org.children.mcpServers.path, {
    orgId,
  });
  const isDirty = Boolean(name || description || url || authHeader || authValue);
  const { allowNavigation } = useUnsavedChangesGuard(isDirty);

  const auth = useMemo<UpstreamAuth | undefined>(() => {
    const header = authHeader.trim();
    return header ? { type: "api-key", header, value: authValue.trim() } : undefined;
  }, [authHeader, authValue]);

  // A change to where or how the server is reached makes the fetched tools stale.
  const resetInfo = () => {
    setInfo(null);
    setFetchError(null);
  };

  const handleFetch = useCallback(async () => {
    setFetchError(null);
    try {
      const result = await fetchInfo.mutateAsync({
        params: { orgName: orgId },
        body: { url: url.trim(), ...(auth ? { auth } : {}) },
      });
      setInfo(result);
      const serverName = result.serverInfo?.name;
      if (!name && typeof serverName === "string") setName(serverName);
    } catch (error) {
      setInfo(null);
      setFetchError(getErrorMessage(error));
    }
  }, [auth, fetchInfo, name, orgId, url]);

  const handle = toHandle(name);

  const handleRegister = useCallback(async () => {
    if (!info) return;
    const created = await create.mutateAsync({
      params: { orgName: orgId },
      body: {
        id: handle,
        name: name.trim(),
        description: description.trim() || undefined,
        upstream: { url: url.trim(), ...(auth ? { auth } : {}) },
        mcpSpecVersions: info.supportedVersions,
        tools: info.tools ?? [],
        prompts: info.prompts ?? [],
        resources: info.resources ?? [],
        serverInfo: info.serverInfo,
      },
    });
    allowNavigation(() =>
      navigate(
        generatePath(absoluteRouteMap.children.org.children.mcpServers.children.view.path, {
          orgId,
          mcpServerId: created.id,
        }),
      ),
    );
  }, [allowNavigation, auth, create, description, handle, info, name, navigate, orgId, url]);

  if (!canWrite) {
    return <Navigate to={listPath} replace />;
  }

  const canFetch = Boolean(url.trim()) && !fetchInfo.isPending;
  const canRegister = Boolean(info && name.trim() && handle) && !create.isPending;

  return (
    <PageLayout
      title="Register an MCP Server"
      backHref={listPath}
      backLabel="Back to MCP servers"
      disableIcon
    >
      <Form.Stack spacing={3}>
        <Grid container spacing={2}>
          <Grid size={{ xs: 12, md: 6 }}>
            <TextInput
              label="Name"
              placeholder="e.g. GitHub"
              maxLength={INPUT_LIMITS.NAME}
              value={name}
              onChange={(e) => setName(e.target.value)}
              helperText={handle ? `Handle: ${handle}` : undefined}
            />
          </Grid>
          <Grid size={{ xs: 12 }}>
            <TextInput
              label="Description (optional)"
              maxLength={INPUT_LIMITS.DESCRIPTION}
              multiline
              minRows={2}
              value={description}
              onChange={(e) => setDescription(e.target.value)}
            />
          </Grid>
          <Grid size={{ xs: 12 }}>
            <TextInput
              label="URL"
              placeholder="https://mcp.example.com/mcp"
              maxLength={INPUT_LIMITS.URL}
              value={url}
              onChange={(e) => {
                setUrl(e.target.value);
                resetInfo();
              }}
            />
          </Grid>
          <Grid size={{ xs: 12, md: 6 }}>
            <TextInput
              label="Header"
              placeholder="e.g. Authorization (optional)"
              maxLength={INPUT_LIMITS.KEY}
              value={authHeader}
              onChange={(e) => {
                setAuthHeader(e.target.value);
                resetInfo();
              }}
            />
          </Grid>
          <Grid size={{ xs: 12, md: 6 }}>
            <TextInput
              label="Value"
              type="password"
              showPasswordToggle
              maxLength={INPUT_LIMITS.SECRET}
              value={authValue}
              onChange={(e) => {
                setAuthValue(e.target.value);
                resetInfo();
              }}
            />
          </Grid>
        </Grid>
        <Stack direction="row">
          <Button
            variant="outlined"
            onClick={() => void handleFetch()}
            disabled={!canFetch}
            startIcon={fetchInfo.isPending ? <CircularProgress size={16} /> : undefined}
          >
            Fetch tools
          </Button>
        </Stack>
        {fetchError && <Alert severity="error">{fetchError}</Alert>}
        {info && (
          <Card variant="outlined">
            <CardContent>
              <Stack spacing={2}>
                <Typography variant="subtitle1">What the server offers</Typography>
                <MCPServerCapabilities
                  tools={info.tools}
                  prompts={info.prompts}
                  resources={info.resources}
                />
              </Stack>
            </CardContent>
          </Card>
        )}
        <Stack direction="row" spacing={1}>
          <Button variant="outlined" onClick={() => allowNavigation(() => navigate(listPath))}>
            Cancel
          </Button>
          <Button
            variant="contained"
            disabled={!canRegister}
            onClick={() => void handleRegister().catch(() => undefined)}
          >
            Register
          </Button>
        </Stack>
      </Form.Stack>
    </PageLayout>
  );
}

export default RegisterMCPServer;
