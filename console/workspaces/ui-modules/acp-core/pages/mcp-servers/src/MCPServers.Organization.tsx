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

import { Button } from "@wso2/oxygen-ui";
import { Plus } from "@wso2/oxygen-ui-icons-react";
import { PageLayout } from "@agent-management-platform/views";
import { useListMCPServers } from "@agent-management-platform/api-client";
import { useResourceAccess } from "@agent-management-platform/feature-management";
import { absoluteRouteMap } from "@agent-management-platform/types";
import { generatePath, Link, Navigate, Route, Routes, useParams } from "react-router-dom";
import { MCPServerTable } from "./subComponents/MCPServerTable";
import { RegisterMCPServer } from "./subComponents/RegisterMCPServer";
import { EditMCPServer } from "./subComponents/EditMCPServer";
import { ViewMCPServer } from "./subComponents/ViewMCPServer";

export function MCPServersOrganization() {
  const { orgId = "" } = useParams<{ orgId: string }>();
  const { canWrite } = useResourceAccess("mcp_server");
  // Same query as the table (deduped); the header CTA only shows once the list has items.
  const { data } = useListMCPServers({ orgName: orgId }, { limit: 100 });
  const hasItems = (data?.servers.length ?? 0) > 0;
  const mcpServers = absoluteRouteMap.children.org.children.mcpServers;

  const registerButton = (
    <Button
      variant="contained"
      component={Link}
      to={generatePath(mcpServers.children.add.path, { orgId })}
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
            disableIcon
            actions={hasItems && canWrite ? registerButton : undefined}
          >
            <MCPServerTable createAction={canWrite ? registerButton : undefined} />
          </PageLayout>
        }
      />
      <Route path="add" element={<RegisterMCPServer />} />
      <Route path="view/:mcpServerId" element={<ViewMCPServer />} />
      <Route path="view/:mcpServerId/edit" element={<EditMCPServer />} />
      <Route
        path="*"
        element={<Navigate to={generatePath(mcpServers.path, { orgId })} replace />}
      />
    </Routes>
  );
}

export default MCPServersOrganization;
