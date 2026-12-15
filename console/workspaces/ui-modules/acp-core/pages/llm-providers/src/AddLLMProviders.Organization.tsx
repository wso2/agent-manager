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

import React, { useCallback, useMemo, useState } from "react";
import {
  PageLayout,
  useIsUIModuleInstalled,
  useReturnTo,
} from "@agent-management-platform/views";
import { Skeleton, Stack } from "@wso2/oxygen-ui";
import { generatePath, Navigate, useNavigate, useParams } from "react-router-dom";
import { useResourceAccess } from "@agent-management-platform/feature-management";
import {
  getErrorMessage,
  useUnsavedChangesGuard,
  AddLLMProviderForm,
  type AddLLMProviderFormValues,
  type GuardrailSelection,
  buildCreateLLMProviderRequest,
  buildLLMProviderGatewayConfig,
  LLMProviderNotDeployedAlert,
  mapLLMProviderTemplatesToCards,
  useCreateLLMProviderFlow,
} from "@agent-management-platform/shared-component";
import { absoluteRouteMap } from "@agent-management-platform/types";
import {
  useListGateways,
  useListLLMProviderTemplates,
} from "@agent-management-platform/api-client";

export const AddLLMProvidersOrganization: React.FC = () => {
  const { orgId } = useParams<{ orgId: string }>();
  const navigate = useNavigate();
  const { canWrite } = useResourceAccess("llm_provider");
  const [isDirty, setIsDirty] = useState(false);
  const { allowNavigation } = useUnsavedChangesGuard(isDirty);

  const listHref = useMemo(
    () =>
      orgId
        ? generatePath(
            absoluteRouteMap.children.org.children.llmProviders.path,
            { orgId },
          )
        : "#",
    [orgId],
  );
  // Back and Cancel return to the page that opened this one, else the providers list.
  const backHref = useReturnTo(listHref);

  const {
    data: templatesData,
    isLoading: isLoadingTemplates,
    error: templatesError,
  } = useListLLMProviderTemplates(
    { orgName: orgId ?? "" },
    { limit: 50, offset: 0 },
  );

  const { error: gatewaysError } = useListGateways({ orgName: orgId ?? "" });

  // The gateway settings (context, guardrails, placement) are the AI Gateway's: asked for
  // and sent in a second call only while it is on.
  // Undefined while the modules list loads: the form waits, or a submit would skip the deploy.
  const gatewayState = useIsUIModuleInstalled("ai-gateway");
  const gatewayOn = gatewayState === true;
  const { submit, retryDeploy, notDeployed, isSubmitting } = useCreateLLMProviderFlow(
    orgId ?? "",
  );

  const templates = useMemo(
    () => mapLLMProviderTemplatesToCards(templatesData?.templates),
    [templatesData],
  );

  const missingParamsMessage = useMemo(() => {
    if (!orgId) {
      return "Organization is required to add an LLM provider.";
    }
    return null;
  }, [orgId]);

  const combinedErrorMessage = useMemo(() => {
    if (templatesError) {
      return getErrorMessage(templatesError);
    }
    if (gatewaysError) {
      return getErrorMessage(gatewaysError);
    }
    return null;
  }, [gatewaysError, templatesError]);

  const openProvider = useCallback(
    (handle: string) => {
      if (!orgId) return;
      // The core addresses a provider by its handle.
      const viewPath = generatePath(
        absoluteRouteMap.children.org.children.llmProviders.children.view.path,
        { orgId, providerId: handle },
      );
      allowNavigation(() => navigate(viewPath));
    },
    [allowNavigation, navigate, orgId],
  );

  const handleSubmit = useCallback(
    async (values: AddLLMProviderFormValues, guardrails: GuardrailSelection[]) => {
      if (!orgId) {
        return;
      }
      const outcome = await submit(
        buildCreateLLMProviderRequest(values, templates),
        gatewayOn ? buildLLMProviderGatewayConfig(values, guardrails) : undefined,
      );
      // A provider that was created but not deployed stays here, with a retry.
      if (outcome && (outcome.deployed || !gatewayOn || !values.gatewayIds?.length)) {
        openProvider(outcome.provider.id);
      }
    },
    [gatewayOn, openProvider, orgId, submit, templates],
  );

  const handleRetry = useCallback(async () => {
    const outcome = await retryDeploy();
    if (outcome?.deployed) openProvider(outcome.provider.id);
  }, [openProvider, retryDeploy]);

  if (!canWrite) {
    return <Navigate to={backHref} replace />;
  }

  return (
    <PageLayout
      title="Add LLM Service Provider"
      backHref={backHref}
      disableIcon
      backLabel="Back to providers list"
    >
      {/* The provider exists: the form would only create it again. */}
      {gatewayState === undefined ? (
        <Stack spacing={2} aria-busy="true">
          <Skeleton variant="rounded" height={56} />
          <Skeleton variant="rounded" height={240} />
        </Stack>
      ) : notDeployed ? (
        <LLMProviderNotDeployedAlert
          notDeployed={notDeployed}
          onRetry={() => void handleRetry()}
          isRetrying={isSubmitting}
          onContinue={() => openProvider(notDeployed.provider.id)}
        />
      ) : (
      <AddLLMProviderForm
        orgId={orgId ?? ""}
        templates={templates}
        isLoadingTemplates={isLoadingTemplates}
        missingParamsMessage={missingParamsMessage}
        errorMessage={combinedErrorMessage}
        isSubmitting={isSubmitting}
        showGatewaySettings={gatewayOn}
        onCancel={() => allowNavigation(() => navigate(backHref))}
        onDirtyChange={setIsDirty}
        onSubmit={(values, guardrails) => void handleSubmit(values, guardrails)}
      />
      )}
    </PageLayout>
  );
};

export default AddLLMProvidersOrganization;
