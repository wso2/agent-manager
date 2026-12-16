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

/* eslint-disable max-len -- commented-out code, kept as it was */
// [agent-model-binding] Agents calling Models is held for the next cut: uncomment to restore.
// Carried from the earlier Models UI, which bound a Model in the agent's model configuration
// (Model, endpoint and Model key). Its entry points were the Add/View model configuration pages
// (a Provider | Model choice), the configurations table's Type column and the agent map's Models arm.
//
// import { useFeatureAccess } from "@agent-management-platform/feature-management";
// import { useIsUIPageInstalled } from "@agent-management-platform/views";
//
// /** The Models page's "<module>/<plugin id>" in the UI manifest. */
// export const MODELS_PAGE_KEY = "ai-gateway/models";
//
// /**
//  * Whether the caller can use Models here: the Models page is on and they hold
//  * model_read. The Model option of a model configuration and links to a Model
//  * show only then.
//  */
// export function useModelsAvailable(): boolean {
//   const pageInstalled = useIsUIPageInstalled(MODELS_PAGE_KEY);
//   const canRead = useFeatureAccess("model_read");
//   return pageInstalled === true && canRead;
// }
