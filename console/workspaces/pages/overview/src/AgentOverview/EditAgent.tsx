/**
 * Copyright (c) 2025, WSO2 LLC. (https://www.wso2.com).
 *
 * WSO2 LLC. licenses this file to you under the Apache License,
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

import { Box, Button, Form, Grid, Skeleton } from "@wso2/oxygen-ui";
import {
  PageLayout,
  TextInput,
  useFormValidation,
  LoadErrorNotice,
} from "@agent-management-platform/views";
import { z } from "zod";
import { generatePath, Navigate, useNavigate, useParams } from "react-router-dom";
import { useResourceAccess } from "@agent-management-platform/feature-management";
import { useGetAgent, useUpdateAgent } from "@agent-management-platform/api-client";
import { absoluteRouteMap, AgentResponse, UpdateAgentRequest, INPUT_LIMITS } from "@agent-management-platform/types";
import {
  LabelsEditor,
  MarkdownEditor,
  useUnsavedChangesGuard,
} from "@agent-management-platform/shared-component";
import { useState, useCallback, useMemo } from "react";

interface EditAgentFormProps {
  agent: AgentResponse;
  orgId: string;
  projectId: string;
  agentHref: string;
}

interface EditAgentFormValues {
  name: string;
  displayName: string;
  description?: string;
}

const editAgentSchema = z.object({
  displayName: z
    .string()
    .trim()
    .min(1, 'Display name is required')
    .min(3, 'Display name must be at least 3 characters')
    .max(100, 'Display name must be at most 100 characters'),
  name: z
    .string()
    .trim()
    .min(1, 'Name is required')
    .regex(/^[a-z0-9-]+$/, 'Name must be lowercase letters, numbers, and hyphens only (no spaces)')
    .min(3, 'Name must be at least 3 characters')
    .max(50, 'Name must be at most 50 characters'),
  description: z.string().trim().optional(),
});

function EditAgentForm({ agent, orgId, projectId, agentHref }: EditAgentFormProps) {
  const navigate = useNavigate();
  const [formData, setFormData] = useState<EditAgentFormValues>({
    name: agent.name,
    displayName: agent.displayName,
    description: agent.description || '',
  });
  const [labels, setLabels] = useState<Record<string, string>>(agent.labels ?? {});
  // A label row with an error is left out of `labels`, so it blocks saving instead.
  const [labelsHaveErrors, setLabelsHaveErrors] = useState(false);
  const [initialSnapshot] = useState(() =>
    JSON.stringify({ formData, labels }),
  );

  const { errors, validateField, validateForm, clearErrors, setFieldError } =
    useFormValidation<EditAgentFormValues>(editAgentSchema);

  const { mutate: updateAgent, isPending } = useUpdateAgent();

  const isDirty = useMemo(
    () => labelsHaveErrors || JSON.stringify({ formData, labels }) !== initialSnapshot,
    [initialSnapshot, formData, labels, labelsHaveErrors],
  );
  const { allowNavigation } = useUnsavedChangesGuard(isDirty);

  const handleFieldChange = useCallback((field: keyof EditAgentFormValues, value: string) => {
    const error = validateField(field, value);
    setFieldError(field, error);
    setFormData(prevData => ({ ...prevData, [field]: value }));
  }, [validateField, setFieldError]);

  const handleCancel = () => allowNavigation(() => navigate(agentHref));

  const handleSubmit = (e: React.FormEvent) => {
    e.preventDefault();

    if (!validateForm(formData) || labelsHaveErrors) {
      return;
    }

    // Always send labels so removing the last one clears them ({} = clear,
    // absent = leave unchanged on the backend).
    const payload: UpdateAgentRequest = {
      displayName: formData.displayName,
      description: formData.description,
      labels,
    };

    updateAgent(
      {
        params: {
          orgName: orgId,
          projName: projectId,
          agentName: agent.name,
        },
        body: payload,
      },
      {
        onSuccess: () => {
          clearErrors();
          allowNavigation(() => navigate(agentHref));
        },
      }
    );
  };

  const isValid =
    !errors.displayName &&
    !errors.description &&
    !labelsHaveErrors &&
    formData.displayName.trim().length > 0;

  return (
    <form onSubmit={handleSubmit}>
      <Box display="flex" flexDirection="column" gap={2} flexGrow={1}>
        <Form.Stack spacing={3}>
          <Grid container spacing={2}>
            <Grid size={{ xs: 12, md: 12, xl: 8 }}>
              <TextInput
                maxLength={INPUT_LIMITS.NAME}
                hideCharacterCount={formData.displayName.length < INPUT_LIMITS.NAME}
                placeholder="e.g., Customer Support Agent"
                label="Name"
                value={formData.displayName}
                onChange={(e) => handleFieldChange('displayName', e.target.value)}
                error={!!errors.displayName}
                helperText={errors.displayName}
                disabled={isPending}
              />
            </Grid>
            <Grid size={{ xs: 12, md: 12, xl: 8 }}>
              <Form.ElementWrapper label="Description (optional)" name="description">
                <MarkdownEditor
                  id="description"
                  placeholder="Short description of what this agent does. Markdown is supported."
                  value={formData.description || ''}
                  onChange={(value) => handleFieldChange('description', value)}
                  error={!!errors.description}
                  helperText={errors.description}
                  disabled={isPending}
                />
              </Form.ElementWrapper>
            </Grid>
            <Grid size={{ xs: 12, md: 12, xl: 8 }}>
              <LabelsEditor
                description="Attach key/value labels to organize and filter agents."
                value={labels}
                onChange={setLabels}
                onValidityChange={setLabelsHaveErrors}
                disabled={isPending}
              />
            </Grid>
          </Grid>
        </Form.Stack>
        <Box display="flex" gap={1} mt={2}>
          <Button
            variant="outlined"
            color="inherit"
            onClick={handleCancel}
            disabled={isPending}
          >
            Cancel
          </Button>
          <Button
            type="submit"
            variant="contained"
            color="primary"
            disabled={!isValid || isPending}
          >
            {isPending ? "Saving…" : "Save changes"}
          </Button>
        </Box>
      </Box>
    </form>
  );
}

export function EditAgent() {
  const { orgId = "", projectId = "", agentId = "" } = useParams<{
    orgId: string;
    projectId: string;
    agentId: string;
  }>();
  const { canWrite } = useResourceAccess("agent");
  const { data: agent, isLoading, error, refetch } = useGetAgent({
    orgName: orgId,
    projName: projectId,
    agentName: agentId,
  });
  const agentHref = generatePath(
    absoluteRouteMap.children.org.children.projects.children.agents.path,
    { orgId, projectId, agentId },
  );

  if (!canWrite) {
    return <Navigate to={agentHref} replace />;
  }

  return (
    <PageLayout
      title="Edit Agent"
      disableIcon
      backHref={agentHref}
      backLabel="Back to agent"
    >
      {isLoading ? (
        <Skeleton variant="rounded" width="100%" height={400} />
      ) : !agent ? (
        <LoadErrorNotice
          entityLabel="agent"
          error={error}
          onRetry={() => refetch()}
          backHref={generatePath(
            absoluteRouteMap.children.org.children.projects.children.agentListing.path,
            { orgId, projectId },
          )}
          backLabel="Back to agents"
        />
      ) : (
        <EditAgentForm
          agent={agent}
          orgId={orgId}
          projectId={projectId}
          agentHref={agentHref}
        />
      )}
    </PageLayout>
  );
}

export default EditAgent;
