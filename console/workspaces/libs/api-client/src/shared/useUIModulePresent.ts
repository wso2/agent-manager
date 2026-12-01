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

import { useIsUIModuleInstalled } from "@agent-management-platform/views";

/**
 * Whether a UI module is present (installed and not left out by the
 * server UI manifest). A module's query hooks AND their `enabled` with this, so no
 * page, in that module or another, can make the module's calls without it.
 * Still detecting counts as absent: the queries start once it is known.
 */
export function useUIModulePresent(moduleId: string): boolean {
  return useIsUIModuleInstalled(moduleId) === true;
}
