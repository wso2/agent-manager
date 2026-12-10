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

import React, { useCallback, useMemo } from "react";
import { Alert, Box, Button } from "@wso2/oxygen-ui";
import { Plus } from "@wso2/oxygen-ui-icons-react";
import { generatePath, useNavigate, useParams } from "react-router-dom";
import { useCreateLLMProviderTemplate } from "@agent-management-platform/api-client";
import { useUnsavedChangesGuard } from "@agent-management-platform/shared-component";
import { absoluteRouteMap } from "@agent-management-platform/types";
import { emptyTemplateForm, formToCreateRequest } from "../form/templateForm";
import { useTemplateForm } from "../hooks/useTemplateForm";
import { TemplateFormFields } from "./TemplateFormFields";
import { TemplatesHeader } from "./TemplatesHeader";

const templatesRoute =
  absoluteRouteMap.children.org.children.settings.children.llmProviderTemplates;

export const TemplateCreate: React.FC = () => {
  const { orgId } = useParams<{ orgId: string }>();
  const navigate = useNavigate();
  const initial = useMemo(emptyTemplateForm, []);
  const form = useTemplateForm(initial);
  const { allowNavigation } = useUnsavedChangesGuard(form.isDirty);
  const { mutateAsync: createTemplate, isPending, error } = useCreateLLMProviderTemplate();

  const listPath = generatePath(templatesRoute.path, { orgId });

  const handleSubmit = useCallback(async () => {
    if (!form.specReady || !form.validate()) return;
    try {
      const created = await createTemplate({
        params: { orgName: orgId },
        body: formToCreateRequest(form.values),
      });
      const detailPath = generatePath(templatesRoute.children.detail.path, {
        orgId,
        templateId: created.id,
      });
      allowNavigation(() => navigate(detailPath));
    } catch {
      // The mutation's error is shown above the form.
    }
  }, [form, createTemplate, orgId, allowNavigation, navigate]);

  return (
    <>
      <TemplatesHeader
        back={{ to: listPath, label: "LLM provider templates" }}
        title="Add LLM provider template"
        description="Describe a provider the platform doesn't ship with, so gateways can record its token usage."
      />
      <Box display="flex" flexDirection="column" gap={3}>
        {error != null && (
          <Alert severity="error">
            {(error as Error)?.message ?? "Failed to create the template."}
          </Alert>
        )}
        <TemplateFormFields
          values={form.values}
          errors={form.errors}
          handleEditable
          specFileName={form.specFileName}
          specReady={form.specReady}
          onSpecApplied={form.applySpec}
          onFieldChange={form.onFieldChange}
          onExtractionChange={form.onExtractionChange}
        />
        <Box display="flex" gap={1} justifyContent="flex-start">
          <Button variant="outlined" onClick={() => allowNavigation(() => navigate(listPath))}>
            Cancel
          </Button>
          <Button
            variant="contained"
            startIcon={<Plus size={16} />}
            onClick={handleSubmit}
            disabled={
              isPending ||
              !form.values.name.trim() ||
              !form.values.id.trim() ||
              !form.values.endpointUrl.trim() ||
              !form.specReady
            }
          >
            Add template
          </Button>
        </Box>
      </Box>
    </>
  );
};

export default TemplateCreate;
