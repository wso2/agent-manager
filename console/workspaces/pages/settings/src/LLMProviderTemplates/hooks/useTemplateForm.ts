/**
 * Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
 *
 * WSO2 LLC. licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License. You may obtain a copy of the License at
 *
 * http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied. See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

import { useCallback, useState } from "react";
import { useDirtyState, useFormValidation } from "@agent-management-platform/views";
import {
  templateFormSchema,
  type ExtractionKey,
  type TemplateFormValues,
} from "../form/templateForm";

type ScalarField = Exclude<keyof TemplateFormValues, "extraction">;

export function useTemplateForm(initial: TemplateFormValues) {
  const [values, setValues] = useState<TemplateFormValues>(initial);
  const { errors, validateField, validateForm, setFieldError, clearErrors } =
    useFormValidation<TemplateFormValues>(templateFormSchema);
  const { isDirty, checkDirty, resetDirty } = useDirtyState(initial);

  const update = useCallback(
    (next: TemplateFormValues) => {
      setValues(next);
      checkDirty(next);
    },
    [checkDirty],
  );

  // A spec URL counts only once it has been fetched and parsed. A saved URL already was.
  const [specVerified, setSpecVerified] = useState(true);
  const [specFileName, setSpecFileName] = useState("");

  const onFieldChange = useCallback(
    (field: ScalarField, value: string) => {
      const next = { ...values, [field]: value };
      update(next);
      setFieldError(field, validateField(field, value));
      if (field === "openapiSpecUrl") setSpecVerified(false);
    },
    [values, update, setFieldError, validateField],
  );

  /**
   * Records a spec that was fetched from the URL field, or read from an uploaded file.
   * As in AI Workspace, an upload replaces the URL and its text is saved with the template;
   * a fetched URL replaces any upload.
   */
  const applySpec = useCallback(
    (source: { fileName?: string; text?: string; endpointUrl?: string }) => {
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
    },
    [values, update, setFieldError],
  );

  const onExtractionChange = useCallback(
    (key: ExtractionKey, part: "location" | "identifier", value: string) => {
      update({
        ...values,
        extraction: {
          ...values.extraction,
          [key]: { ...values.extraction[key], [part]: value },
        },
      });
    },
    [values, update],
  );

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
    onExtractionChange,
    applySpec,
    specFileName,
    specReady: !values.openapiSpecUrl.trim() || specVerified,
    validate: () => validateForm(values),
    reset,
  };
}
