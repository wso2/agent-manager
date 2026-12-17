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
import { useDirtyState, useFormValidation } from "@agent-management-platform/views";
import { templateFormSchema, type TemplateFormValues } from "../form/templateForm";

export function useTemplateForm(initial: TemplateFormValues) {
  const [values, setValues] = useState<TemplateFormValues>(initial);
  const { errors, validateField, validateForm, setFieldError, clearErrors } =
    useFormValidation<TemplateFormValues>(templateFormSchema);
  const { isDirty, checkDirty, resetDirty } = useDirtyState(initial);
  // A spec URL counts only once it has been fetched and parsed. A saved URL already was.
  const [specVerified, setSpecVerified] = useState(true);
  // The name of a file uploaded since the template was loaded; a saved upload has none.
  const [specFileName, setSpecFileName] = useState("");

  const update = useCallback(
    (next: TemplateFormValues) => {
      setValues(next);
      checkDirty(next);
    },
    [checkDirty],
  );

  const onFieldChange = useCallback(
    (field: keyof TemplateFormValues, value: string) => {
      update({ ...values, [field]: value });
      setFieldError(field, validateField(field, value));
      if (field === "openapiSpecUrl") setSpecVerified(false);
    },
    [values, update, setFieldError, validateField],
  );

  /**
   * Records a spec that was fetched from the URL field, or read from an uploaded file, and the
   * endpoint it names, if any. As in AI Workspace, an upload replaces the URL and its text is saved
   * with the template; a fetched URL replaces any upload.
   */
  const applySpec = useCallback(
    (source: { endpointUrl?: string; fileName?: string; text?: string }) => {
      const next = { ...values };
      if (source.fileName) {
        next.openapiSpecUrl = "";
        next.openapiSpec = source.text ?? "";
      } else {
        next.openapiSpec = "";
      }
      if (source.endpointUrl) next.endpointUrl = source.endpointUrl;
      update(next);
      setSpecFileName(source.fileName ?? "");
      setSpecVerified(true);
      if (source.endpointUrl) setFieldError("endpointUrl", undefined);
      if (source.fileName) setFieldError("openapiSpecUrl", undefined);
    },
    [values, update, setFieldError],
  );

  /** Drops an uploaded spec. */
  const removeUploadedSpec = useCallback(() => {
    update({ ...values, openapiSpec: "" });
    setSpecFileName("");
  }, [values, update]);

  // Loads server data without marking the form dirty.
  const reset = useCallback(
    (next: TemplateFormValues) => {
      setValues(next);
      resetDirty(next);
      clearErrors();
      setSpecVerified(true);
      setSpecFileName("");
    },
    [resetDirty, clearErrors],
  );

  return {
    values,
    errors,
    isDirty,
    onFieldChange,
    applySpec,
    removeUploadedSpec,
    specFileName,
    specReady: !values.openapiSpecUrl.trim() || specVerified,
    validate: () => validateForm(values),
    reset,
  };
}
