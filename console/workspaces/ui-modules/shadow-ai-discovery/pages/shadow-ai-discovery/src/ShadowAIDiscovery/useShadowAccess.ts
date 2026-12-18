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
  /** May see sources (without secrets), scans and unmanaged agents. */
  canRead: boolean;
  /** May add sources, start scans and generate scan commands. */
  canCreate: boolean;
  /** May edit and test sources, upload inventories and scan results, and cancel scans. */
  canUpdate: boolean;
  /** May delete sources, scans and unmanaged agents. */
  canDelete: boolean;
  /**
   * May onboard an unmanaged agent: onboarding creates an external agent (agent create)
   * and links the unmanaged agent to it (update).
   */
  canOnboard: boolean;
}

/** What the page's parts get: the write permissions, one per button. */
export type ShadowWriteAccess = Pick<ShadowAccess, "canCreate" | "canUpdate" | "canDelete">;

/** No write permission: the page is read-only. */
export const NO_WRITE_ACCESS: ShadowWriteAccess = {
  canCreate: false,
  canUpdate: false,
  canDelete: false,
};

/**
 * What the caller may do in Shadow AI Discovery (Agent Manager Admins, by
 * default). Each button shows when the caller has the permission of the route
 * it calls; the service checks that permission again. Every list needs read.
 */
export function useShadowAccess(): ShadowAccess {
  const canRead = useFeatureAccess("shadow_ai_discovery_finding_read");
  const canCreate = useFeatureAccess("shadow_ai_discovery_finding_create");
  const canUpdate = useFeatureAccess("shadow_ai_discovery_finding_update");
  const canDelete = useFeatureAccess("shadow_ai_discovery_finding_delete");
  const canCreateAgent = useFeatureAccess("agent_create");
  // The console resolves access before it renders pages.
  return {
    resolved: true,
    canRead,
    canCreate,
    canUpdate,
    canDelete,
    canOnboard: canUpdate && canCreateAgent,
  };
}
