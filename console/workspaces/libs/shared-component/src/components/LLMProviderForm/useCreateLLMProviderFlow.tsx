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

import { useCallback, useState } from "react";
import {
  useCreateLLMProvider,
  useUpdateLLMProviderGatewayConfig,
} from "@agent-management-platform/api-client";
import type {
  CreateLLMProviderRequest,
  LLMProviderGatewayConfig,
  LLMProviderResponse,
} from "@agent-management-platform/types";
import { Alert, Button, Stack } from "@wso2/oxygen-ui";
import { getErrorMessage } from "../../utils/errorHelpers";

/** A provider that was created but whose gateway settings could not be saved. */
export interface NotDeployedProvider {
  provider: LLMProviderResponse;
  /** The settings the user chose; a retry sends exactly these. */
  config: LLMProviderGatewayConfig;
  error: unknown;
}

export type CreateLLMProviderOutcome =
  | { provider: LLMProviderResponse; deployed: boolean }
  | undefined;

/**
 * Creates an LLM provider in two calls, as amctl does: the core provider, then (when the
 * gateway settings are given) PUT its gateway config. When the second call fails the provider
 * is kept, `notDeployed` says so, and `retryDeploy` sends the same settings again. A GET of a
 * provider's unset gateway config answers the server's defaults (deny_all access), so the
 * retry never rebuilds the settings from it.
 */
export function useCreateLLMProviderFlow(orgName: string) {
  const create = useCreateLLMProvider();
  const deploy = useUpdateLLMProviderGatewayConfig();
  const [notDeployed, setNotDeployed] = useState<NotDeployedProvider | null>(null);

  const putConfig = useCallback(
    async (provider: LLMProviderResponse, config: LLMProviderGatewayConfig) => {
      try {
        await deploy.mutateAsync({
          params: { orgName, providerId: provider.id },
          body: config,
        });
        setNotDeployed(null);
        return true;
      } catch (error) {
        setNotDeployed({ provider, config, error });
        return false;
      }
    },
    [deploy, orgName],
  );

  /** Undefined when the provider itself could not be created (the mutation reports it). */
  const submit = useCallback(
    async (
      body: CreateLLMProviderRequest,
      config: LLMProviderGatewayConfig | undefined,
    ): Promise<CreateLLMProviderOutcome> => {
      let provider: LLMProviderResponse;
      try {
        provider = await create.mutateAsync({ params: { orgName }, body });
      } catch {
        return undefined;
      }
      if (!config) return { provider, deployed: false };
      return { provider, deployed: await putConfig(provider, config) };
    },
    [create, orgName, putConfig],
  );

  const retryDeploy = useCallback(async (): Promise<CreateLLMProviderOutcome> => {
    if (!notDeployed) return undefined;
    const { provider, config } = notDeployed;
    return { provider, deployed: await putConfig(provider, config) };
  }, [notDeployed, putConfig]);

  return {
    submit,
    retryDeploy,
    notDeployed,
    isSubmitting: create.isPending || deploy.isPending,
  };
}

export interface LLMProviderNotDeployedAlertProps {
  notDeployed: NotDeployedProvider;
  onRetry: () => void;
  isRetrying?: boolean;
  /** Leaves the provider undeployed, e.g. to open it and deploy it later. */
  onContinue?: () => void;
  continueLabel?: string;
}

/** Says the provider exists but is not deployed, with a retry that sends the same settings. */
export function LLMProviderNotDeployedAlert({
  notDeployed,
  onRetry,
  isRetrying = false,
  onContinue,
  continueLabel = "Open the provider",
}: LLMProviderNotDeployedAlertProps) {
  return (
    <Alert
      severity="warning"
      action={
        <Stack direction="row" spacing={1}>
          {onContinue && (
            <Button color="inherit" size="small" onClick={onContinue} disabled={isRetrying}>
              {continueLabel}
            </Button>
          )}
          <Button color="inherit" size="small" onClick={onRetry} disabled={isRetrying}>
            {isRetrying ? "Retrying..." : "Retry"}
          </Button>
        </Stack>
      }
    >
      The provider {notDeployed.provider.name} was created but not deployed:{" "}
      {getErrorMessage(notDeployed.error)}
    </Alert>
  );
}
