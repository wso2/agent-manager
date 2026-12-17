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

import { generatePath, Link, useParams } from "react-router-dom";
import { absoluteRouteMap } from "@agent-management-platform/types";
import { useFeatureAccess } from "@agent-management-platform/feature-management";
import { Box, Tab, Tabs } from "@wso2/oxygen-ui";

export type ProxiesTab = "mcp" | "a2a";

/** The Proxies page's tabs, in the project the URL names if any; each tab is its own URL. */
export function ProxiesTabs({ active }: { active: ProxiesTab }) {
  const { orgId = "", projectId } = useParams<{ orgId: string; projectId?: string }>();
  // A project's Proxies page also opens for users who can read only its A2A proxies.
  const showMCP = useFeatureAccess("mcp_proxy_read") || !projectId;
  // The organization's A2A tab is a notice with nothing to read.
  const showA2A = useFeatureAccess("a2a_proxy_read") || !projectId;
  const org = absoluteRouteMap.children.org.children;
  const routes = projectId ? org.projects.children : org;
  const params = { orgId, projectId: projectId ?? "" };
  return (
    <Box sx={{ borderBottom: 1, borderColor: "divider", mb: 3 }}>
      <Tabs value={active}>
        {showMCP && (
          <Tab
            value="mcp"
            label="MCP proxies"
            component={Link}
            to={generatePath(routes.mcpProxies.path, params)}
          />
        )}
        {showA2A && (
          <Tab
            value="a2a"
            label="A2A proxies"
            component={Link}
            to={generatePath(routes.a2aProxies.path, params)}
          />
        )}
      </Tabs>
    </Box>
  );
}
