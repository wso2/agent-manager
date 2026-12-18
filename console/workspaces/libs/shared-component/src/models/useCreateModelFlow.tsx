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
import { useCreateModel, useUpdateModelGatewayConfig } from "@agent-management-platform/api-client";
import type { ModelDocument, ModelGatewayConfig } from "@agent-management-platform/types";
import { Alert, Button, Stack } from "@wso2/oxygen-ui";
import { getErrorMessage } from "../utils/errorHelpers";
import { prerequisiteAction } from "./utils/refusals";

/** A Model that was created but whose gateway settings could not be saved. */
export interface NotDeployedModel {
  model: ModelDocument;
  /** The settings the user chose; a retry sends exactly these. */
  config: ModelGatewayConfig;
  error: unknown;
  /** Set when the settings were saved but these gateways could not be deployed to. */
  warnings?: string[];
}

export interface CreateModelOutcome {
  model: ModelDocument;
  /**
   * False when there were gateway settings and saving them failed, or they were saved but some
   * gateways could not be deployed to (warnings).
   */
  deployed: boolean;
}

/**
 * Creates a Model in two calls, as an LLM provider is created: the core Model, then (when there
 * are gateway settings) PUT its gateway config. A failed create throws, so the form can show the
 * refusal. When the second call fails the Model is kept, `notDeployed` says so, and
 * `retryDeploy` sends the same settings again.
 */
export function useCreateModelFlow(orgName: string) {
  const create = useCreateModel({ showError: false });
  const deploy = useUpdateModelGatewayConfig({ showError: false });
  const [notDeployed, setNotDeployed] = useState<NotDeployedModel | null>(null);

  const putConfig = useCallback(
    async (model: ModelDocument, config: ModelGatewayConfig) => {
      try {
        const saved = await deploy.mutateAsync({
          params: { orgName, modelId: model.metadata.name },
          body: config,
        });
        const warnings = saved?.warnings ?? [];
        if (warnings.length) {
          setNotDeployed({ model, config, error: undefined, warnings });
          return false;
        }
        setNotDeployed(null);
        return true;
      } catch (error) {
        setNotDeployed({ model, config, error });
        return false;
      }
    },
    [deploy, orgName],
  );

  const submit = useCallback(
    async (
      body: ModelDocument,
      config: ModelGatewayConfig | undefined,
    ): Promise<CreateModelOutcome> => {
      const created = await create.mutateAsync({ params: { orgName }, body });
      const model = created?.metadata?.name ? created : body;
      if (!config) return { model, deployed: true };
      return { model, deployed: await putConfig(model, config) };
    },
    [create, orgName, putConfig],
  );

  const retryDeploy = useCallback(async (): Promise<CreateModelOutcome | undefined> => {
    if (!notDeployed) return undefined;
    const { model, config } = notDeployed;
    return { model, deployed: await putConfig(model, config) };
  }, [notDeployed, putConfig]);

  return {
    submit,
    retryDeploy,
    notDeployed,
    isSubmitting: create.isPending || deploy.isPending,
  };
}

export interface ModelNotDeployedAlertProps {
  notDeployed: NotDeployedModel;
  onRetry: () => void;
  isRetrying?: boolean;
  /** Leaves the Model as it is, e.g. to open it and finish on its tabs. */
  onContinue?: () => void;
  continueLabel?: string;
}

/** Says the Model exists without its gateway settings, with a retry that sends them again. */
export function ModelNotDeployedAlert({
  notDeployed,
  onRetry,
  isRetrying = false,
  onContinue,
  continueLabel = "Open the model",
}: ModelNotDeployedAlertProps) {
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
      {notDeployed.warnings?.length ? (
        <>
          The model {notDeployed.model.spec.displayName} was created and its gateway settings were
          saved, but these gateways could not be updated: {notDeployed.warnings.join(", ")}.
        </>
      ) : prerequisiteAction(notDeployed.error) ? (
        <>
          Model {notDeployed.model.spec.displayName} was created successfully, but its gateway
          settings could not be saved. {prerequisiteAction(notDeployed.error)}
        </>
      ) : (
        <>
          The model {notDeployed.model.spec.displayName} was created, but its gateway settings were
          not saved: {getErrorMessage(notDeployed.error)}
        </>
      )}
    </Alert>
  );
}
