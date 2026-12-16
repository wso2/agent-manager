/**
 * Copyright (c) 2025, Choreo Labs LLC. (https://choreolabs.com).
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
import { Alert, Form } from "@wso2/oxygen-ui";
import { PageLayout, useFormValidation } from "@agent-management-platform/views";
import {
  useUnsavedChangesGuard,
  useAgentWizardReturn,
  useAgentPickerBack,
  connectAgentSchema,
  type ConnectAgentFormValues,
  CreateButtons,
  buildAgentCreationPayload,
  SETUP_AGENT_SEARCH_PARAM,
} from "@agent-management-platform/shared-component";
import { generatePath, useNavigate, useParams } from "react-router-dom";
import {
  absoluteRouteMap,
  OrgProjPathParams,
  type AgentExternalIdentity,
} from "@agent-management-platform/types";
import { useCreateAgent } from "@agent-management-platform/api-client";
import { ExternalAgentForm } from "./ExternalAgentForm";
import { AgentIdentitySection } from "./AgentIdentitySection";

export const ExternalAgentFlow: React.FC = () => {
  const navigate = useNavigate();
  const { orgId, projectId } = useParams<{
    orgId: string;
    projectId?: string;
  }>();

  const [formData, setFormData] = useState<ConnectAgentFormValues>({
    name: "",
    displayName: "",
    description: "",
  });
  const [identityReady, setIdentityReady] = useState(true);
  const [attemptedSubmit, setAttemptedSubmit] = useState(false);
  const isDirty = Boolean(
    formData.displayName ||
      formData.description ||
      formData.name ||
      formData.identity ||
      Object.keys(formData.labels ?? {}).length,
  );
  const changeIdentity = useCallback(
    (identity: AgentExternalIdentity | undefined) => {
      if (identity && identity.source !== "trusted_idp") return;
      setFormData((previous) => ({
        ...previous,
        identity: identity ? { ...identity, source: "trusted_idp" } : undefined,
      }));
    },
    [],
  );
  const { allowNavigation } = useUnsavedChangesGuard(isDirty);
  const { returnTo, wizardState } = useAgentWizardReturn();
  const pickerBack = useAgentPickerBack();

  const { errors, validateForm, setFieldError, validateField } =
    useFormValidation<ConnectAgentFormValues>(connectAgentSchema);

  const { mutate: createAgent, isPending, error } = useCreateAgent();
  const params = useMemo<OrgProjPathParams>(
    () => ({
      orgName: orgId ?? "default",
      projName: projectId ?? "default",
    }),
    [orgId, projectId]
  );

  const handleCancel = useCallback(() => {
    allowNavigation(() => navigate(returnTo));
  }, [allowNavigation, navigate, returnTo]);

  const onSubmit = useCallback(
    (values: ConnectAgentFormValues) => {
      const payload = buildAgentCreationPayload(values, params);
      createAgent(payload, {
        onSuccess: () => {
          allowNavigation(() =>
            navigate(
              generatePath(
                absoluteRouteMap.children.org.children.projects.children.agents.path,
                {
                  orgId: params.orgName ?? "",
                  projectId: params.projName ?? "",
                  agentId: payload.body.name,
                }
              ) + `?${SETUP_AGENT_SEARCH_PARAM}=true`
            )
          );
        },
      });
    },
    [createAgent, navigate, allowNavigation, params]
  );

  const handleConnect = useCallback(() => {
    setAttemptedSubmit(true);
    if (!validateForm(formData) || !identityReady) return;
    onSubmit(formData);
  }, [validateForm, formData, onSubmit, identityReady]);



  return (
    <PageLayout
      title="Register an Externally-Hosted Agent"
      description="Register an agent that runs outside AMP."
      disableIcon
      backHref={pickerBack.href}
      backState={wizardState}
      backLabel={pickerBack.label}
    >
      <Form.Stack spacing={3}>
        <ExternalAgentForm
          formData={formData}
          setFormData={setFormData}
          errors={errors}
          setFieldError={setFieldError}
          validateField={validateField}
        />

        <AgentIdentitySection
          value={formData.identity}
          onChange={changeIdentity}
          error={errors.identity}
          disabled={isPending}
          onValidityChange={setIdentityReady}
        />

        {!!error && (
          <Alert severity="error" sx={{ mt: 2 }}>
            {error instanceof Error ? error.message : "Failed to register agent"}
          </Alert>
        )}

        <CreateButtons
          lastSubmittedValidationErrors={attemptedSubmit ? errors : {}}
          isPending={isPending}
          onCancel={handleCancel}
          onSubmit={handleConnect}
          isNameEmpty={!formData.name.trim() || !identityReady}
        />
      </Form.Stack>
    </PageLayout>
  );
};
