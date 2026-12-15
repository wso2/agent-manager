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

// The AI Gateway's tabs on an LLM provider's page. Each reads the provider with its gateway
// settings; the page passes only which provider (LLMProviderTabProps).
import { Alert, Stack } from "@wso2/oxygen-ui";
import type { LLMProviderTabProps } from "@agent-management-platform/types";
import type { ReactNode } from "react";
import { useProviderWithGatewayConfig } from "./useProviderWithGatewayConfig";
import { LLMProviderAccessControlTab } from "./subComponents/LLMProviderAccessControlTab";
import { LLMProviderAPIKeysTab } from "./subComponents/LLMProviderAPIKeysTab";
import { LLMProviderConsumersTab } from "./subComponents/LLMProviderConsumersTab";
import { LLMProviderDeploymentTab } from "./subComponents/LLMProviderDeploymentTab";
import { LLMProviderGuardrailsTab } from "./subComponents/LLMProviderGuardrailsTab";
import { LLMProviderRateLimitingTab } from "./subComponents/LLMProviderRateLimitingTab";
import { LLMProviderResilienceSection } from "./subComponents/LLMProviderResilienceSection";
import { LLMProviderSecurityTab } from "./subComponents/LLMProviderSecurityTab";

function WithWarnings({ warnings, children }: { warnings: string[]; children: ReactNode }) {
  return (
    <Stack spacing={2}>
      {warnings.length > 0 && (
        <Alert severity="warning">
          The settings were saved, but these gateways could not be updated: {warnings.join(", ")}.
        </Alert>
      )}
      {children}
    </Stack>
  );
}

export function DeploymentTab({ orgName, providerId }: LLMProviderTabProps) {
  const tab = useProviderWithGatewayConfig(orgName, providerId);
  return (
    <WithWarnings warnings={tab.warnings}>
      <LLMProviderDeploymentTab
        providerData={tab.providerData}
        orgName={orgName}
        providerId={providerId}
        isLoading={tab.isLoading}
        onUpdate={tab.onUpdate}
        isUpdating={tab.isUpdating}
      />
      {tab.providerData && (
        <LLMProviderResilienceSection
          providerData={tab.providerData}
          onUpdate={tab.onUpdate}
          isUpdating={tab.isUpdating}
        />
      )}
    </WithWarnings>
  );
}

export function AccessControlTab({ orgName, providerId }: LLMProviderTabProps) {
  const tab = useProviderWithGatewayConfig(orgName, providerId);
  return (
    <WithWarnings warnings={tab.warnings}>
      <LLMProviderAccessControlTab
        providerData={tab.providerData}
        openapiSpecUrl={tab.openapiSpecUrl}
        isLoading={tab.isLoading}
        onUpdate={tab.onUpdate}
        isUpdating={tab.isUpdating}
      />
    </WithWarnings>
  );
}

export function SecurityTab({ orgName, providerId }: LLMProviderTabProps) {
  const tab = useProviderWithGatewayConfig(orgName, providerId);
  return (
    <WithWarnings warnings={tab.warnings}>
      <LLMProviderSecurityTab
        providerData={tab.providerData}
        isLoading={tab.isLoading}
        onUpdate={tab.onUpdate}
        isUpdating={tab.isUpdating}
      />
    </WithWarnings>
  );
}

export function APIKeysTab({ orgName, providerId, onSelectTab }: LLMProviderTabProps) {
  const tab = useProviderWithGatewayConfig(orgName, providerId);
  return (
    <LLMProviderAPIKeysTab
      providerData={tab.providerData}
      orgName={orgName}
      providerId={providerId}
      isLoading={tab.isLoading}
      error={tab.error}
      onGoToSecurityTab={onSelectTab ? () => onSelectTab("security") : undefined}
    />
  );
}

export function RateLimitingTab({ orgName, providerId }: LLMProviderTabProps) {
  const tab = useProviderWithGatewayConfig(orgName, providerId);
  return (
    <WithWarnings warnings={tab.warnings}>
      <LLMProviderRateLimitingTab
        providerData={tab.providerData}
        openapiSpecUrl={tab.openapiSpecUrl}
        isLoading={tab.isLoading}
        onUpdate={tab.onUpdate}
        isUpdating={tab.isUpdating}
      />
    </WithWarnings>
  );
}

export function GuardrailsTab({ orgName, providerId }: LLMProviderTabProps) {
  const tab = useProviderWithGatewayConfig(orgName, providerId);
  return (
    <WithWarnings warnings={tab.warnings}>
      <LLMProviderGuardrailsTab
        providerData={tab.providerData}
        openapiSpecUrl={tab.openapiSpecUrl}
        isLoading={tab.isLoading}
        error={tab.error}
        onUpdate={tab.onUpdate}
        isUpdating={tab.isUpdating}
      />
    </WithWarnings>
  );
}

export function ConsumersTab({ orgName, providerId }: LLMProviderTabProps) {
  return <LLMProviderConsumersTab orgName={orgName} providerId={providerId} />;
}
