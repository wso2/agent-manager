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

import { generatePath, useLocation, useNavigate, useParams } from "react-router-dom";
import { useGetMCPServer } from "@agent-management-platform/api-client";
import { absoluteRouteMap } from "@agent-management-platform/types";
import { CreatedMetadata, PageLayout, returnToState } from "@agent-management-platform/views";
import { useFeatureAccess } from "@agent-management-platform/feature-management";
import { getErrorMessage, ManagedBadge } from "@agent-management-platform/shared-component";
import { Edit } from "@wso2/oxygen-ui-icons-react";
import {
  Alert,
  Button,
  Card,
  CardContent,
  Chip,
  Grid,
  Stack,
  Typography,
} from "@wso2/oxygen-ui";
import { MCPServerCapabilities } from "./MCPServerCapabilities";

function Detail({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <Stack spacing={0.5}>
      <Typography variant="caption" color="text.secondary" sx={{ fontWeight: 500 }}>
        {label}
      </Typography>
      {children}
    </Stack>
  );
}

/** An MCP server: where it is reached and what it offers. */
export function ViewMCPServer() {
  const { orgId = "", mcpServerId = "" } = useParams<{ orgId: string; mcpServerId: string }>();
  const { data: server, isLoading, error } = useGetMCPServer({ orgName: orgId, mcpServerId });
  const canUpdate = useFeatureAccess("mcp_server_update");
  const navigate = useNavigate();
  const location = useLocation();

  return (
    <PageLayout
      title={server?.name ?? mcpServerId}
      description={server?.description}
      backHref={generatePath(absoluteRouteMap.children.org.children.mcpServers.path, { orgId })}
      backLabel="Back to MCP servers"
      isLoading={isLoading}
      titleTail={server?.managed ? <ManagedBadge managed={server.managed} /> : undefined}
      meta={<CreatedMetadata createdAt={server?.createdAt} />}
      actions={
        server && canUpdate ? (
          <Button
            variant="contained"
            startIcon={<Edit size={16} />}
            onClick={() =>
              navigate(
                generatePath(
                  absoluteRouteMap.children.org.children.mcpServers.children.view.children.edit
                    .path,
                  { orgId, mcpServerId },
                ),
                { state: returnToState(location) },
              )
            }
          >
            Edit MCP server
          </Button>
        ) : undefined
      }
    >
      {error ? (
        <Alert severity="error">{getErrorMessage(error)}</Alert>
      ) : server ? (
        <Stack spacing={3}>
          <Card variant="outlined">
            <CardContent>
              <Grid container spacing={2}>
                <Grid size={{ xs: 12, md: 6 }}>
                  <Detail label="URL">
                    <Typography variant="body2" sx={{ fontFamily: "monospace", wordBreak: "break-all" }}>
                      {server.upstream.url}
                    </Typography>
                  </Detail>
                </Grid>
                <Grid size={{ xs: 12, md: 3 }}>
                  <Detail label="Authentication">
                    <Typography variant="body2">
                      {server.upstream.auth?.header
                        ? `Header ${server.upstream.auth.header}`
                        : "None"}
                    </Typography>
                  </Detail>
                </Grid>
                <Grid size={{ xs: 12, md: 3 }}>
                  <Detail label="MCP versions">
                    <Stack direction="row" spacing={0.5} flexWrap="wrap" useFlexGap>
                      {(server.mcpSpecVersions ?? []).map((version) => (
                        <Chip key={version} label={version} size="small" variant="outlined" />
                      ))}
                    </Stack>
                  </Detail>
                </Grid>
              </Grid>
            </CardContent>
          </Card>
          <MCPServerCapabilities
            tools={server.tools}
            prompts={server.prompts}
            resources={server.resources}
          />
        </Stack>
      ) : null}
    </PageLayout>
  );
}

export default ViewMCPServer;
