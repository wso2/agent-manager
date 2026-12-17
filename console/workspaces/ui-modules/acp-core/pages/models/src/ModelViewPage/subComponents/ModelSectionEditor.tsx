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

import { useEffect, useState, type ReactNode } from "react";
import { Alert, AlertTitle, Box, Button, Stack } from "@wso2/oxygen-ui";
import { modelDocument, useUpdateModel } from "@agent-management-platform/api-client";
// [agent-model-binding] The "save anyway" retry (?force=true) is held with agents calling
// Models: the server ignores force until then. Uncomment AffectedAgentsDialog and
// isForceableEdit with it.
import {
  // AffectedAgentsDialog,
  comparableModelForm,
  // isForceableEdit,
  type ModelFormErrors,
  modelFormFromDocument,
  type ModelFormValues,
  modelSpecFromForm,
  type Refusal,
  RefusalAlert,
  refusalFromError,
  refusalTitle,
  useUnsavedChangesGuard,
  validateModelForm,
} from "@agent-management-platform/shared-component";
import type { /* AffectedBinding, */ ModelDocument } from "@agent-management-platform/types";

export interface ModelSectionFields {
  values: ModelFormValues;
  /** Replaces the draft; errors refresh once a save was tried. */
  update: (next: ModelFormValues) => void;
  errors: ModelFormErrors;
  disabled: boolean;
}

export interface ModelSectionEditorProps {
  orgId: string;
  model: ModelDocument;
  /** The section's fields, drawn from the draft of the whole Model. */
  children: (fields: ModelSectionFields) => ReactNode;
}

const same = (a: ModelFormValues, b: ModelFormValues) =>
  JSON.stringify(comparableModelForm(a)) === JSON.stringify(comparableModelForm(b));

/**
 * Edits part of a Model in place, as an LLM provider's tabs do: the section's fields, then
 * Discard and Save. Saving sends the whole Model with the section's changes; a refusal (such as
 * MODEL_IN_USE with the agents it affects) shows above the fields.
 */
export function ModelSectionEditor({ orgId, model, children }: ModelSectionEditorProps) {
  const [saved, setSaved] = useState(() => modelFormFromDocument(model));
  const [values, setValues] = useState(saved);
  const [errors, setErrors] = useState<ModelFormErrors>({});
  const [tried, setTried] = useState(false);
  const [refusal, setRefusal] = useState<Refusal>();
  // [agent-model-binding] const [affected, setAffected] = useState<AffectedBinding[]>();
  const { mutateAsync: updateModel, isPending } = useUpdateModel({ showError: false });
  const dirty = !same(values, saved);
  // Stays on while a save is pending: a failed save keeps the draft, and leaving must still ask.
  useUnsavedChangesGuard(dirty);

  // A refetched Model (after a save, or someone else's) becomes the baseline unless there's a
  // draft to keep.
  useEffect(() => {
    const next = modelFormFromDocument(model);
    setSaved((prev) => (same(prev, next) ? prev : next));
    if (!dirty) setValues(next);
    // Only a new Model resets the draft.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [model]);

  const update = (next: ModelFormValues) => {
    setValues(next);
    if (tried) setErrors(validateModelForm(next, { isEdit: true }));
  };

  const discard = () => {
    setValues(saved);
    setErrors({});
    setTried(false);
    setRefusal(undefined);
  };

  // [agent-model-binding] save(force = false) retried with ?force=true from the dialog below.
  const save = async () => {
    setRefusal(undefined);
    try {
      await updateModel({
        params: { orgName: orgId, modelId: model.metadata.name },
        body: modelDocument(model.metadata.name, modelSpecFromForm(values)),
        // [agent-model-binding] force,
      });
      // [agent-model-binding] setAffected(undefined);
      setSaved(values);
      setTried(false);
    } catch (err) {
      const r = refusalFromError(err);
      // [agent-model-binding] Uncomment to ask, then force, when the change affects agents.
      // if (!force && isForceableEdit(r) && r.kind === "bindings") {
      //   setAffected(r.bindings);
      //   return;
      // }
      // setAffected(undefined);
      setRefusal(r);
    }
  };

  const submit = () => {
    setTried(true);
    const next = validateModelForm(values, { isEdit: true });
    setErrors(next);
    if (Object.keys(next).length === 0) void save();
  };

  return (
    <Stack spacing={3}>
      {refusal && (
        <RefusalAlert
          title={refusalTitle(refusal.code, "Couldn't save the model")}
          refusal={refusal}
          onClose={() => setRefusal(undefined)}
        />
      )}
      {children({ values, update, errors, disabled: isPending })}
      {tried && Object.keys(errors).length > 0 && (
        <Alert severity="error">
          <AlertTitle>Some fields need attention</AlertTitle>
          Fix the fields marked above, then save again.
        </Alert>
      )}
      <Box display="flex" justifyContent="flex-end" gap={1}>
        <Button variant="outlined" onClick={discard} disabled={!dirty || isPending}>
          Discard
        </Button>
        <Button variant="contained" onClick={submit} disabled={!dirty || isPending}>
          {isPending ? "Saving..." : "Save"}
        </Button>
      </Box>
      {/* [agent-model-binding] Uncomment with the force retry above.
      <AffectedAgentsDialog
        open={Boolean(affected)}
        bindings={affected ?? []}
        intro={
          `Their model configurations use ${model.spec.modelName}. ` +
          "Saving changes what they call:"
        }
        outro="Their operators must update these agents, or their calls fail after the change."
        isPending={isPending}
        onCancel={() => setAffected(undefined)}
        onConfirm={() => void save(true)}
      />
      */}
    </Stack>
  );
}
