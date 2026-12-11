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

import { useFeatureManagement } from "../FeatureManagementProvider";

export interface CredentialsFeatures {
  /** The OAuth2 keys tab: list and view. */
  canViewOAuth2Keys: boolean;
  /** Registering a key also needs the identity providers to choose from. */
  canCreateOAuth2Keys: boolean;
  /** Updating a key reads its identity provider's key form too. */
  canUpdateOAuth2Keys: boolean;
  canDeleteOAuth2Keys: boolean;
  /** Getting an access token with a key, which also takes its consumer secret. */
  canGetOAuth2KeyTokens: boolean;
  /**
   * The API keys tab: LLM service providers' keys, which the AI Gateway keeps. Listing them needs
   * the key permission, and telling which providers take keys needs their gateway settings.
   */
  canViewAPIKeys: boolean;
}

/** The org Credentials page's tabs: OAuth2 keys, and LLM service providers' API keys. */
export function useCredentialsFeatures(): CredentialsFeatures {
  const { hasAccess } = useFeatureManagement();
  const canViewOAuth2Keys = hasAccess("oauth2_key_read");
  return {
    canViewOAuth2Keys,
    canCreateOAuth2Keys:
      canViewOAuth2Keys && hasAccess("oauth2_key_create") && hasAccess("identity_provider_read"),
    canUpdateOAuth2Keys:
      canViewOAuth2Keys && hasAccess("oauth2_key_update") && hasAccess("identity_provider_read"),
    canDeleteOAuth2Keys: canViewOAuth2Keys && hasAccess("oauth2_key_delete"),
    canGetOAuth2KeyTokens: canViewOAuth2Keys && hasAccess("oauth2_key_token_manage"),
    canViewAPIKeys:
      hasAccess("llm_provider_read") &&
      hasAccess("llm_provider_gateway_read") &&
      hasAccess("llm_provider_api_key_manage"),
  };
}
