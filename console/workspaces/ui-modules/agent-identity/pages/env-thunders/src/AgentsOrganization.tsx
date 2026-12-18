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

import React from "react";
import { Navigate, Route, Routes, generatePath, useParams, useSearchParams } from "react-router-dom";
import { absoluteRouteMap } from "@agent-management-platform/types";
import { AgentDetailPage } from "./subComponents/agentIdentity/AgentDetailPage";
import { AgentIdentityEnvironmentGate } from "./subComponents/agentIdentity/AgentIdentityEnvironmentGate";
import { withSearchParams } from "./utils/withSearchParams";

const TITLE = "Agents";

const rolesNode = absoluteRouteMap.children.org.children.thunderInstances.children.roles;

// The agents list is no longer a page of its own: its address opens the Agent identities
// page (Roles | Groups), keeping the environment. An agent's own page stays.
function AgentsListRedirect() {
  const { orgId = "" } = useParams<{ orgId: string }>();
  const [searchParams] = useSearchParams();
  const to = withSearchParams(generatePath(rolesNode.path, { orgId }), searchParams);
  return <Navigate to={to} replace />;
}

function AgentDetailWrapper() {
  return (
    <AgentIdentityEnvironmentGate title={TITLE}>
      {() => <AgentDetailPage />}
    </AgentIdentityEnvironmentGate>
  );
}

export const AgentsOrganization: React.FC = () => {
  return (
    <Routes>
      <Route index element={<AgentsListRedirect />} />
      <Route path=":projectName/:agentName" element={<AgentDetailWrapper />} />
      <Route path="*" element={<Navigate to="." replace />} />
    </Routes>
  );
};

export default AgentsOrganization;
