/**
 * Copyright (c) 2025, Choreo Labs LLC. (https://choreolabs.com).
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

import { generatePath } from "react-router-dom";
import { absoluteRouteMap } from "@agent-management-platform/types";

const orgRoutes = absoluteRouteMap.children.org.children;
const projectRoutes = orgRoutes.projects.children;

/** Links to the MCP servers pages: the project's, or the organization's without a project. */
export function mcpServerPaths(orgId: string, projectId?: string) {
  const routes = projectId ? projectRoutes.mcpServers : orgRoutes.mcpServers;
  const params = { orgId, projectId: projectId ?? "" };
  return {
    list: generatePath(routes.path, params),
    add: generatePath(routes.children.add.path, params),
    view: (mcpServerId: string) =>
      generatePath(routes.children.view.path, { ...params, mcpServerId }),
    edit: (mcpServerId: string) =>
      generatePath(routes.children.view.children.edit.path, { ...params, mcpServerId }),
  };
}

/** Links to the MCP proxies pages: the project's, or the organization's without a project. */
export function mcpProxyPaths(orgId: string, projectId?: string) {
  const routes = projectId ? projectRoutes.mcpProxies : orgRoutes.mcpProxies;
  const params = { orgId, projectId: projectId ?? "" };
  return {
    list: generatePath(routes.path, params),
    add: generatePath(routes.children.add.path, params),
    view: (proxyId: string) => generatePath(routes.children.view.path, { ...params, proxyId }),
    edit: (proxyId: string) =>
      generatePath(routes.children.view.children.edit.path, { ...params, proxyId }),
  };
}
