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

import { useEffect, useState } from "react";
import { Box, ListingTable, Stack, TablePagination, Typography } from "@wso2/oxygen-ui";
import { KeyRound } from "@wso2/oxygen-ui-icons-react";
import {
  llmProviderAPIKeyName,
  useCreateLLMProviderAPIKey,
  useListOrgLLMProviderAPIKeys,
  useRevokeLLMProviderAPIKey,
  useRotateLLMProviderAPIKey,
} from "@agent-management-platform/api-client";
import { APIKeysManager } from "@agent-management-platform/shared-component";

interface CredentialsAPIKeysTabProps {
  orgName: string;
}

/**
 * The Credentials page's API Keys tab: the keys of every LLM service provider that takes API
 * keys, one section for each provider, each the same key manager as the provider's own API Keys
 * tab. One request lists a page of them; creating, revoking and regenerating a key go to its
 * provider.
 */
export function CredentialsAPIKeysTab({ orgName }: CredentialsAPIKeysTabProps) {
  const [page, setPage] = useState(0);
  const [rowsPerPage, setRowsPerPage] = useState(5);
  // A page of the providers with API-key authentication on, ordered by name.
  const { data, isLoading, isError } = useListOrgLLMProviderAPIKeys(
    { orgName },
    { limit: rowsPerPage, offset: page * rowsPerPage },
  );
  const total = data?.total ?? 0;
  // A page that no longer exists (providers turned API keys off meanwhile) goes back to the first.
  useEffect(() => {
    if (page !== 0 && page * rowsPerPage >= total && data) setPage(0);
  }, [data, page, rowsPerPage, total]);
  const { mutateAsync: createKey, isPending: isCreating } = useCreateLLMProviderAPIKey();
  const { mutate: revokeKey, isPending: isRevoking } = useRevokeLLMProviderAPIKey();
  const { mutateAsync: rotateKey, isPending: isRotating } = useRotateLLMProviderAPIKey();

  const providers = data?.providers ?? [];
  const emptyDescription = "Create an API key to authenticate requests to this LLM service provider.";

  // While loading, or when the list failed, the key manager shows its own skeleton or error.
  if (isLoading || isError) {
    return (
      <APIKeysManager
        keys={undefined}
        isLoading={isLoading}
        isError={isError}
        isCreating={false}
        emptyDescription={emptyDescription}
        onCreate={async () => undefined}
        onRevoke={() => undefined}
        readOnly
      />
    );
  }

  // With no provider that takes API keys, there is nothing to create a key on.
  if (total === 0) {
    return (
      <ListingTable.Container disablePaper>
        <ListingTable.EmptyState
          illustration={<KeyRound size={64} />}
          title="No LLM service providers use API keys yet"
          description="Turn on API key authentication on an LLM service provider to create keys for it."
        />
      </ListingTable.Container>
    );
  }

  return (
    <Stack spacing={3}>
      {providers.map((p) => (
        <Box key={p.providerId} component="section" aria-label={p.providerName}>
          <Typography variant="h6" sx={{ px: 2, pt: 1 }}>
            {p.providerName}
          </Typography>
          <APIKeysManager
            keys={p.keys}
            isLoading={false}
            isCreating={isCreating}
            isRevoking={isRevoking}
            isRotating={isRotating}
            emptyDescription={emptyDescription}
            onCreate={async ({ displayName, expiresAt }) => {
              const res = await createKey({
                params: { orgName, providerId: p.providerId },
                body: { name: llmProviderAPIKeyName(p.providerId), displayName, expiresAt },
              });
              return res.apiKey;
            }}
            onRevoke={(keyName) => revokeKey({ orgName, providerId: p.providerId, keyName })}
            onRotate={async (keyName) => {
              const res = await rotateKey({
                params: { orgName, providerId: p.providerId, keyName },
                body: {},
              });
              return res.apiKey;
            }}
          />
        </Box>
      ))}
      {total > 5 && (
        <TablePagination
          component="div"
          count={total}
          page={page}
          rowsPerPage={rowsPerPage}
          onPageChange={(_e, newPage) => setPage(newPage)}
          onRowsPerPageChange={(e) => {
            setRowsPerPage(parseInt(e.target.value, 10));
            setPage(0);
          }}
          rowsPerPageOptions={[5, 10, 25]}
        />
      )}
    </Stack>
  );
}
