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

import { useMemo } from "react";
import { useParams } from "react-router-dom";
import {
  llmProviderAPIKeyName,
  useCreateLLMProviderAPIKey,
  useListLLMProviders,
  useLLMProvidersAPIKeys,
  useRevokeLLMProviderAPIKey,
} from "@agent-management-platform/api-client";
import { isApiKeyAuthEnabled } from "@agent-management-platform/shared-component";
import { useFeatureManagement } from "@agent-management-platform/feature-management";
import type { APIKeySource } from "@agent-management-platform/types";

/** The most providers one list request returns. */
const PROVIDER_LIMIT = 100;

/**
 * The organization's LLM service providers as an API key source for the Credentials page:
 * each provider that uses API-key authentication, and its keys.
 */
export function useLLMProviderAPIKeySource(): APIKeySource {
  const { orgId = "" } = useParams<{ orgId: string }>();
  const { hasAccess } = useFeatureManagement();
  const list = useListLLMProviders({ orgName: orgId }, { limit: PROVIDER_LIMIT });
  // A provider with API-key authentication off has no keys to manage, as on its own page.
  const providers = useMemo(
    () => (list.data?.providers ?? []).filter((p) => isApiKeyAuthEnabled(p.security)),
    [list.data],
  );
  const providerIds = useMemo(() => providers.map((p) => p.uuid), [providers]);
  const { keys, isLoading, isError } = useLLMProvidersAPIKeys(orgId, providerIds);
  const { mutateAsync: createKey, isPending: isCreating } = useCreateLLMProviderAPIKey();
  const { mutate: revokeKey, isPending: isRevoking } = useRevokeLLMProviderAPIKey();
  const truncated = (list.data?.total ?? 0) > (list.data?.providers.length ?? 0);

  return {
    resources: providers.map((p) => ({ id: p.uuid, label: p.name })),
    keys: keys.map((k) => ({ ...k, resourceId: k.providerId })),
    isLoading: list.isLoading || isLoading,
    isError: list.isError || isError,
    canManage: hasAccess("llm_provider_api_key_manage"),
    isCreating,
    isRevoking,
    create: async (providerId, { displayName, expiresAt }) => {
      const provider = providers.find((p) => p.uuid === providerId);
      if (!provider) return undefined;
      const res = await createKey({
        params: { orgName: orgId, providerId },
        body: { name: llmProviderAPIKeyName(provider.id), displayName, expiresAt },
      });
      return res.apiKey;
    },
    revoke: (providerId, keyName) => revokeKey({ orgName: orgId, providerId, keyName }),
    notice: truncated
      ? `Showing the API keys of the first ${PROVIDER_LIMIT} LLM service providers. Manage the ` +
        "others' keys from their own pages."
      : undefined,
  };
}
