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
import { Link as RouterLink, useParams } from "react-router-dom";
import {
  type ManagedStatus,
  type MCPEndpointConfig,
  type MCPProxy,
} from "@agent-management-platform/types";
import {
  Alert,
  Button,
  Card,
  CardContent,
  Collapse,
  Grid,
  Link,
  Skeleton,
  Stack,
  Typography,
} from "@wso2/oxygen-ui";
import {
  ResilienceTimeoutFields,
  managedLockReason,
  mcpServerPaths,
  useUnsavedChangesGuard,
} from "@agent-management-platform/shared-component";
import { useResourceAccess } from "@agent-management-platform/feature-management";

const DURATION_PATTERN = /^\d+(\.\d+)?(ms|s|m|h)$/;
const DURATION_ERROR = "Enter a duration like 5s, 500ms, or 1m";
const durationError = (value: string) =>
  value.trim() && !DURATION_PATTERN.test(value.trim()) ? DURATION_ERROR : null;

export type MCPProxyConnectionTabProps = {
  config: MCPEndpointConfig | undefined;
  /** Handle of the MCP server the proxy fronts. */
  mcpServer?: string;
  /** The MCP server could not be read (no access to it, or a failure). */
  mcpServerUnreadable?: boolean;
  selectedEndpointId: string;
  isLoading?: boolean;
  onUpdate: (fields: Partial<MCPEndpointConfig>) => Promise<MCPProxy>;
  isUpdating: boolean;
  /** Set when an AI Gateway manages the proxy; the tab is then read only. */
  managed?: ManagedStatus;
};

/**
 * Where the proxy reaches its MCP server (the server's, changed on its own page) and the
 * selected endpoint's timeouts.
 */
export function MCPProxyConnectionTab({
  config,
  mcpServer,
  mcpServerUnreadable = false,
  selectedEndpointId,
  isLoading = false,
  onUpdate,
  isUpdating,
  managed,
}: MCPProxyConnectionTabProps) {
  const { orgId = "", projectId } = useParams<{ orgId: string; projectId?: string }>();
  const access = useResourceAccess("mcp_proxy");
  // A proxy an AI Gateway manages is read only here.
  const canWrite = access.canWrite && !managed;
  const savedTimeout = config?.resilience?.timeout ?? "";
  const savedIdle = config?.resilience?.idleTimeout ?? "";
  const [timeout, setTimeoutValue] = useState(savedTimeout);
  const [idleTimeout, setIdleTimeout] = useState(savedIdle);
  const [status, setStatus] = useState<{
    message: string;
    severity: "success" | "error";
  } | null>(null);

  useEffect(() => {
    setTimeoutValue(savedTimeout);
    setIdleTimeout(savedIdle);
    setStatus(null);
  }, [savedTimeout, savedIdle, selectedEndpointId]);

  const timeoutError = durationError(timeout);
  const idleError = durationError(idleTimeout);
  const isDirty = timeout.trim() !== savedTimeout || idleTimeout.trim() !== savedIdle;
  useUnsavedChangesGuard(canWrite && isDirty);

  const handleSave = async () => {
    const t = timeout.trim();
    const i = idleTimeout.trim();
    try {
      await onUpdate({
        resilience: t || i ? { timeout: t || undefined, idleTimeout: i || undefined } : undefined,
      });
      setStatus({ message: "Timeouts updated successfully.", severity: "success" });
    } catch {
      setStatus({ message: "Failed to update the timeouts.", severity: "error" });
    }
  };

  if (isLoading || !config) {
    return (
      <Stack spacing={2}>
        <Skeleton variant="rounded" height={96} />
        <Skeleton variant="rounded" height={56} />
      </Stack>
    );
  }

  const upstream = config.upstream?.main;
  return (
    <Stack spacing={2.5}>
      {managed && <Alert severity="info">{managedLockReason(managed)}</Alert>}
      {mcpServerUnreadable && (
        <Alert severity="warning">
          The MCP server {mcpServer} could not be read, so its URL and credential are not shown.
          You may not have access to MCP servers.
        </Alert>
      )}
      <Card variant="outlined">
        <CardContent>
          <Grid container spacing={2}>
            <Grid size={{ xs: 12, md: 4 }}>
              <Typography variant="caption" color="text.secondary">
                MCP server
              </Typography>
              <Typography variant="body2">
                {mcpServer ? (
                  <Link
                    component={RouterLink}
                    to={mcpServerPaths(orgId, projectId).view(mcpServer)}
                  >
                    {mcpServer}
                  </Link>
                ) : (
                  "—"
                )}
              </Typography>
            </Grid>
            <Grid size={{ xs: 12, md: 5 }}>
              <Typography variant="caption" color="text.secondary">
                URL
              </Typography>
              <Typography variant="body2" sx={{ fontFamily: "monospace", wordBreak: "break-all" }}>
                {upstream?.url ?? "—"}
              </Typography>
            </Grid>
            <Grid size={{ xs: 12, md: 3 }}>
              <Typography variant="caption" color="text.secondary">
                Authentication
              </Typography>
              <Typography variant="body2">
                {upstream?.auth?.header ? `Header ${upstream.auth.header}` : "None"}
              </Typography>
            </Grid>
          </Grid>
          <Typography variant="caption" color="text.secondary" sx={{ display: "block", mt: 1 }}>
            {mcpServer
              ? "The URL, credential and tools are the MCP server\u2019s; change them on its page."
              : "This proxy was created from a URL, not a registered MCP server. Its tools come from that URL."}
          </Typography>
        </CardContent>
      </Card>

      <ResilienceTimeoutFields
        disabled={!canWrite}
        requestTimeout={timeout}
        onRequestTimeoutChange={setTimeoutValue}
        requestTimeoutError={timeoutError}
        idleTimeout={idleTimeout}
        onIdleTimeoutChange={setIdleTimeout}
        idleTimeoutError={idleError}
      />

      <Collapse in={!!status} timeout={300}>
        {status && (
          <Alert severity={status.severity} onClose={() => setStatus(null)}>
            {status.message}
          </Alert>
        )}
      </Collapse>

      {canWrite && (
        <Stack direction="row" spacing={1.5} justifyContent="flex-end">
          <Button
            variant="outlined"
            onClick={() => {
              setTimeoutValue(savedTimeout);
              setIdleTimeout(savedIdle);
            }}
            disabled={!isDirty || isUpdating}
          >
            Discard
          </Button>
          <Button
            variant="contained"
            onClick={() => void handleSave()}
            disabled={!isDirty || isUpdating || !!timeoutError || !!idleError}
          >
            {isUpdating ? "Saving..." : "Save"}
          </Button>
        </Stack>
      )}
    </Stack>
  );
}

export default MCPProxyConnectionTab;
