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

import React, { useCallback, useEffect, useMemo, useRef } from "react";
import { Alert, Box, Button, Chip, Form, Skeleton, Stack, Typography } from "@wso2/oxygen-ui";
import { Trash } from "@wso2/oxygen-ui-icons-react";
import { generatePath, useNavigate, useParams } from "react-router-dom";
import {
  useDeleteLLMProviderTemplate,
  useGetLLMProviderTemplate,
  useUpdateLLMProviderTemplate,
} from "@agent-management-platform/api-client";
import {
  useConfirmationDialog,
  useUnsavedChangesGuard,
} from "@agent-management-platform/shared-component";
import { useResourceAccess } from "@agent-management-platform/feature-management";
import { absoluteRouteMap } from "@agent-management-platform/types";
import {
  emptyTemplateForm,
  formToUpdateRequest,
  isBuiltInTemplate,
  templateToForm,
} from "../form/templateForm";
import { useTemplateForm } from "../hooks/useTemplateForm";
import { TemplateFormFields } from "./TemplateFormFields";
import { TemplatesHeader } from "./TemplatesHeader";

const templatesRoute =
  absoluteRouteMap.children.org.children.settings.children.llmProviderTemplates;

export const TemplateDetail: React.FC = () => {
  const { orgId, templateId } = useParams<{ orgId: string; templateId: string }>();
  const navigate = useNavigate();
  const { canWrite } = useResourceAccess("llm_provider_template");
  const listPath = generatePath(templatesRoute.path, { orgId });

  const { data: template, isLoading, error: loadError } = useGetLLMProviderTemplate({
    orgName: orgId,
    templateId,
  });
  const { mutateAsync: updateTemplate, isPending: isSaving, error: saveError } =
    useUpdateLLMProviderTemplate();
  const { mutateAsync: deleteTemplate } = useDeleteLLMProviderTemplate();
  const { addConfirmation } = useConfirmationDialog();

  const initial = useMemo(emptyTemplateForm, []);
  const form = useTemplateForm(initial);
  const { allowNavigation } = useUnsavedChangesGuard(form.isDirty);

  // Load the server copy once per version, without marking the form dirty.
  const loadedVersion = useRef<string | null>(null);
  const { reset } = form;
  useEffect(() => {
    if (!template) return;
    const version = `${template.id}@${template.updatedAt}`;
    if (loadedVersion.current === version) return;
    loadedVersion.current = version;
    reset(templateToForm(template));
  }, [template, reset]);

  const builtIn = template ? isBuiltInTemplate(template) : false;
  const readOnly = builtIn || !canWrite;

  const handleSave = useCallback(async () => {
    if (!template || !form.specReady || !form.validate()) return;
    try {
      const saved = await updateTemplate({
        params: { orgName: orgId, templateId: template.id },
        body: formToUpdateRequest(form.values),
      });
      loadedVersion.current = `${saved.id}@${saved.updatedAt}`;
      reset(templateToForm(saved));
    } catch {
      // The mutation's error is shown above the form.
    }
  }, [template, form, updateTemplate, orgId, reset]);

  const handleDelete = () => {
    if (!template) return;
    addConfirmation({
      analytics: { entity: "llm-provider-template", action: "delete" },
      title: "Delete template",
      description: `Delete "${template.name}"? A template that LLM providers still use can't be deleted.`,
      confirmButtonText: "Delete",
      confirmButtonColor: "error",
      confirmButtonIcon: <Trash size={16} />,
      onConfirm: async () => {
        await deleteTemplate({ orgName: orgId, templateId: template.id });
        allowNavigation(() => navigate(listPath));
      },
    });
  };

  const back = { to: listPath, label: "LLM provider templates" };

  if (isLoading) {
    return (
      <>
        <TemplatesHeader back={back} title="" description="" />
        <Stack spacing={2}>
          <Skeleton variant="text" width="30%" height={36} />
          <Skeleton variant="rounded" height={180} />
          <Skeleton variant="rounded" height={240} />
        </Stack>
      </>
    );
  }

  if (loadError != null || !template) {
    return (
      <>
        <TemplatesHeader back={back} title="Template not found" description="" />
        <Alert severity="error">
          This template doesn&apos;t exist in your organization, or it couldn&apos;t be loaded.
        </Alert>
      </>
    );
  }

  return (
    <>
      <TemplatesHeader back={back} title={template.name} description={template.description ?? ""} />
      <Box display="flex" flexDirection="column" gap={3}>
        <Stack direction="row" spacing={1} alignItems="center">
          <Chip
            size="small"
            variant="outlined"
            label={builtIn ? "Built-in" : "Custom"}
            color={builtIn ? "default" : "primary"}
          />
          <Typography variant="caption" color="text.secondary" sx={{ fontFamily: "monospace" }}>
            {template.id}
          </Typography>
        </Stack>

        {builtIn ? (
          <Alert severity="info">
            Built-in templates ship with every gateway and can&apos;t be changed. To change how
            usage is read, add a custom template.
          </Alert>
        ) : (
          <Alert severity="info">
            Gateways fetch this template when a provider that uses it is deployed. After you save a
            change, redeploy those providers so their gateways pick it up.
          </Alert>
        )}

        {saveError != null && (
          <Alert severity="error">
            {(saveError as Error)?.message ?? "Failed to save the template."}
          </Alert>
        )}

        <TemplateFormFields
          values={form.values}
          errors={form.errors}
          handleEditable={false}
          readOnly={readOnly}
          advancedDefaultExpanded
          specFileName={form.specFileName}
          specReady={form.specReady}
          onSpecApplied={form.applySpec}
          onFieldChange={form.onFieldChange}
          onExtractionChange={form.onExtractionChange}
        />

        {!readOnly && (
          <Box display="flex" gap={1} justifyContent="flex-start">
            <Button
              variant="outlined"
              disabled={!form.isDirty || isSaving}
              onClick={() => reset(templateToForm(template))}
            >
              Discard changes
            </Button>
            <Button
              variant="contained"
              onClick={handleSave}
              disabled={!form.isDirty || isSaving || !form.values.name.trim() || !form.specReady}
            >
              Save changes
            </Button>
          </Box>
        )}

        {!readOnly && (
          <Form.Section>
            <Form.Subheader>Danger zone</Form.Subheader>
            <Stack
              direction={{ xs: "column", sm: "row" }}
              spacing={2}
              alignItems={{ xs: "flex-start", sm: "center" }}
              justifyContent="space-between"
            >
              <Box>
                <Typography variant="body2">Delete this template</Typography>
                <Typography variant="body2" color="text.secondary">
                  Only templates that no LLM provider uses can be deleted.
                </Typography>
              </Box>
              <Button
                variant="outlined"
                color="error"
                startIcon={<Trash size={16} />}
                onClick={handleDelete}
              >
                Delete template
              </Button>
            </Stack>
          </Form.Section>
        )}
      </Box>
    </>
  );
};

export default TemplateDetail;
