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
// `load`, which keeps them in their own chunk.
import { BookOpen } from "@wso2/oxygen-ui-icons-react";
import { useFeatureAccess } from "@agent-management-platform/feature-management";
import {
  absoluteRouteMap,
  PLUGIN_API_VERSION,
  type PluginManifest,
} from "@agent-management-platform/types";

const catalogRoute = absoluteRouteMap.children.org.children.catalog;

/** The catalog is for organization admins: it needs catalog_item:read, which only Admin holds. */
const useCatalogActivation = () => useFeatureAccess("catalog_item_read");

export const catalogPlugin: PluginManifest = {
  id: "catalog",
  name: "Catalog",
  apiVersion: PLUGIN_API_VERSION,
  useActivation: useCatalogActivation,
  contributions: [
    {
      type: "route",
      id: "page",
      level: "org",
      path: catalogRoute.path + "/*",
      load: () => import("./index").then((m) => ({ default: m.Catalog })),
    },
    {
      type: "nav-item",
      id: "nav",
      level: "org",
      // Right under Home (5), above Projects (20).
      section: "main",
      order: 7,
      label: "Catalog",
      icon: BookOpen,
      route: catalogRoute,
    },
  ],
};
