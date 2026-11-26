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

import type { ReactNode } from "react";
import { Alert, ListingTable, Stack } from "@wso2/oxygen-ui";
import { KeyRound } from "@wso2/oxygen-ui-icons-react";
import {
  APIKeysManager,
  type APIKeyOwner,
  type CreateAPIKeyInput,
  type ManagedAPIKey,
} from "@agent-management-platform/shared-component";
import { useAPIKeySources, type APIKeySourceOption } from "@agent-management-platform/views";
import type { APIKeySource } from "@agent-management-platform/types";

interface CollectedSource {
  option: APIKeySourceOption;
  source: APIKeySource;
}

/** Runs one source's hook in its own component, so each hook keeps a stable call order. */
function SourceProbe({
  option,
  children,
}: {
  option: APIKeySourceOption;
  children: (source: APIKeySource) => ReactNode;
}) {
  return <>{children(option.useSource())}</>;
}

/** Runs every source's hook, one probe inside the next, then renders with all of them. */
function CollectSources({
  options,
  collected,
  children,
}: {
  options: APIKeySourceOption[];
  collected: CollectedSource[];
  children: (sources: CollectedSource[]) => ReactNode;
}) {
  if (options.length === 0) return <>{children(collected)}</>;
  const [option, ...rest] = options;
  return (
    <SourceProbe key={option.key} option={option}>
      {(source) => (
        <CollectSources options={rest} collected={[...collected, { option, source }]}>
          {children}
        </CollectSources>
      )}
    </SourceProbe>
  );
}

function APIKeysList({ sources }: { sources: CollectedSource[] }) {
  // A resource's owner id in the list is unique across sources; it finds the resource again.
  const resourceOf = new Map<string, { source: APIKeySource; resourceId: string }>();
  const owners: APIKeyOwner[] = [];
  const keys: ManagedAPIKey[] = [];
  sources.forEach(({ option, source }, i) => {
    const ownerId = (resourceId: string) => `${i}/${resourceId}`;
    for (const r of source.resources) {
      resourceOf.set(ownerId(r.id), { source, resourceId: r.id });
      owners.push({
        id: ownerId(r.id),
        label: `${r.label} · ${option.resourceType}`,
        // Access is per source: a user may manage one module's keys and only read another's.
        manageable: source.canManage,
      });
    }
    for (const { resourceId, ...key } of source.keys) {
      if (!resourceOf.has(ownerId(resourceId))) {
        resourceOf.set(ownerId(resourceId), { source, resourceId });
      }
      keys.push({ ...key, ownerId: ownerId(resourceId) });
    }
  });
  const notices = sources.flatMap(({ source }) => (source.notice ? [source.notice] : []));
  const isLoading = sources.some(({ source }) => source.isLoading);
  const isError = sources.some(({ source }) => source.isError);

  const handleCreate = async ({ ownerId = "", ...input }: CreateAPIKeyInput) => {
    const target = resourceOf.get(ownerId);
    return target ? target.source.create(target.resourceId, input) : undefined;
  };
  const handleRevoke = (keyName: string, key: ManagedAPIKey) => {
    const target = resourceOf.get(key.ownerId ?? "");
    target?.source.revoke(target.resourceId, keyName);
  };

  if (!isLoading && !isError && owners.length === 0 && keys.length === 0 && !notices.length) {
    const resourceTypes = sources.map(({ option }) => option.resourceType).join(", ");
    return (
      <ListingTable.Container disablePaper>
        <ListingTable.EmptyState
          illustration={<KeyRound size={64} />}
          title="No resources use API keys yet"
          description={`Turn on API key authentication on a resource to create keys for it: ${resourceTypes}.`}
        />
      </ListingTable.Container>
    );
  }

  return (
    <Stack spacing={2}>
      {notices.map((notice) => (
        <Alert key={notice} severity="info">
          {notice}
        </Alert>
      ))}
      <APIKeysManager
        keys={keys}
        isLoading={isLoading}
        isError={isError}
        isCreating={sources.some(({ source }) => source.isCreating)}
        isRevoking={sources.some(({ source }) => source.isRevoking)}
        emptyDescription="Create an API key to authenticate requests to a resource."
        onCreate={handleCreate}
        onRevoke={handleRevoke}
        readOnly={!sources.some(({ source }) => source.canManage)}
        owners={owners}
        ownerLabel="Resource"
        listEmptyState
        searchPlaceholder="Search API keys"
      />
    </Stack>
  );
}

/**
 * The Credentials page's API keys: those of every resource whose module contributes an
 * `api-key-source`, listed together, each beside its resource.
 */
export function APIKeysTab() {
  const options = useAPIKeySources();
  return (
    <CollectSources options={options} collected={[]}>
      {(sources) => <APIKeysList sources={sources} />}
    </CollectSources>
  );
}
