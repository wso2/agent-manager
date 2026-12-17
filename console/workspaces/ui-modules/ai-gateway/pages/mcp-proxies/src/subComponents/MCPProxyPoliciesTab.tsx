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

import { useCallback, useMemo } from "react";
import {
  useMCPPoliciesCatalog,
  type MCPPolicyDefinition,
} from "@agent-management-platform/api-client";
import type {
  ManagedStatus,
  MCPEndpointConfig,
  MCPProxy,
  MCPProxyPolicy,
} from "@agent-management-platform/types";
import {
  managedLockReason,
  PolicyListSection,
  type PolicySelection,
} from "@agent-management-platform/shared-component";
import { Alert, Stack } from "@wso2/oxygen-ui";
import { useResourceAccess } from "@agent-management-platform/feature-management";
import { MANAGED_MCP_POLICY_NAMES } from "../constants";

function isManagedMCPPolicy(name: string): boolean {
  return MANAGED_MCP_POLICY_NAMES.includes(name);
}

function mcpPoliciesToSelections(
  policies: MCPProxyPolicy[],
): PolicySelection[] {
  return policies.map((policy) => ({
    name: policy.name,
    version: policy.version,
    displayName: policy.displayName,
    settings: policy.params,
  }));
}

function selectionsToMCPPolicies(
  selections: PolicySelection[],
): MCPProxyPolicy[] {
  return selections.map((selection) => ({
    name: selection.name,
    version: selection.version,
    displayName: selection.displayName,
    params: selection.settings,
  }));
}

export type MCPProxyPoliciesTabProps = {
  config: MCPEndpointConfig | undefined;
  selectedEndpointId: string;
  orgName?: string;
  onUpdate: (fields: Partial<MCPEndpointConfig>) => Promise<MCPProxy>;
  isUpdating: boolean;
  /** Set when an AI Gateway manages the proxy; the tab is then read only. */
  managed?: ManagedStatus;
};

export function MCPProxyPoliciesTab({
  config,
  orgName,
  onUpdate,
  isUpdating,
  managed,
}: MCPProxyPoliciesTabProps) {
  const access = useResourceAccess("mcp_proxy");
  // A proxy an AI Gateway manages is read only here.
  const canWrite = access.canWrite && !managed;
  const {
    data: catalogData,
    isLoading: isLoadingCatalog,
    error: catalogError,
  } = useMCPPoliciesCatalog(orgName);

  // The selected environment's policies (all of them, including managed ones the
  // other tabs own). Edits are persisted immediately to that environment's block.
  const policies = useMemo(() => config?.policies ?? [], [config?.policies]);

  const onPoliciesChange = useCallback(
    (nextPolicies: MCPProxyPolicy[]) => {
      void onUpdate({ policies: nextPolicies }).catch(() => undefined);
    },
    [onUpdate],
  );

  const visibleSelections = useMemo(
    () =>
      mcpPoliciesToSelections(
        policies.filter((policy) => !isManagedMCPPolicy(policy.name)),
      ),
    [policies],
  );

  const replacePolicy = useCallback(
    (nextSelection: PolicySelection) => {
      const nextPolicies = [...policies];
      const existingPolicyIndex = nextPolicies.findIndex(
        (policy) =>
          policy.name === nextSelection.name &&
          policy.version === nextSelection.version,
      );
      const mcpPolicy = selectionsToMCPPolicies([nextSelection])[0];

      if (existingPolicyIndex >= 0) {
        nextPolicies[existingPolicyIndex] = mcpPolicy;
        onPoliciesChange(nextPolicies);
      } else {
        onPoliciesChange([...policies, mcpPolicy]);
      }
    },
    [onPoliciesChange, policies],
  );

  const removePolicy = useCallback(
    (name: string, version: string) => {
      onPoliciesChange(
        policies.filter(
          (policy) => policy.name !== name || policy.version !== version,
        ),
      );
    },
    [onPoliciesChange, policies],
  );

  const reorderPolicies = useCallback(
    (nextVisible: PolicySelection[]) => {
      const reorderedVisible = selectionsToMCPPolicies(nextVisible);
      let visibleIdx = 0;
      const merged = policies.map((policy) => {
        if (isManagedMCPPolicy(policy.name)) {
          return policy;
        }
        const next = reorderedVisible[visibleIdx++];
        return next ?? policy;
      });
      onPoliciesChange(merged);
    },
    [onPoliciesChange, policies],
  );

  return (
    <Stack spacing={2}>
      {managed && <Alert severity="info">{managedLockReason(managed)}</Alert>}
      <PolicyListSection
        policies={visibleSelections}
        onAdd={replacePolicy}
        onEdit={replacePolicy}
        onRemove={removePolicy}
        onReorder={reorderPolicies}
        readOnly={!canWrite || isUpdating || !config}
        catalogData={catalogData}
        isLoadingCatalog={isLoadingCatalog}
        catalogError={catalogError}
        filterPolicies={(items) =>
          items.filter((policy) => !isManagedMCPPolicy(policy.name))
        }
        getPolicyDefinitionVersion={(policy) =>
          (policy as MCPPolicyDefinition).policyHubVersion ?? policy.version
        }
        getPolicyUnavailableReason={(policy) =>
          (policy as MCPPolicyDefinition).unavailableReason
        }
        title="Policies"
        description="Add policies to this server and drag to change their execution order."
        addButtonLabel="Add policy"
        drawerAddTitle="Add Policy"
        drawerEditTitle="Edit Policy"
        drawerAddSubtitle="Choose a policy to configure advanced options."
        drawerEditSubtitle="Update the policy configuration."
        policyNoun="policy"
        loadingLabel="Loading policies..."
        searchPlaceholder="Search policies"
        catalogErrorLabel="Failed to load policies."
        emptySearchTitle="No policies match your search"
        emptyCatalogTitle="No policies available"
        emptyCatalogDescription="The policy hub lists no MCP policies."
      />
    </Stack>
  );
}

export default MCPProxyPoliciesTab;
