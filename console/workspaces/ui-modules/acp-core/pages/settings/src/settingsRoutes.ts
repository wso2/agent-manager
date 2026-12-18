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

import { absoluteRouteMap } from "@agent-management-platform/types";
import { hasIdentityAdmin } from "@agent-management-platform/auth";
import { useFeatureManagement } from "@agent-management-platform/feature-management";

/**
 * Accessor for the `settings` subtree of the generated absolute route map.
 * The generated map is fully typed (every path/wildPath is preserved in its
 * declaration), so this needs no cast.
 */
export const settingsRoute = absoluteRouteMap.children.org.children.settings;

export interface IdentityVisibility {
  users: boolean;
  roles: boolean;
  groups: boolean;
}

/** Whether the user can open the LLM provider templates settings. */
export function useCanReadLLMProviderTemplates(): boolean {
  return useFeatureManagement().hasAccess("llm_provider_template_read");
}

/**
 * Which identity settings tabs the user can open, from the shared feature access. None without
 * ThunderID to hold the users, groups and roles (file sign-in, or another OpenID Connect provider).
 */
export function useIdentityVisibility(): IdentityVisibility {
  const { hasAccess } = useFeatureManagement();
  return {
    users: hasIdentityAdmin && hasAccess("member_read"),
    roles: hasIdentityAdmin && hasAccess("role_read"),
    groups: hasIdentityAdmin && hasAccess("group_read"),
  };
}

/** Whether Settings has a page the user can open: an identity page, or the templates. */
export function useSettingsVisible(): boolean {
  const { users, roles, groups } = useIdentityVisibility();
  const canReadTemplates = useCanReadLLMProviderTemplates();
  return users || roles || groups || canReadTemplates;
}
