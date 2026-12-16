/**
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

import { useFeatureManagement } from "../FeatureManagementProvider";

export interface CredentialsFeatures {
  /** Show the organization's Credentials page: some tab is visible. */
  canView: boolean;
  /** The OAuth2 keys tab: list and view. */
  canViewOAuth2Keys: boolean;
  /** Registering a key also needs the key managers to choose from. */
  canCreateOAuth2Keys: boolean;
  /** Updating a key reads its key manager's key form too. */
  canUpdateOAuth2Keys: boolean;
  canDeleteOAuth2Keys: boolean;
  /** Getting an access token with a key, which also takes its consumer secret. */
  canGetOAuth2KeyTokens: boolean;
  /** The API keys tab: LLM service providers' keys, which need the key permission to list. */
  canViewAPIKeys: boolean;
}

/** The org Credentials page's tabs: OAuth2 keys, and LLM service providers' API keys. */
export function useCredentialsFeatures(): CredentialsFeatures {
  const { hasAccess } = useFeatureManagement();
  const canViewOAuth2Keys = hasAccess("oauth2_key_read");
  const canViewAPIKeys = hasAccess("llm_provider_api_key_manage");
  return {
    // Each tab follows its own access, so a user who manages only provider keys reaches theirs.
    canView: canViewOAuth2Keys || canViewAPIKeys,
    canViewOAuth2Keys,
    canCreateOAuth2Keys:
      canViewOAuth2Keys && hasAccess("oauth2_key_create") && hasAccess("key_manager_read"),
    canUpdateOAuth2Keys:
      canViewOAuth2Keys && hasAccess("oauth2_key_update") && hasAccess("key_manager_read"),
    canDeleteOAuth2Keys: canViewOAuth2Keys && hasAccess("oauth2_key_delete"),
    canGetOAuth2KeyTokens: canViewOAuth2Keys && hasAccess("oauth2_key_token_manage"),
    canViewAPIKeys,
  };
}
