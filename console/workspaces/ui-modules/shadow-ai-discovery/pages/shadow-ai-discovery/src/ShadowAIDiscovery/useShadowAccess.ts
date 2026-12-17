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

export interface ShadowAccess {
  /** Whether the scope sets are known yet. */
  resolved: boolean;
  /** May see platforms (without secrets), scans and unmanaged agents. */
  canRead: boolean;
  /** May add platforms, run scans and review agents. */
  canManage: boolean;
}

/**
 * What the caller may do in Shadow AI Discovery (Agent Manager Admins, by
 * default). The service checks each route's own scope; the console only hides
 * what would fail. Managing takes the create, update and delete scopes
 * together: one flow often needs more than one (a scan command is created,
 * then its results are uploaded), and a role with only some of them sees the
 * page read-only.
 */
export function useShadowAccess(): ShadowAccess {
  const canRead = useFeatureAccess("shadow_ai_discovery_finding_read");
  const canCreate = useFeatureAccess("shadow_ai_discovery_finding_create");
  const canUpdate = useFeatureAccess("shadow_ai_discovery_finding_update");
  const canDelete = useFeatureAccess("shadow_ai_discovery_finding_delete");
  const canManage = canCreate && canUpdate && canDelete;
  // The console resolves access before it renders pages.
  return { resolved: true, canRead: canRead || canManage, canManage };
}
