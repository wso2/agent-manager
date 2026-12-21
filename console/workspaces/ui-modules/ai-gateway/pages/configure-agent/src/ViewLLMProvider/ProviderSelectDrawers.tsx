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

import React, { type Dispatch, type SetStateAction } from "react";
import type {
  CatalogLLMProviderEntry,
  LLMRoutingConfig,
  ListCatalogLLMProvidersResponse,
  ProviderConfig,
} from "@agent-management-platform/types";
import { ProviderSelectDrawer, type ProviderOption } from "../ProviderSelectDrawer";
import { addRoutingProvider, swapRoutingProviders } from "../utils/routing";

export interface ProviderSelectDrawersProps {
  canWrite: boolean;
  /** A save in flight: nothing edits the routing meanwhile. */
  saving: boolean;
  selectedEnvName: string;
  catalogData: ListCatalogLLMProvidersResponse | undefined;
  templateMap: Map<string, { displayName: string; logoUrl?: string }>;
  /** The saved provider configuration of the selected environment. */
  providerConfig: ProviderConfig | undefined;
  catalogProvider: CatalogLLMProviderEntry | undefined;
  pendingProviderByEnv: Record<string, string>;
  /** Every provider in the catalog, for the main provider's drawer. */
  providers: ProviderOption[];
  providerDrawerOpen: boolean;
  setProviderDrawerOpen: (open: boolean) => void;
  handleSelectProvider: (uuid: string) => void;
  effectiveRouting: LLMRoutingConfig | null;
  setRoutingByEnv: Dispatch<SetStateAction<Record<string, LLMRoutingConfig | null>>>;
  routingPrimary: CatalogLLMProviderEntry | undefined;
  routedDrawerFor: string | null;
  setRoutedDrawerFor: (handle: string | null) => void;
  routedSwapCandidates: ProviderOption[];
  addProviderOpen: boolean;
  setAddProviderOpen: (open: boolean) => void;
  addProviderCandidates: ProviderOption[];
}

/**
 * The drawers that pick a provider: the main one, the one a routed provider is replaced with,
 * and one to add to the routing.
 */
export const ProviderSelectDrawers: React.FC<ProviderSelectDrawersProps> = ({
  canWrite,
  saving,
  selectedEnvName,
  catalogData,
  templateMap,
  providerConfig,
  catalogProvider,
  pendingProviderByEnv,
  providers,
  providerDrawerOpen,
  setProviderDrawerOpen,
  handleSelectProvider,
  effectiveRouting,
  setRoutingByEnv,
  routingPrimary,
  routedDrawerFor,
  setRoutedDrawerFor,
  routedSwapCandidates,
  addProviderOpen,
  setAddProviderOpen,
  addProviderCandidates,
}) => (
  <>
    {canWrite && (
    <ProviderSelectDrawer
      open={providerDrawerOpen}
      onClose={() => setProviderDrawerOpen(false)}
      providers={providers}
      templateMap={templateMap}
      selectedUuid={
        pendingProviderByEnv[selectedEnvName] ??
        (catalogProvider ? catalogData?.entries?.find(
          (e) => e.handle === providerConfig?.providerName,
        )?.uuid : undefined)
      }
      subtitle="Choose the catalog provider for this agent."
      onSelect={handleSelectProvider}
    />
    )}

    {canWrite && effectiveRouting && (
      <ProviderSelectDrawer
        open={routedDrawerFor !== null}
        onClose={() => setRoutedDrawerFor(null)}
        providers={routedSwapCandidates}
        templateMap={templateMap}
        selectedUuid={
          routedDrawerFor
            ? catalogData?.entries?.find((e) => e.handle === routedDrawerFor)?.uuid
            : undefined
        }
        subtitle={
          "Choose the provider this routing sends these requests to. A provider of "
          + "another type serves other models: choose them again in the routing below."
        }
        onSelect={(uuid) => {
          const current = routedDrawerFor;
          const next = catalogData?.entries?.find((e) => e.uuid === uuid)?.handle;
          if (saving || !selectedEnvName || !current || !next || !effectiveRouting) return;
          if (next !== current) {
            // Another template serves other models: leave them to choose again.
            const templateOf = (handle: string) =>
              catalogData?.entries?.find((e) => e.handle === handle)?.template;
            setRoutingByEnv((prev) => ({
              ...prev,
              [selectedEnvName]: swapRoutingProviders(
                effectiveRouting,
                { [current]: next },
                templateOf(next) !== templateOf(current),
              ),
            }));
          }
          setRoutedDrawerFor(null);
        }}
      />
    )}

    {canWrite && routingPrimary && (
      <ProviderSelectDrawer
        open={addProviderOpen}
        onClose={() => setAddProviderOpen(false)}
        providers={addProviderCandidates}
        templateMap={templateMap}
        selectedUuid={undefined}
        subtitle={
          "Choose a provider to route requests to as well, then choose its model in the "
          + "routing below."
        }
        onSelect={(uuid) => {
          const next = catalogData?.entries?.find((e) => e.uuid === uuid)?.handle;
          if (saving || !selectedEnvName || !next) return;
          setRoutingByEnv((prev) => ({
            ...prev,
            [selectedEnvName]: addRoutingProvider(
              effectiveRouting,
              routingPrimary.handle,
              next,
            ),
          }));
          setAddProviderOpen(false);
        }}
      />
    )}
  </>
);
