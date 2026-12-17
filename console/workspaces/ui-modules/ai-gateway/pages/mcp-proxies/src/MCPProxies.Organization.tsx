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
import { useResourceAccess } from "@agent-management-platform/feature-management";
import { AddMCPProxyOrganization } from "./AddMCPProxy.Organization";
import { MCPProxyTable } from "./subComponents/MCPProxyTable";
import { ViewMCPProxy } from "./subComponents/ViewMCPProxy";
import { EditMCPProxy } from "./subComponents/EditMCPProxy";
import { ProxiesTabs } from "./subComponents/ProxiesTabs";
import {
  Link,
  Navigate,
  Route,
  Routes,
  useParams,
} from "react-router-dom";
import { mcpProxyPaths } from "@agent-management-platform/shared-component";

/** The MCP proxies pages: the organization's, or a project's own when the URL names one. */
export const MCPProxiesOrganization = () => {
  const { orgId = "", projectId } = useParams<{ orgId: string; projectId?: string }>();
  const paths = mcpProxyPaths(orgId, projectId);
  const { canWrite } = useResourceAccess("mcp_proxy");


  // One definition, used both as the page action and as the empty state's CTA.
  const createButton = (
    <Button
      variant="contained"
      color="primary"
      component={Link}
      to={paths.add}
      startIcon={<Plus size={16} />}
    >
      Add MCP proxy
    </Button>
  );

  return (
    <Routes>
      <Route
        index
        element={
          <PageLayout title={projectId ? "MCP proxies" : "Proxies"} disableIcon>
            {/* A2A proxies have no project page. */}
            {!projectId && <ProxiesTabs active="mcp" />}
            <MCPProxyTable
              createAction={canWrite ? createButton : undefined}
              toolbarAction={canWrite ? createButton : undefined}
            />
          </PageLayout>
        }
      />
      {canWrite && <Route path="add" element={<AddMCPProxyOrganization />} />}
      <Route path="view/:proxyId" element={<ViewMCPProxy />} />
      {canWrite && <Route path="view/:proxyId/edit" element={<EditMCPProxy />} />}
      <Route
        path="*"
        element={
          <Navigate to={paths.list} replace />
        }
      />
    </Routes>
  );
};

export default MCPProxiesOrganization;
