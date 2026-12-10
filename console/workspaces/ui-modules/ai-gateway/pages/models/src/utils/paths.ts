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

// Links of the Models pages, built from the route maps.

import { generatePath } from "react-router-dom";
import { absoluteRouteMap } from "@agent-management-platform/types";

const org = absoluteRouteMap.children.org.children;
const models = org.models;
const endpoints = models.children.endpoints;

export const modelsPath = (orgId: string) => generatePath(models.path, { orgId });
export const addModelPath = (orgId: string) => generatePath(models.children.add.path, { orgId });
export const modelPath = (orgId: string, modelId: string) =>
  generatePath(models.children.view.path, { orgId, modelId });
export const editModelPath = (orgId: string, modelId: string) =>
  generatePath(models.children.view.children.edit.path, { orgId, modelId });
export const modelKeysPath = (orgId: string, modelId: string) =>
  generatePath(models.children.view.children.keys.path, { orgId, modelId });
export const modelRoutingPath = (orgId: string, modelId: string) =>
  generatePath(models.children.view.children.routing.path, { orgId, modelId });
export const modelPoliciesPath = (orgId: string, modelId: string) =>
  generatePath(models.children.view.children.policies.path, { orgId, modelId });
export const modelDeploymentsPath = (orgId: string, modelId: string) =>
  generatePath(models.children.view.children.deployments.path, { orgId, modelId });
export const modelEndpointsPath = (orgId: string, modelId: string) =>
  generatePath(models.children.view.children.endpoints.path, { orgId, modelId });

export const endpointsPath = (orgId: string) => generatePath(endpoints.path, { orgId });
export const addEndpointPath = (orgId: string) =>
  generatePath(endpoints.children.add.path, { orgId });
export const endpointPath = (orgId: string, endpointId: string) =>
  generatePath(endpoints.children.view.path, { orgId, endpointId });
export const editEndpointPath = (orgId: string, endpointId: string) =>
  generatePath(endpoints.children.view.children.edit.path, { orgId, endpointId });

export const addProviderPath = (orgId: string) =>
  generatePath(org.llmProviders.children.add.path, { orgId });
export const providerPath = (orgId: string, providerId: string) =>
  generatePath(org.llmProviders.children.view.path, { orgId, providerId });

/** The agent's configuration page, where its model configurations live. */
export const agentConfigurePath = (orgId: string, projectId: string, agentId: string) =>
  generatePath(org.projects.children.agents.children.configure.path, {
    orgId,
    projectId,
    agentId,
  });

export const modelsRoute = models;
export const endpointsRoute = endpoints;
