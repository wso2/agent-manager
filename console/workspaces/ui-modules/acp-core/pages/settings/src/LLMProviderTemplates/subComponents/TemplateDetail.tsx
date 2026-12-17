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

import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  Alert,
  Box,
  Button,
  Card,
  Chip,
  CircularProgress,
  Divider,
  Form,
  Stack,
  Tab,
  Tabs,
  Tooltip,
  Typography,
} from "@wso2/oxygen-ui";
import { Lock, Trash } from "@wso2/oxygen-ui-icons-react";
import { generatePath, useNavigate, useParams } from "react-router-dom";
import {
  useDeleteLLMProviderTemplate,
  useGetLLMProviderTemplate,
  useUpdateLLMProviderTemplate,
} from "@agent-management-platform/api-client";
import {
  getErrorMessage,
  ManagedBadge,
  useConfirmationDialog,
  useConfirmIfUnsaved,
  useUnsavedChangesGuard,
} from "@agent-management-platform/shared-component";
import { LockedPageTab, usePageTabs } from "@agent-management-platform/views";
import { useResourceAccess } from "@agent-management-platform/feature-management";
import {
  absoluteRouteMap,
  PLUGIN_PAGE_TABS,
  type LLMProviderTemplateTabProps,
} from "@agent-management-platform/types";
import {
  emptyTemplateForm,
  formToRequest,
  isBuiltInTemplate,
  templateLockReason,
  templateToForm,
} from "../form/templateForm";
import { useTemplateForm } from "../hooks/useTemplateForm";
import { TemplateFormFields } from "./TemplateFormFields";
import { TemplatesHeader } from "./TemplatesHeader";

const templatesRoute =
  absoluteRouteMap.children.org.children.settings.children.llmProviderTemplates;

// The page's own tab; modules add theirs after it (PLUGIN_PAGE_TABS.llmProviderTemplate), such as
// the AI Gateway's token extraction.
const DETAILS_TAB = "details";

export const TemplateDetail: React.FC = () => {
  const { orgId = "", templateId = "" } = useParams<{ orgId: string; templateId: string }>();
  const navigate = useNavigate();
  const { canWrite } = useResourceAccess("llm_provider_template");
  const moduleTabs = usePageTabs(PLUGIN_PAGE_TABS.llmProviderTemplate);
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

  const [tabId, setTabIdState] = useState<string>(DETAILS_TAB);
  const confirmIfUnsaved = useConfirmIfUnsaved();
  // Inactive panels unmount, so switching tabs would drop unsaved edits.
  const setTabId = useCallback(
    (id: string) => {
      if (id !== tabId) confirmIfUnsaved(() => setTabIdState(id));
    },
    [confirmIfUnsaved, tabId],
  );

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

  const handleSave = useCallback(async () => {
    if (!template || !form.specReady || !form.validate()) return;
    try {
      const saved = await updateTemplate({
        params: { orgName: orgId, templateId: template.id },
        body: formToRequest(form.values),
      });
      loadedVersion.current = `${saved.id}@${saved.updatedAt}`;
      reset(templateToForm(saved));
    } catch {
      // The mutation's error is shown above the form.
    }
  }, [template, form, updateTemplate, orgId, reset]);

  const back = { to: listPath, label: "LLM provider templates" };

  if (isLoading) {
    return (
      <>
        <TemplatesHeader back={back} title="" description="" />
        <Box sx={{ display: "flex", justifyContent: "center", alignItems: "center", minHeight: 320 }}>
          <CircularProgress aria-label="Loading LLM provider template" />
        </Box>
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

  const builtIn = isBuiltInTemplate(template);
  const lockReason = templateLockReason(template);
  // A managed template keeps its description open to users; a built-in keeps nothing open.
  const descriptionEditable = canWrite && !builtIn;
  const canSave = canWrite && (!lockReason || descriptionEditable);

  const handleDelete = () => {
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

  const tabProps: LLMProviderTemplateTabProps = { orgName: orgId, template, lockReason };
  const selectedModuleTab = moduleTabs.find((tab) => tab.id === tabId);

  return (
    <>
      <TemplatesHeader
        back={back}
        title={template.name}
        description={template.description ?? ""}
        badges={
          <>
            <Chip
              size="small"
              variant="outlined"
              label={builtIn ? "Built-in" : "Custom"}
              color={builtIn ? "default" : "primary"}
            />
            {template.managed && <ManagedBadge managed={template.managed} />}
          </>
        }
      />
      <Card variant="outlined">
        <Tabs
          value={tabId}
          onChange={(_, v: string) => setTabId(v)}
          variant="scrollable"
          allowScrollButtonsMobile
        >
          <Tab value={DETAILS_TAB} label="Details" />
          {moduleTabs.map((tab) => (
            <Tab
              key={tab.key}
              value={tab.id}
              label={tab.label}
              icon={tab.requires ? <Lock size={14} /> : undefined}
              iconPosition="end"
            />
          ))}
        </Tabs>
        <Divider />
        <Box role="tabpanel" sx={{ px: 3, pb: 3, pt: 2 }}>
          {tabId === DETAILS_TAB && (
            <Stack spacing={3}>
              {lockReason ? (
                <Alert severity="info">{lockReason}</Alert>
              ) : (
                <Alert severity="info">
                  Gateways get this template before each deploy of a provider on it, and again when
                  you save a change.
                </Alert>
              )}
              {saveError != null && (
                <Alert severity="error">
                  {getErrorMessage(saveError) || "Failed to save the template."}
                </Alert>
              )}
              <TemplateFormFields
                values={form.values}
                errors={form.errors}
                handleEditable={false}
                readOnly={!canWrite || Boolean(lockReason)}
                descriptionEditable={descriptionEditable}
                specReady={form.specReady}
                onSpecApplied={form.applySpec}
                specFileName={form.specFileName}
                onSpecRemoved={form.removeUploadedSpec}
                onFieldChange={form.onFieldChange}
              />
              {canSave && (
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
                    onClick={() => void handleSave()}
                    disabled={
                      !form.isDirty || isSaving || !form.values.name.trim() || !form.specReady
                    }
                  >
                    Save changes
                  </Button>
                </Box>
              )}
              {canWrite && !builtIn && (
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
                    <Tooltip title={template.managed ? (lockReason ?? "") : ""}>
                      <span>
                        <Button
                          variant="outlined"
                          color="error"
                          startIcon={<Trash size={16} />}
                          disabled={Boolean(template.managed)}
                          onClick={handleDelete}
                        >
                          Delete template
                        </Button>
                      </span>
                    </Tooltip>
                  </Stack>
                </Form.Section>
              )}
            </Stack>
          )}
          {selectedModuleTab &&
            (selectedModuleTab.Component ? (
              <selectedModuleTab.Component {...tabProps} />
            ) : (
              <LockedPageTab tab={selectedModuleTab} />
            ))}
        </Box>
      </Card>
    </>
  );
};

export default TemplateDetail;
