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

// Plugin manifest. The shell imports this module eagerly, so it must not import
// the page components: they are reached only through the dynamic import() in
// each `load`, which keeps them in the package's own chunk.
import type { ComponentType } from "react";
import { Cpu } from "@wso2/oxygen-ui-icons-react";
import { useFeatureAccess } from "@agent-management-platform/feature-management";
import {
  absoluteRouteMap,
  PLUGIN_API_VERSION,
  type PluginContribution,
  type PluginManifest,
  type ResourceSummaryState,
} from "@agent-management-platform/types";
import { generatePath, useParams } from "react-router-dom";
import { useListModels } from "@agent-management-platform/api-client";

// Route-map shorthands (absolute paths, used for both routes and links).
const models = absoluteRouteMap.children.org.children.models;
const endpoints = models.children.endpoints;

type PageName =
  | "ModelsPage"
  | "AddModelPage"
  | "EditModelPage"
  | "ModelViewPage"
  // Endpoint create and edit pages aren't routed: the default endpoint is the only one, and
  // each gateway provisions and edits it.
  | "EndpointViewPage";

/** Every page of the package, by route; a page may serve more than one route (tabs). */
const PAGES: Array<{ id: string; path: string; page: PageName }> = [
  { id: "models-page", path: models.path, page: "ModelsPage" },
  { id: "endpoints-page", path: endpoints.path, page: "ModelsPage" },
  { id: "add-model-page", path: models.children.add.path, page: "AddModelPage" },
  { id: "model-page", path: models.children.view.path, page: "ModelViewPage" },
  { id: "model-keys-page", path: models.children.view.children.keys.path, page: "ModelViewPage" },
  {
    id: "model-routing-page",
    path: models.children.view.children.routing.path,
    page: "ModelViewPage",
  },
  {
    id: "model-policies-page",
    path: models.children.view.children.policies.path,
    page: "ModelViewPage",
  },
  {
    id: "model-deployments-page",
    path: models.children.view.children.deployments.path,
    page: "ModelViewPage",
  },
  {
    id: "model-endpoints-page",
    path: models.children.view.children.endpoints.path,
    page: "ModelViewPage",
  },
  { id: "edit-model-page", path: models.children.view.children.edit.path, page: "EditModelPage" },
  { id: "endpoint-page", path: endpoints.children.view.path, page: "EndpointViewPage" },
];

const useCanReadModels = () => useFeatureAccess("model_read");

/** The organization overview's Models card. */
const useModelsSummary = (): ResourceSummaryState => {
  const { orgId = "" } = useParams();
  const canWrite = useFeatureAccess("model_write");
  // One item is enough: the count is the page's pagination total.
  const { data, isLoading } = useListModels({ orgName: orgId }, { limit: 1 });
  return {
    count: data ? data.pagination?.total ?? data.count : undefined,
    isLoading,
    actionLabel: canWrite ? "Add a model" : "View models",
    to: generatePath(canWrite ? models.children.add.path : models.path, { orgId }),
  };
};

const routeContributions = PAGES.map(
  ({ id, path, page }): PluginContribution => ({
    type: "route",
    id,
    level: "org",
    path,
    load: () =>
      import("./index").then((m) => ({ default: m[page] as ComponentType })),
  }),
);

export const modelsPlugin: PluginManifest = {
  id: "models",
  name: "Models",
  apiVersion: PLUGIN_API_VERSION,
  // While the page is off, the menu keeps the Models item locked and says what to turn on:
  // the server's AI Gateway module, which serves it.
  requires: { type: "config-module", module: "AI Gateway" },
  contributions: [
    {
      // Organization overview: the Models card.
      type: "resource-summary",
      id: "models-summary",
      order: 25,
      title: "Models",
      description: "Named models agents call, routed across LLM providers.",
      icon: Cpu,
      alwaysShow: true,
      useActivation: useCanReadModels,
      useSummary: useModelsSummary,
    },
    ...routeContributions,
    {
      type: "nav-item",
      id: "nav",
      level: "org",
      section: "models",
      // Before LLM providers (20).
      order: 10,
      label: "Model catalog",
      icon: Cpu,
      route: models,
      useActivation: useCanReadModels,
    },
  ],
};
