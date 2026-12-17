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

import { Button, Stack, Typography } from "@wso2/oxygen-ui";
import { Plus } from "@wso2/oxygen-ui-icons-react";
import {
  McpServerAnimation,
  PageLayout,
  returnToState,
  SecondaryText,
} from "@agent-management-platform/views";
import { useListScopedMCPServers } from "@agent-management-platform/api-client";
import { useResourceAccess } from "@agent-management-platform/feature-management";
import { mcpServerPaths } from "@agent-management-platform/shared-component";
import { Link, Navigate, Route, Routes, useLocation, useParams } from "react-router-dom";
import { MCPServerTable } from "./subComponents/MCPServerTable";
import { RegisterMCPServer } from "./subComponents/RegisterMCPServer";
import { EditMCPServer } from "./subComponents/EditMCPServer";
import { ViewMCPServer } from "./subComponents/ViewMCPServer";

/** The MCP servers pages: the organization's, or a project's when the URL names one. */
export function MCPServersOrganization() {
  const { orgId = "", projectId } = useParams<{ orgId: string; projectId?: string }>();
  const location = useLocation();
  const { canWrite } = useResourceAccess("mcp_server");
  // Same query as the table (deduped); the header CTA only shows once the list has items.
  const { data, isLoading, error } = useListScopedMCPServers({
    orgName: orgId,
    projName: projectId,
  });
  const hasItems = (data?.servers.length ?? 0) > 0;
  // A scope with no servers gets a page-wide invitation instead of an empty table.
  const isEmpty = !isLoading && !error && !!data && !hasItems;
  const paths = mcpServerPaths(orgId, projectId);

  const registerButton = (
    <Button
      variant="contained"
      component={Link}
      to={paths.add}
      state={returnToState(location)}
      startIcon={<Plus size={16} />}
    >
      Register MCP server
    </Button>
  );

  return (
    <Routes>
      <Route
        index
        element={
          <PageLayout
            title="MCP Servers"
            description={
              projectId
                ? "Register tool servers for the agents in this project."
                : "Register tool servers once and share them with your agents."
            }
            disableIcon
            actions={hasItems && canWrite ? registerButton : undefined}
          >
            {isEmpty ? (
              <Stack alignItems="center" spacing={2} sx={{ pt: { xs: 2, md: 4 }, pb: 6 }}>
                <McpServerAnimation scale={0.65} />
                <Stack alignItems="center" spacing={1} sx={{ maxWidth: 560, textAlign: "center" }}>
                  <Typography variant="h5" component="h2" fontWeight={600}>
                    Register your first MCP server
                  </Typography>
                  <SecondaryText>
                    {projectId
                      ? "Register an MCP server so this project\u2019s agents can use its tools."
                      : "Register an MCP server so your agents can use its tools."}
                  </SecondaryText>
                </Stack>
                {canWrite && (
                  <Button
                    variant="contained"
                    size="small"
                    component={Link}
                    to={paths.add}
                    state={returnToState(location)}
                    startIcon={<Plus size={16} />}
                    sx={{ mt: 1 }}
                  >
                    Register MCP server
                  </Button>
                )}
              </Stack>
            ) : (
              <MCPServerTable createAction={canWrite ? registerButton : undefined} />
            )}
          </PageLayout>
        }
      />
      <Route path="add" element={<RegisterMCPServer />} />
      <Route path="view/:mcpServerId" element={<ViewMCPServer />} />
      <Route path="view/:mcpServerId/edit" element={<EditMCPServer />} />
      <Route
        path="*"
        element={<Navigate to={paths.list} replace />}
      />
    </Routes>
  );
}

export default MCPServersOrganization;
