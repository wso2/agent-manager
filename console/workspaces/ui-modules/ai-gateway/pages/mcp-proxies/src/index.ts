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

import { AddMCPProxyOrganization } from "./AddMCPProxy.Organization";
import { MCPLogo } from "@agent-management-platform/shared-component";
import { MCPProxiesOrganization } from "./MCPProxies.Organization";
import { A2AProxiesOrganization } from "./A2AProxies.Organization";
import { ViewMCPProxy } from "./subComponents/ViewMCPProxy";
import { MCPServerProxyTab } from "./subComponents/MCPServerProxyTab";
import { RouteThroughGatewayPanel } from "./subComponents/RouteThroughGatewayPanel";
import {
  getCapabilityId,
  isToolBlockedByAcl,
  type CapabilityKind,
} from "./subComponents/mcpEndpoints";
import type { PageMetadata } from "@agent-management-platform/types";

export const metaData: PageMetadata = {
  title: "MCP Proxies",
  description: "MCP proxies: MCP servers served through the AI Gateway",
  icon: MCPLogo,
  path: "/mcp-proxies",
  component: MCPProxiesOrganization,
  levels: {
    organization: MCPProxiesOrganization,
    project: MCPProxiesOrganization,
    addMCPProxyOrganization: AddMCPProxyOrganization,
    viewMCPProxyOrganization: ViewMCPProxy,
  },
};

export {
  AddMCPProxyOrganization,
  A2AProxiesOrganization,
  MCPLogo,
  MCPProxiesOrganization,
  MCPServerProxyTab,
  RouteThroughGatewayPanel,
  ViewMCPProxy,
  getCapabilityId,
  isToolBlockedByAcl,
  type CapabilityKind,
};

export default MCPProxiesOrganization;
