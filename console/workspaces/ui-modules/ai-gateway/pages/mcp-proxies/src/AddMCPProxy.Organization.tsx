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

import { useMemo } from "react";
import { generatePath, Navigate, useNavigate, useParams } from "react-router-dom";
import { useResourceAccess } from "@agent-management-platform/feature-management";
import { PageLayout } from "@agent-management-platform/views";
import { absoluteRouteMap } from "@agent-management-platform/types";
import { AddMCPProxyForm } from "./subComponents/AddMCPProxyForm";

export const AddMCPProxyOrganization = () => {
  const { orgId } = useParams<{ orgId: string }>();
  const navigate = useNavigate();
  const { canWrite } = useResourceAccess("mcp_server");
  const backHref = useMemo(
    () =>
      generatePath(absoluteRouteMap.children.org.children.mcpProxies.path, {
        orgId: orgId ?? "",
      }),
    [orgId],
  );

  if (!canWrite) {
    return <Navigate to={backHref} replace />;
  }

  return (
    <PageLayout
      title="Register MCP Server"
      backHref={backHref}
      backLabel="Back to MCP server list"
      disableIcon
    >
      <AddMCPProxyForm onCancel={() => navigate(backHref)} />
    </PageLayout>
  );
};

export default AddMCPProxyOrganization;
