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

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Typography } from "@wso2/oxygen-ui";
import { ServerCog } from "@wso2/oxygen-ui-icons-react";
import { useListLLMProviderTemplates } from "@agent-management-platform/api-client";
import {
  AddLLMProviderForm,
  LLMProviderNotDeployedAlert,
  buildCreateLLMProviderRequest,
  buildLLMProviderGatewayConfig,
  getErrorMessage,
  mapLLMProviderTemplatesToCards,
  useConfirmIfUnsaved,
  useCreateLLMProviderFlow,
  type AddLLMProviderFormValues,
  type GuardrailSelection,
} from "@agent-management-platform/shared-component";
import {
  DrawerContent,
  DrawerHeader,
  DrawerWrapper,
  useIsUIModuleInstalled,
} from "@agent-management-platform/views";

export interface CreateProviderDrawerProps {
  orgId: string;
  open: boolean;
  onClose: () => void;
  /** The new provider's handle, which a target names. */
  onCreated: (handle: string) => void;
}

/**
 * Creates an LLM provider without leaving the Model form, then hands back its handle. With the
 * AI Gateway on, its gateway settings are saved in a second call, as on the provider's own
 * create page: a Model can only be deployed with a provider that has them.
 */
export function CreateProviderDrawer({
  orgId,
  open,
  onClose,
  onCreated,
}: CreateProviderDrawerProps) {
  const [dirty, setDirty] = useState(false);
  const confirmIfUnsaved = useConfirmIfUnsaved();

  useEffect(() => {
    if (open) {
      setDirty(false);
    }
  }, [open]);

  // The header's X, Escape and the backdrop discard the draft, so confirm first.
  const close = useCallback(
    () => confirmIfUnsaved(onClose, dirty),
    [confirmIfUnsaved, onClose, dirty],
  );

  const done = useCallback(
    (handle: string) => {
      setDirty(false);
      onCreated(handle);
      onClose();
    },
    [onCreated, onClose],
  );

  return (
    <DrawerWrapper open={open} onClose={close} minWidth={560} maxWidth={720}>
      <DrawerHeader icon={<ServerCog size={24} />} title="Create LLM provider" onClose={close} />
      <DrawerContent>
        <Typography variant="body2" color="text.secondary" sx={{ mb: 2 }}>
          Once it&apos;s created, this target uses it.
        </Typography>
        {/* Mounted per opening, so each session starts with a fresh create flow. */}
        {open && (
          <CreateProviderSession
            orgId={orgId}
            onCancel={onClose}
            onDirtyChange={setDirty}
            onDone={done}
          />
        )}
      </DrawerContent>
    </DrawerWrapper>
  );
}

interface CreateProviderSessionProps {
  orgId: string;
  onCancel: () => void;
  onDirtyChange: (dirty: boolean) => void;
  onDone: (handle: string) => void;
}

/**
 * One opening of the drawer: the form, or the retry for a provider whose gateway settings could
 * not be saved. A request that finishes after the drawer closed changes nothing, so a dismissed
 * session can't overwrite later Model edits.
 */
function CreateProviderSession({
  orgId,
  onCancel,
  onDirtyChange,
  onDone,
}: CreateProviderSessionProps) {
  const templatesQuery = useListLLMProviderTemplates({ orgName: orgId }, { limit: 50, offset: 0 });
  const templates = useMemo(
    () => mapLLMProviderTemplatesToCards(templatesQuery.data?.templates),
    [templatesQuery.data],
  );
  const gatewayOn = useIsUIModuleInstalled("ai-gateway") === true;
  const { submit: create, retryDeploy, notDeployed, isSubmitting } =
    useCreateLLMProviderFlow(orgId);
  const active = useRef(true);
  useEffect(() => {
    active.current = true;
    return () => {
      active.current = false;
    };
  }, []);

  const done = useCallback(
    (handle: string) => {
      if (active.current) onDone(handle);
    },
    [onDone],
  );

  const submit = useCallback(
    async (values: AddLLMProviderFormValues, guardrails: GuardrailSelection[]) => {
      const config = gatewayOn ? buildLLMProviderGatewayConfig(values, guardrails) : undefined;
      const outcome = await create(buildCreateLLMProviderRequest(values, templates), config);
      // A provider whose gateway settings could not be saved stays here, with a retry.
      if (outcome && (outcome.deployed || !config)) done(outcome.provider.id);
    },
    [create, done, gatewayOn, templates],
  );

  const retry = useCallback(async () => {
    const outcome = await retryDeploy();
    if (outcome?.deployed) done(outcome.provider.id);
  }, [done, retryDeploy]);

  // The provider exists: the form would create a second one, so only the retry is left.
  return notDeployed ? (
    <LLMProviderNotDeployedAlert
      notDeployed={notDeployed}
      onRetry={() => void retry()}
      isRetrying={isSubmitting}
      onContinue={() => done(notDeployed.provider.id)}
      continueLabel="Use it anyway"
    />
  ) : (
    <AddLLMProviderForm
      orgId={orgId}
      templates={templates}
      isLoadingTemplates={templatesQuery.isLoading}
      errorMessage={templatesQuery.error ? getErrorMessage(templatesQuery.error) : null}
      isSubmitting={isSubmitting}
      submitLabel="Create and use provider"
      showGatewaySettings={gatewayOn}
      showExposure={gatewayOn}
      onCancel={onCancel}
      onDirtyChange={onDirtyChange}
      onSubmit={(values, guardrails) => void submit(values, guardrails)}
    />
  );
}
