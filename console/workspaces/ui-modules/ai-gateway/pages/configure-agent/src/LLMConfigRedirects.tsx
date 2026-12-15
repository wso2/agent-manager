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

import { generatePath, Navigate, useParams } from "react-router-dom";
import { absoluteRouteMap } from "@agent-management-platform/types";
import { buildAddLLMProviderHref } from "./overview/configureTabLink";

const llmRoutes =
  absoluteRouteMap.children.org.children.projects.children.agents.children.configure.children
    .llmProviders.children;

/**
 * The old "add LLM configuration" page, kept as a URL: it opens the add drawer on
 * the Configure page instead.
 */
export function AddLLMConfigRedirect() {
  const { orgId = "", projectId = "", agentId = "" } = useParams();
  return <Navigate to={buildAddLLMProviderHref(orgId, projectId, agentId)} replace />;
}

/**
 * The old "edit LLM configuration" page, kept as a URL: a configuration is edited
 * on its own page now.
 */
export function EditLLMConfigRedirect() {
  const { orgId = "", projectId = "", agentId = "", configId = "" } = useParams();
  return (
    <Navigate
      to={generatePath(llmRoutes.view.path, { orgId, projectId, agentId, configId })}
      replace
    />
  );
}
