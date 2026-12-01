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

import { ShieldCheck } from "@wso2/oxygen-ui-icons-react";
import type { PageMetadata } from "@agent-management-platform/types";
import { ThunderInstancesOrganization } from "./ThunderInstances.Organization";
import { thunderInstancesMetadata } from "./metadata";
import { AgentIdComponent } from "./agentId/AgentId.Component";

export const thunderInstancesMetaData: PageMetadata = {
  title: thunderInstancesMetadata.title,
  description: "Environment-scoped agent identities for agent authentication",
  icon: thunderInstancesMetadata.icon,
  path: "/thunder-instances",
  component: ThunderInstancesOrganization,
  levels: {
    organization: ThunderInstancesOrganization,
  },
};

export const agentIdMetaData: PageMetadata = {
  title: "Agent ID",
  description: "Client credentials, roles & groups, and OAuth2 endpoints for an agent's identity",
  icon: ShieldCheck,
  path: "/agent-id",
  component: AgentIdComponent,
};

export { ThunderInstancesOrganization, thunderInstancesMetadata, AgentIdComponent };

export default ThunderInstancesOrganization;
export { EnvAgentRolesGroupsSection } from './overview/EnvAgentRolesGroupsSection';
