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

import React, { useCallback, useMemo, useState } from "react";
import {
  Alert,
  Box,
  Button,
  Form,
  Grid,
  CircularProgress,
  Stack,
  Typography,
} from "@wso2/oxygen-ui";
import {
  PageLayout,
  TextInput,
  useFormValidation,
  LoadErrorNotice,
} from "@agent-management-platform/views";
import {
  useGetMCPProxy,
  useUpdateMCPProxy,
} from "@agent-management-platform/api-client";
import {
  managedLockReason,
  mcpProxyPaths,
  useUnsavedChangesGuard,
} from "@agent-management-platform/shared-component";
import {
  type MCPProxy,
  INPUT_LIMITS,
} from "@agent-management-platform/types";
import { useNavigate, useParams } from "react-router-dom";
import { z } from "zod";

interface EditMCPProxyFormValues {
  name: string;
  version: string;
  context?: string;
  description?: string;
}

const editMCPProxySchema = z.object({
  name: z.string().trim().min(1, "Name is required"),
  version: z.string().trim().min(1, "Version is required"),
  context: z.string().trim().optional(),
  description: z.string().trim().optional(),
});

interface EditMCPProxyFormProps {
  proxy: MCPProxy;
  orgId: string;
  viewHref: string;
}

function EditMCPProxyForm({
  proxy,
  orgId,
  viewHref,
}: EditMCPProxyFormProps) {
  const navigate = useNavigate();
  // A proxy an AI Gateway manages keeps only its description editable.
  const locked = !!proxy.managed;
  const [formData, setFormData] = useState<EditMCPProxyFormValues>({
    name: proxy.name,
    version: proxy.version,
    context: proxy.context ?? "",
    description: proxy.description ?? "",
  });

  const { errors, validateField, validateForm, setFieldError } =
    useFormValidation<EditMCPProxyFormValues>(editMCPProxySchema);

  const {
    mutateAsync: updateMCPProxy,
    isPending,
    error: updateError,
  } = useUpdateMCPProxy();

  const [seededSnapshot] = useState(() => JSON.stringify(formData));
  const isDirty = JSON.stringify(formData) !== seededSnapshot;
  const { allowNavigation } = useUnsavedChangesGuard(isDirty);

  const handleCancel = useCallback(() => {
    allowNavigation(() => navigate(viewHref));
  }, [allowNavigation, navigate, viewHref]);

  const handleFieldChange = useCallback(
    (field: keyof EditMCPProxyFormValues, value: string) => {
      const error = validateField(field, value);
      setFieldError(field, error);
      setFormData((prev) => ({ ...prev, [field]: value }));
    },
    [validateField, setFieldError],
  );

  const handleSubmit = useCallback(
    async (e: React.FormEvent) => {
      e.preventDefault();
      if (!validateForm(formData)) return;

      try {
        await updateMCPProxy({
          params: { orgName: orgId, proxyId: proxy.id },
          // Its endpoints go back as read: they are changed on the proxy's own page.
          body: {
            ...proxy,
            name: formData.name.trim(),
            version: formData.version.trim(),
            context: formData.context?.trim() || undefined,
            description: formData.description?.trim() || undefined,
          },
        });
        allowNavigation(() => navigate(viewHref));
      } catch {
        // Error is surfaced via updateError below.
      }
    },
    [
      formData, validateForm, updateMCPProxy, orgId, proxy, allowNavigation, navigate,
      viewHref,
    ],
  );

  const errorMessage = useMemo(() => {
    if (!updateError) return null;
    return (updateError as Error)?.message ?? "Failed to update the MCP proxy";
  }, [updateError]);

  const isValid =
    !errors.name &&
    !errors.version &&
    formData.name.trim().length > 0 &&
    formData.version.trim().length > 0;

  return (
    <form onSubmit={handleSubmit}>
      <Stack spacing={3}>
        {proxy.managed && <Alert severity="info">{managedLockReason(proxy.managed)}</Alert>}
        {errorMessage && (
          <Alert severity="error">
            <Typography variant="body2">{errorMessage}</Typography>
          </Alert>
        )}

        <Form.Stack spacing={3}>
          <Grid container spacing={2}>
            <Grid size={{ xs: 12, md: 6, xl: 4 }}>
              <TextInput
                label="Name"
                maxLength={INPUT_LIMITS.NAME}
                hideCharacterCount={formData.name.length < INPUT_LIMITS.NAME}
                value={formData.name}
                onChange={(e) => handleFieldChange("name", e.target.value)}
                error={Boolean(errors.name)}
                helperText={errors.name}
                disabled={isPending || locked}
              />
            </Grid>
            <Grid size={{ xs: 12, md: 6, xl: 4 }}>
              <TextInput
                label="Handle"
                value={proxy.id}
                disabled
                helperText="Unique, immutable identifier for the MCP proxy. Cannot be changed after the proxy is created."
              />
            </Grid>
            <Grid
              size={{ xs: 12, xl: 4 }}
              sx={{ display: { xs: "none", xl: "block" } }}
            />
            <Grid size={{ xs: 12, md: 6, xl: 4 }}>
              <TextInput
                label="Version"
                maxLength={INPUT_LIMITS.SHORT_TEXT}
                hideCharacterCount={
                  formData.version.length < INPUT_LIMITS.SHORT_TEXT
                }
                value={formData.version}
                onChange={(e) => handleFieldChange("version", e.target.value)}
                error={Boolean(errors.version)}
                helperText={errors.version}
                disabled={isPending || locked}
              />
            </Grid>
            <Grid size={{ xs: 12, md: 6, xl: 4 }}>
              <TextInput
                label="Context (optional)"
                maxLength={INPUT_LIMITS.PATH}
                hideCharacterCount={
                  (formData.context?.length ?? 0) < INPUT_LIMITS.PATH
                }
                placeholder="/default/my-mcp-proxy"
                value={formData.context}
                onChange={(e) => handleFieldChange("context", e.target.value)}
                error={Boolean(errors.context)}
                helperText={errors.context}
                disabled={isPending || locked}
              />
            </Grid>
            <Grid
              size={{ xs: 12, xl: 4 }}
              sx={{ display: { xs: "none", xl: "block" } }}
            />
            <Grid size={{ xs: 12, md: 12, xl: 8 }}>
              <TextInput
                label="Description (optional)"
                maxLength={INPUT_LIMITS.DESCRIPTION}
                hideCharacterCount={
                  (formData.description?.length ?? 0) < INPUT_LIMITS.DESCRIPTION
                }
                multiline
                minRows={3}
                value={formData.description}
                onChange={(e) =>
                  handleFieldChange("description", e.target.value)
                }
                error={Boolean(errors.description)}
                helperText={errors.description}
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
            {isPending ? "Saving..." : "Save"}
          </Button>
        </Box>
      </Stack>
    </form>
  );
}

export function EditMCPProxy() {
  const { orgId = "", projectId, proxyId = "" } = useParams<{
    orgId: string;
    projectId?: string;
    proxyId: string;
  }>();
  const { data: proxy, isLoading, error, refetch } = useGetMCPProxy({ orgName: orgId, proxyId });
  const paths = mcpProxyPaths(orgId, projectId);
  const viewHref = paths.view(proxyId);

  return (
    <PageLayout
      title="Edit MCP Proxy"
      disableIcon
      backHref={viewHref}
      backLabel="Back to MCP proxy"
    >
      {isLoading ? (
        <Box sx={{ display: "grid", placeItems: "center", minHeight: 400 }}>
          <CircularProgress aria-label="Loading MCP proxy" />
        </Box>
      ) : !proxy ? (
        <LoadErrorNotice
          entityLabel="MCP proxy"
          error={error}
          onRetry={() => refetch()}
          backHref={paths.list}
          backLabel="Back to MCP proxies"
        />
      ) : (
        <EditMCPProxyForm
          proxy={proxy}
          orgId={orgId}
          viewHref={viewHref}
        />
      )}
    </PageLayout>
  );
}

export default EditMCPProxy;
