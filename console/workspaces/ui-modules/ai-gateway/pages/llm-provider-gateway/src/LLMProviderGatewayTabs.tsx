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
import { isModelsOnly } from "@agent-management-platform/shared-component";
import type {
  LLMProviderTabProps,
  LLMProviderWithGatewayConfig,
} from "@agent-management-platform/types";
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
import { ModelPathsNotice } from "./subComponents/ModelPathsNotice";
import { ModelsOnlyNotice } from "./subComponents/ModelsOnlyNotice";
import { ProviderExposureSection } from "./subComponents/ProviderExposureSection";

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

/**
 * A tab that configures the provider's own route: a Models-only provider has none, so the tab
 * says so instead.
 */
function RouteOnly({
  providerData,
  setting,
  onSelectTab,
  children,
}: {
  providerData: LLMProviderWithGatewayConfig | undefined;
  setting: string;
  onSelectTab?: (tabId: string) => void;
  children: ReactNode;
}) {
  if (isModelsOnly(providerData?.exposure)) {
    return (
      <ModelsOnlyNotice
        setting={setting}
        onGoToDeployment={onSelectTab ? () => onSelectTab("deployment") : undefined}
      />
    );
  }
  return <>{children}</>;
}

export function DeploymentTab({ orgName, providerId }: LLMProviderTabProps) {
  const tab = useProviderWithGatewayConfig(orgName, providerId);
  // A Models-only provider goes to gateways with its Models; its own placement shows only while
  // it still has one to remove.
  const showPlacement =
    !isModelsOnly(tab.providerData?.exposure) || (tab.providerData?.gateways ?? []).length > 0;
  return (
    <WithWarnings warnings={tab.warnings}>
      {tab.providerData && (
        <ProviderExposureSection
          // A saved change re-seeds the draft.
          key={tab.providerData.exposure ?? "route"}
          providerData={tab.providerData}
          onUpdate={tab.onUpdate}
          isUpdating={tab.isUpdating}
        />
      )}
      {showPlacement && (
        <LLMProviderDeploymentTab
          providerData={tab.providerData}
          orgName={orgName}
          providerId={providerId}
          isLoading={tab.isLoading}
          onUpdate={tab.onUpdate}
          isUpdating={tab.isUpdating}
        />
      )}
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

export function AccessControlTab({ orgName, providerId, onSelectTab }: LLMProviderTabProps) {
  const tab = useProviderWithGatewayConfig(orgName, providerId);
  return (
    <RouteOnly providerData={tab.providerData} setting="access control" onSelectTab={onSelectTab}>
      <WithWarnings warnings={tab.warnings}>
        {tab.providerData && (
          <ModelPathsNotice
            orgName={orgName}
            providerHandle={tab.providerData.id}
            template={tab.providerData.template}
            accessControl={tab.providerData.accessControl}
          />
        )}
        <LLMProviderAccessControlTab
          providerData={tab.providerData}
          openapiSpecUrl={tab.openapiSpecUrl}
          isLoading={tab.isLoading}
          onUpdate={tab.onUpdate}
          isUpdating={tab.isUpdating}
        />
      </WithWarnings>
    </RouteOnly>
  );
}

export function SecurityTab({ orgName, providerId, onSelectTab }: LLMProviderTabProps) {
  const tab = useProviderWithGatewayConfig(orgName, providerId);
  return (
    <RouteOnly providerData={tab.providerData} setting="security" onSelectTab={onSelectTab}>
      <WithWarnings warnings={tab.warnings}>
        <LLMProviderSecurityTab
          providerData={tab.providerData}
          isLoading={tab.isLoading}
          onUpdate={tab.onUpdate}
          isUpdating={tab.isUpdating}
        />
      </WithWarnings>
    </RouteOnly>
  );
}

export function APIKeysTab({ orgName, providerId, onSelectTab }: LLMProviderTabProps) {
  const tab = useProviderWithGatewayConfig(orgName, providerId);
  return (
    <RouteOnly providerData={tab.providerData} setting="API keys" onSelectTab={onSelectTab}>
      <LLMProviderAPIKeysTab
        providerData={tab.providerData}
        orgName={orgName}
        providerId={providerId}
        isLoading={tab.isLoading}
        error={tab.error}
        onGoToSecurityTab={onSelectTab ? () => onSelectTab("security") : undefined}
      />
    </RouteOnly>
  );
}

export function RateLimitingTab({ orgName, providerId, onSelectTab }: LLMProviderTabProps) {
  const tab = useProviderWithGatewayConfig(orgName, providerId);
  return (
    <RouteOnly providerData={tab.providerData} setting="rate limiting" onSelectTab={onSelectTab}>
      <WithWarnings warnings={tab.warnings}>
        <LLMProviderRateLimitingTab
          providerData={tab.providerData}
          openapiSpecUrl={tab.openapiSpecUrl}
          isLoading={tab.isLoading}
          onUpdate={tab.onUpdate}
          isUpdating={tab.isUpdating}
        />
      </WithWarnings>
    </RouteOnly>
  );
}

export function GuardrailsTab({ orgName, providerId, onSelectTab }: LLMProviderTabProps) {
  const tab = useProviderWithGatewayConfig(orgName, providerId);
  return (
    <RouteOnly providerData={tab.providerData} setting="guardrails" onSelectTab={onSelectTab}>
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
    </RouteOnly>
  );
}

export function ConsumersTab({ orgName, providerId, onSelectTab }: LLMProviderTabProps) {
  const tab = useProviderWithGatewayConfig(orgName, providerId);
  return (
    <RouteOnly providerData={tab.providerData} setting="consumers" onSelectTab={onSelectTab}>
      <LLMProviderConsumersTab orgName={orgName} providerId={providerId} />
    </RouteOnly>
  );
}
