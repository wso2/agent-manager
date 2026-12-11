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

import type { LLMProviderTabProps } from "@agent-management-platform/types";
import { useGetLLMProvider } from "@agent-management-platform/api-client";
import { LLMProviderCostSection } from "./OverviewCostPanels";

/**
 * An LLM provider's cost, as a panel of the provider's Overview tab. Budgets and cost name a
 * provider by its handle, which the page's address may give as its UUID, so the panel reads the
 * provider first.
 */
export function LLMProviderCostPanel({ orgName, providerId }: LLMProviderTabProps) {
  const provider = useGetLLMProvider({ orgName, providerId });
  if (!provider.data?.id) return null;
  return (
    <LLMProviderCostSection
      orgId={orgName}
      providerId={provider.data.id}
      providerName={provider.data.name || provider.data.id}
    />
  );
}
