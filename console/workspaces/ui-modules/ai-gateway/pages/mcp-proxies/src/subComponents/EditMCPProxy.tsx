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
  Skeleton,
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
  useListEnvironments,
  useListGateways,
  useUpdateMCPProxy,
} from "@agent-management-platform/api-client";
import {
  managedLockReason,
  useUnsavedChangesGuard,
} from "@agent-management-platform/shared-component";
import {
  absoluteRouteMap,
  type Environment,
  type MCPProxy,
  INPUT_LIMITS,
} from "@agent-management-platform/types";
import { generatePath, useNavigate, useParams } from "react-router-dom";
import { z } from "zod";
import { type EndpointDraft } from "./EndpointFormFields";
import { EndpointsEditorSection } from "./EndpointsEditorSection";
import { draftToEndpoint, endpointToDraft } from "./mcpEndpoints";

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
  environments: Environment[];
  // The environment each of the organization's gateways belongs to, by gateway handle. The
  // proxy names gateways and the editor works per environment, so the drafts are seeded
  // through it.
  envOfGateway: (gatewayHandle: string) => string | undefined;
  viewHref: string;
}

function EditMCPProxyForm({
  proxy,
  orgId,
  environments,
  envOfGateway,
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

  // --- Endpoints section state ---
  // Seeded once from the proxy's native endpoints; a draft seeded from a backend
  // endpoint keeps its handle as its id.
  const [endpoints, setEndpoints] = useState<EndpointDraft[]>(() =>
    (proxy.endpoints ?? []).map((endpoint) => endpointToDraft(endpoint, envOfGateway)),
  );
  const [addOpen, setAddOpen] = useState(false);
  const [editingId, setEditingId] = useState<string | null>(null);

  const [seededSnapshot] = useState(() => JSON.stringify({ formData, endpoints }));
  // An endpoint being added/edited inline isn't in `endpoints` until the user
  // applies it, so its form reports its own dirty state.
  const [isEndpointFormDirty, setIsEndpointFormDirty] = useState(false);
  const isDirty =
    isEndpointFormDirty || JSON.stringify({ formData, endpoints }) !== seededSnapshot;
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

      // Match each draft back to its source endpoint by handle so an edited endpoint
      // keeps its policies, security and tool-scope bindings; drafts added this session
      // have no match and get freshly derived handles + default security.
      const existingByHandle = new Map(
        (proxy.endpoints ?? []).map((endpoint) => [endpoint.id, endpoint]),
      );
      const usedHandles = new Set<string>();
      // Locked endpoints go back exactly as read, so the backend sees them unchanged.
      const nextEndpoints = locked
        ? (proxy.endpoints ?? [])
        : endpoints.map((draft, index) =>
            draftToEndpoint(
              draft,
              index,
              existingByHandle.get(draft.id),
              usedHandles,
            ),
          );

      try {
        await updateMCPProxy({
          params: { orgName: orgId, proxyId: proxy.id },
          body: {
            ...proxy,
            name: formData.name.trim(),
            version: formData.version.trim(),
            context: formData.context?.trim() || undefined,
            description: formData.description?.trim() || undefined,
            endpoints: nextEndpoints,
          },
        });
        allowNavigation(() => navigate(viewHref));
      } catch {
        // Error is surfaced via updateError below.
      }
    },
    [
      formData, validateForm, endpoints, updateMCPProxy, orgId, proxy, locked,
      allowNavigation, navigate, viewHref,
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

          <Stack spacing={2}>
            <Typography variant="subtitle1">Endpoints</Typography>
            <Typography variant="body2" color="text.secondary">
              {environments.length > 1
                ? "Endpoints map the MCP server to environments. Editing an endpoint updates where and how the gateway serves it. Environments left without an endpoint become unconfigured."
                : "Editing an endpoint updates where and how the gateway serves the MCP server."}
            </Typography>

            <EndpointsEditorSection
              orgId={orgId}
              environments={environments}
              endpoints={endpoints}
              onEndpointsChange={setEndpoints}
              addOpen={addOpen}
              onAddOpenChange={setAddOpen}
              editingId={editingId}
              onEditingIdChange={setEditingId}
              emptyStateText="No endpoints configured yet."
              onEndpointFormDirtyChange={setIsEndpointFormDirty}
              maxEndpoints={1}
              disabled={locked}
            />
          </Stack>
        </Form.Stack>

        {addOpen || editingId !== null ? null : (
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
        )}
      </Stack>
    </form>
  );
}

export function EditMCPProxy() {
  const { orgId = "", proxyId = "" } = useParams<{ orgId: string; proxyId: string }>();
  const { data: proxy, isLoading, error, refetch } = useGetMCPProxy({ orgName: orgId, proxyId });
  const { data: environments = [], isLoading: isEnvironmentsLoading } =
    useListEnvironments({ orgName: orgId });
  // A caller who cannot list gateways still edits: its endpoints' gateways are kept as they
  // are (see endpointToDraft).
  const { data: gatewaysData, isLoading: isGatewaysLoading } = useListGateways({
    orgName: orgId,
  });
  const envOfGateway = useMemo(() => {
    const envById = new Map(
      // Endpoints name gateways by handle (metadata.name).
      (gatewaysData?.gateways ?? []).map((gw) => [gw.name, gw.environments?.[0]?.id]),
    );
    return (gatewayHandle: string) => envById.get(gatewayHandle) || undefined;
  }, [gatewaysData]);
  const viewHref = generatePath(
    absoluteRouteMap.children.org.children.mcpProxies.children.view.path,
    { orgId, proxyId },
  );

  return (
    <PageLayout
      title="Edit MCP Proxy"
      disableIcon
      backHref={viewHref}
      backLabel="Back to MCP proxy"
    >
      {isLoading || isEnvironmentsLoading || isGatewaysLoading ? (
        <Skeleton variant="rounded" width="100%" height={400} />
      ) : !proxy ? (
        <LoadErrorNotice
          entityLabel="MCP proxy"
          error={error}
          onRetry={() => refetch()}
          backHref={generatePath(absoluteRouteMap.children.org.children.mcpProxies.path, { orgId })}
          backLabel="Back to MCP proxies"
        />
      ) : (
        <EditMCPProxyForm
          proxy={proxy}
          orgId={orgId}
          environments={environments}
          envOfGateway={envOfGateway}
          viewHref={viewHref}
        />
      )}
    </PageLayout>
  );
}

export default EditMCPProxy;
