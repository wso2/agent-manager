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

import { useFeatureAccess } from "@agent-management-platform/feature-management";
import { useIsUIPageInstalled } from "@agent-management-platform/views";

/** The Models page's "<module>/<plugin id>" in the UI manifest. */
export const MODELS_PAGE_KEY = "ai-gateway/models";

/**
 * Whether the Models feature is on in this deployment (its page is listed),
 * whatever the caller may read. Gates choices that only make sense with Models,
 * such as making a provider Models only.
 */
export function useModelsFeatureOn(): boolean {
  return useIsUIPageInstalled(MODELS_PAGE_KEY) === true;
}

/**
 * Whether the caller can see Models: the Models page is on and they hold
 * model_read. Model UI on provider pages (the "Used by models" tab, links to
 * a Model) shows only then.
 */
export function useModelsPageAvailable(): boolean {
  const pageInstalled = useIsUIPageInstalled(MODELS_PAGE_KEY);
  const canRead = useFeatureAccess("model_read");
  return pageInstalled === true && canRead;
}
