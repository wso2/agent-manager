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

import { useCallback, useEffect, useMemo, useState } from "react";
import { Typography } from "@wso2/oxygen-ui";
import { ServerCog } from "@wso2/oxygen-ui-icons-react";
import {
  modelErrorFromError,
  useCreateLLMProvider,
  useListLLMProviderTemplates,
} from "@agent-management-platform/api-client";
import {
  AddLLMProviderForm,
  buildCreateLLMProviderRequest,
  getErrorMessage,
  mapLLMProviderTemplatesToCards,
  useConfirmIfUnsaved,
  type AddLLMProviderFormValues,
  type GuardrailSelection,
} from "@agent-management-platform/shared-component";
import { DrawerContent, DrawerHeader, DrawerWrapper } from "@agent-management-platform/views";

/** The refusal code for a provider route on the default model endpoint's context. */
const RESERVED_CONTEXT = "RESERVED_CONTEXT";

export interface CreateProviderDrawerProps {
  orgId: string;
  open: boolean;
  onClose: () => void;
  /** The new provider's handle, which a target names. */
  onCreated: (handle: string) => void;
}

/** Creates an LLM provider without leaving the Model form, then hands back its handle. */
export function CreateProviderDrawer({
  orgId,
  open,
  onClose,
  onCreated,
}: CreateProviderDrawerProps) {
  const templatesQuery = useListLLMProviderTemplates({ orgName: orgId }, { limit: 50, offset: 0 });
  const templates = useMemo(
    () => mapLLMProviderTemplatesToCards(templatesQuery.data?.templates),
    [templatesQuery.data],
  );
  // A reserved context is shown on the field, not as a snackbar.
  const { mutate: createProvider, isPending } = useCreateLLMProvider({
    quietCodes: [RESERVED_CONTEXT],
  });
  const [contextError, setContextError] = useState<string | null>(null);
  const [dirty, setDirty] = useState(false);
  const confirmIfUnsaved = useConfirmIfUnsaved();

  useEffect(() => {
    if (open) {
      setDirty(false);
      setContextError(null);
    }
  }, [open]);

  // The header's X, Escape and the backdrop discard the draft, so confirm first.
  const close = useCallback(
    () => confirmIfUnsaved(onClose, dirty),
    [confirmIfUnsaved, onClose, dirty],
  );

  const submit = useCallback(
    (values: AddLLMProviderFormValues, guardrails: GuardrailSelection[]) => {
      setContextError(null);
      createProvider(
        {
          params: { orgName: orgId },
          body: buildCreateLLMProviderRequest(values, guardrails, templates),
        },
        {
          onSuccess: (created) => {
            setDirty(false);
            onCreated(created.id);
            onClose();
          },
          onError: (err) => {
            const refused = modelErrorFromError(err);
            if (refused?.code === RESERVED_CONTEXT) {
              setContextError(
                refused.message || "The context /openai/v1 is reserved for the default model endpoint",
              );
            }
          },
        },
      );
    },
    [createProvider, orgId, templates, onCreated, onClose],
  );

  return (
    <DrawerWrapper open={open} onClose={close} minWidth={560} maxWidth={720}>
      <DrawerHeader icon={<ServerCog size={24} />} title="Create LLM provider" onClose={close} />
      <DrawerContent>
        <Typography variant="body2" color="text.secondary" sx={{ mb: 2 }}>
          Once it&apos;s created, this target uses it.
        </Typography>
        {open && (
          <AddLLMProviderForm
            orgId={orgId}
            templates={templates}
            isLoadingTemplates={templatesQuery.isLoading}
            errorMessage={templatesQuery.error ? getErrorMessage(templatesQuery.error) : null}
            isSubmitting={isPending}
            submitLabel="Create and use provider"
            showExposure
            contextError={contextError}
            onCancel={onClose}
            onDirtyChange={setDirty}
            onSubmit={submit}
          />
        )}
      </DrawerContent>
    </DrawerWrapper>
  );
}
