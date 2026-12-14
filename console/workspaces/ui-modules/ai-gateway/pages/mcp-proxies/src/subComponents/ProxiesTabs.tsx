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
import { Box, Tab, Tabs } from "@wso2/oxygen-ui";

export type ProxiesTab = "mcp" | "llm";

/** The Proxies page's tabs; each tab is its own URL. */
export function ProxiesTabs({ active }: { active: ProxiesTab }) {
  const { orgId = "" } = useParams<{ orgId: string }>();
  const org = absoluteRouteMap.children.org.children;
  return (
    <Box sx={{ borderBottom: 1, borderColor: "divider", mb: 3 }}>
      <Tabs value={active}>
        <Tab
          value="mcp"
          label="MCP proxies"
          component={Link}
          to={generatePath(org.mcpProxies.path, { orgId })}
        />
        <Tab
          value="llm"
          label="LLM proxies"
          component={Link}
          to={generatePath(org.llmProxies.path, { orgId })}
        />
      </Tabs>
    </Box>
  );
}
