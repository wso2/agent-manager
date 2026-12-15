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
import { Alert, ListingTable, Stack } from "@wso2/oxygen-ui";
import { KeyRound } from "@wso2/oxygen-ui-icons-react";
import {
  llmProviderAPIKeyName,
  useCreateLLMProviderAPIKey,
  useListLLMProviders,
  useLLMProvidersAPIKeys,
  useLLMProvidersGatewayConfigs,
  useRevokeLLMProviderAPIKey,
} from "@agent-management-platform/api-client";
import {
  APIKeysManager,
  isApiKeyAuthEnabled,
  type APIKeyOwner,
  type CreateAPIKeyInput,
  type ManagedAPIKey,
} from "@agent-management-platform/shared-component";
import type { CredentialsTabProps } from "@agent-management-platform/types";

/** The most LLM service providers whose keys the page lists; the rest are on their own pages. */
const PROVIDER_LIMIT = 100;

/**
 * The Credentials page's API Keys tab: the keys of every LLM service provider that takes API
 * keys, listed together, each beside its provider. The AI Gateway keeps a provider's gateway
 * settings and keys, so it adds this tab to the page (PLUGIN_PAGE_TABS.credentials).
 */
export function CredentialsAPIKeysTab({ orgName: orgId }: CredentialsTabProps) {
  const list = useListLLMProviders({ orgName: orgId }, { limit: PROVIDER_LIMIT });
  const allIds = useMemo(() => (list.data?.providers ?? []).map((p) => p.id), [list.data]);
  const gatewayConfigs = useLLMProvidersGatewayConfigs(orgId, allIds);
  // A provider with API-key authentication off has no keys to manage, as on its own page.
  const providers = (list.data?.providers ?? []).filter((p) =>
    isApiKeyAuthEnabled(gatewayConfigs.configs.get(p.id)?.security),
  );
  const providerIds = providers.map((p) => p.id);
  const { keys, isLoading, isError } = useLLMProvidersAPIKeys(orgId, providerIds);
  const { mutateAsync: createKey, isPending: isCreating } = useCreateLLMProviderAPIKey();
  const { mutate: revokeKey, isPending: isRevoking } = useRevokeLLMProviderAPIKey();
  const truncated = (list.data?.total ?? 0) > (list.data?.providers.length ?? 0);

  const owners: APIKeyOwner[] = providers.map((p) => ({ id: p.id, label: p.name }));
  const managed: ManagedAPIKey[] = keys.map(({ providerId, ...key }) => ({
    ...key,
    ownerId: providerId,
  }));
  const loading = list.isLoading || gatewayConfigs.isLoading || isLoading;
  const failed = list.isError || gatewayConfigs.isError || isError;

  const handleCreate = async ({ ownerId = "", displayName, expiresAt }: CreateAPIKeyInput) => {
    if (!providerIds.includes(ownerId)) return undefined;
    const res = await createKey({
      params: { orgName: orgId, providerId: ownerId },
      body: { name: llmProviderAPIKeyName(ownerId), displayName, expiresAt },
    });
    return res.apiKey;
  };
  const handleRevoke = (keyName: string, key: ManagedAPIKey) => {
    if (key.ownerId) revokeKey({ orgName: orgId, providerId: key.ownerId, keyName });
  };

  const truncatedAlert = truncated && (
    <Alert severity="info">
      {`Showing the API keys of the first ${PROVIDER_LIMIT} LLM service providers. Manage the ` +
        "others' keys from their own pages."}
    </Alert>
  );

  // Also when the list is truncated: with no eligible provider shown, there is nothing to create
  // a key on.
  if (!loading && !failed && owners.length === 0 && managed.length === 0) {
    return (
      <Stack spacing={2}>
        {truncatedAlert}
        <ListingTable.Container disablePaper>
          <ListingTable.EmptyState
            illustration={<KeyRound size={64} />}
            title="No LLM service providers use API keys yet"
            description="Turn on API key authentication on an LLM service provider to create keys for it."
          />
        </ListingTable.Container>
      </Stack>
    );
  }

  return (
    <Stack spacing={2}>
      {truncatedAlert}
      <APIKeysManager
        keys={managed}
        isLoading={loading}
        isError={failed}
        isCreating={isCreating}
        isRevoking={isRevoking}
        emptyDescription="Create an API key to authenticate requests to an LLM service provider."
        onCreate={handleCreate}
        onRevoke={handleRevoke}
        owners={owners}
        ownerLabel="LLM Service Provider"
        listEmptyState
        searchPlaceholder="Search API keys"
      />
    </Stack>
  );
}
