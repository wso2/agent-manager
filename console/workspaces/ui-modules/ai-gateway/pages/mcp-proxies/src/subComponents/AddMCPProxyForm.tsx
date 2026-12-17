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

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { generatePath, useNavigate, useParams, useSearchParams } from "react-router-dom";
import {
  useCreateMCPProxy,
  useListEnvironments,
  useGetMCPServer,
  useListMCPServers,
} from "@agent-management-platform/api-client";
import {
  absoluteRouteMap,
  type MCPProxy,
  INPUT_LIMITS,
} from "@agent-management-platform/types";
import {
  Button,
  CircularProgress,
  Form,
  FormControl,
  FormLabel,
  Grid,
  IconButton,
  InputAdornment,
  MenuItem,
  Select,
  Stack,
  Typography,
} from "@wso2/oxygen-ui";
import { Edit } from "@wso2/oxygen-ui-icons-react";
import { TextInput, useFormValidation } from "@agent-management-platform/views";
import { useUnsavedChangesGuard } from "@agent-management-platform/shared-component";
import { z } from "zod";
import { type EndpointDraft } from "./EndpointFormFields";
import { EndpointsEditorSection } from "./EndpointsEditorSection";
import { draftToEndpoint } from "./mcpEndpoints";

const DEFAULT_PROXY_VERSION = "1.0.0";
// Matches the service's handle length limit (agent-manager-service/services/mcp_proxy_service.go).
const MAX_HANDLE_LENGTH = 100;

const SEMVER_PATTERN =
  /^\d+\.\d+\.\d+(?:-[0-9A-Za-z-.]+)?(?:\+[0-9A-Za-z-.]+)?$/;

interface AddMCPProxyFormValues {
  version: string;
}

const addMCPProxySchema = z.object({
  version: z
    .string()
    .trim()
    .min(1, "Version is required")
    .regex(SEMVER_PATTERN, "Use a semantic version, e.g. 0.0.1"),
});

interface AddMCPProxyFormProps {
  onCancel: () => void;
}

export function AddMCPProxyForm({ onCancel }: AddMCPProxyFormProps) {
  const navigate = useNavigate();
  const { orgId } = useParams<{ orgId: string }>();
  const createMCPProxy = useCreateMCPProxy();
  const { data: environments = [] } = useListEnvironments({
    orgName: orgId ?? "",
  });
  // The proxy fronts a registered MCP server (a core resource), which gives it its upstream,
  // credential and tools.
  const { data: serversData } = useListMCPServers({ orgName: orgId ?? "" }, { limit: 100 });
  const [searchParams] = useSearchParams();
  const preselectedServer = searchParams.get("mcpServer");
  // Fetched by ID too: the list returns one page, which may not include it.
  const { data: requestedServer } = useGetMCPServer({
    orgName: orgId ?? "",
    mcpServerId: preselectedServer ?? undefined,
  });
  const servers = useMemo(() => {
    const list = serversData?.servers ?? [];
    return requestedServer && !list.some((s) => s.id === requestedServer.id)
      ? [...list, requestedServer]
      : list;
  }, [serversData, requestedServer]);
  const [mcpServer, setMcpServer] = useState("");

  const [proxyName, setProxyName] = useState("");
  const [proxyVersion, setProxyVersion] = useState(DEFAULT_PROXY_VERSION);
  const [proxyDescription, setProxyDescription] = useState("");
  const [proxyContext, setProxyContext] = useState("");
  const [handle, setHandle] = useState("");
  const [handleEdited, setHandleEdited] = useState(false);
  const [isHandleEditable, setIsHandleEditable] = useState(false);
  const [endpoints, setEndpoints] = useState<EndpointDraft[]>([]);
  const [addOpen, setAddOpen] = useState(false);
  const [editingId, setEditingId] = useState<string | null>(null);

  const { errors, validateField, validateForm, setFieldError } =
    useFormValidation<AddMCPProxyFormValues>(addMCPProxySchema);

  // Derived from the handle actually submitted (toHandle(handle || name)), so a handle
  // auto-generated from a long name is caught too, not just a manually-typed one.
  const effectiveHandle = mcpServer || toHandle(handle || proxyName);
  const handleLengthError =
    effectiveHandle.length > MAX_HANDLE_LENGTH
      ? `Handle must be at most ${MAX_HANDLE_LENGTH} characters (currently ${effectiveHandle.length}).`
      : undefined;

  const isCreating = createMCPProxy.isPending;

  // Values filled in from a ?mcpServer= preselection aren't the user's changes.
  const [baseline, setBaseline] = useState({ name: "", context: "", handle: "", server: "" });
  const isDirty =
    proxyName !== baseline.name ||
    proxyVersion !== DEFAULT_PROXY_VERSION ||
    Boolean(proxyDescription) ||
    proxyContext !== baseline.context ||
    handle !== baseline.handle ||
    mcpServer !== baseline.server ||
    endpoints.length > 0;
  const { allowNavigation } = useUnsavedChangesGuard(isDirty);

  const handleVersionChange = useCallback(
    (value: string) => {
      setProxyVersion(value);
      setFieldError("version", validateField("version", value));
    },
    [validateField, setFieldError],
  );

  const handleNameChange = useCallback(
    (value: string) => {
      const previousContext = proxyName ? `/default/${toHandle(proxyName)}` : "";
      setProxyName(value);
      if (!proxyContext || proxyContext === previousContext) {
        setProxyContext(value ? `/default/${toHandle(value)}` : "");
      }
      if (!handleEdited && !mcpServer) {
        setHandle(toHandle(value));
      }
    },
    [proxyContext, proxyName, handleEdited, mcpServer],
  );

  const handleHandleChange = useCallback((value: string) => {
    setHandleEdited(true);
    setHandle(toHandle(value));
  }, []);

  // Convenience: seed the proxy name/context/handle from the chosen server when the user
  // hasn't typed them yet. They remain fully editable.
  // Set once preselection ran, or once the user picked a server themselves.
  const preselected = useRef(false);
  const handleServerChange = useCallback(
    (serverHandle: string) => {
      preselected.current = true;
      setMcpServer(serverHandle);
      // A server's proxy is named after the server: the API refuses any other handle.
      setHandle(serverHandle);
      setIsHandleEditable(false);
      const server = servers.find((s) => s.id === serverHandle);
      if (!proxyName && server) {
        setProxyName(server.name);
        if (!proxyContext) {
          setProxyContext(`/default/${toHandle(server.name)}`);
        }
      }
    },
    [proxyContext, proxyName, servers],
  );

  useEffect(() => {
    if (preselected.current || !preselectedServer) return;
    const server = servers.find((s) => s.id === preselectedServer);
    if (!server) return;
    preselected.current = true;
    // Fill only what the user hasn't typed yet; their own edits stay dirty.
    const fill = { ...baseline, server: server.id };
    setMcpServer(server.id);
    if (!proxyName) {
      fill.name = server.name;
      setProxyName(server.name);
    }
    fill.handle = server.id;
    setHandle(server.id);
    if (!proxyContext) {
      fill.context = `/default/${toHandle(server.name)}`;
      setProxyContext(fill.context);
    }
    setBaseline(fill);
  }, [baseline, preselectedServer, proxyContext, proxyName, servers]);

  const handleCreate = useCallback(async () => {
    if (!orgId || !mcpServer || endpoints.length === 0) return;
    if (!validateForm({ version: proxyVersion })) return;

    const name = proxyName.trim();

    // The MCP server gives the proxy its upstream and tools; each endpoint carries its
    // gateway settings and is bound to one or more environments. The org-level proxy is a
    // grouping and deploys nothing itself.
    const body: MCPProxy = {
      id: mcpServer || toHandle(handle || name),
      name,
      version: proxyVersion.trim(),
      description: proxyDescription.trim() || undefined,
      context: proxyContext.trim() || undefined,
      mcpServer,
      endpoints: (() => {
        const usedHandles = new Set<string>();
        return endpoints.map((endpoint, index) =>
          draftToEndpoint(endpoint, index, undefined, usedHandles),
        );
      })(),
    };

    const created = await createMCPProxy.mutateAsync({ params: { orgName: orgId }, body });
    // Land inside the server that was just registered, not back on the listing.
    const proxyId = created?.id ?? body.id;
    const mcpProxies = absoluteRouteMap.children.org.children.mcpProxies;
    allowNavigation(() =>
      navigate(
        proxyId
          ? generatePath(mcpProxies.children.view.path, { orgId, proxyId })
          : generatePath(mcpProxies.path, { orgId }),
      ),
    );
  }, [
    allowNavigation,
    createMCPProxy,
    endpoints,
    navigate,
    orgId,
    proxyContext,
    proxyDescription,
    handle,
    mcpServer,
    proxyName,
    proxyVersion,
    validateForm,
  ]);

  const canCreate =
    Boolean(proxyName.trim()) &&
    Boolean(handle.trim()) &&
    Boolean(proxyVersion.trim()) &&
    !errors.version &&
    !handleLengthError &&
    Boolean(mcpServer) &&
    endpoints.length > 0 &&
    !isCreating;

  return (
    <Stack spacing={3}>
      <Form.Stack spacing={3}>
        <Grid container spacing={2}>
          <Grid size={{ xs: 12, md: 12, xl: 8 }}>
            <FormControl fullWidth>
              <FormLabel id="mcp-server-label">MCP server</FormLabel>
              <Select
                size="small"
                labelId="mcp-server-label"
                value={mcpServer}
                displayEmpty
                onChange={(e) => handleServerChange(e.target.value as string)}
                renderValue={(v) => {
                  if (!v) return "Select a registered MCP server";
                  return servers.find((s) => s.id === v)?.name ?? (v as string);
                }}
              >
                {servers.map((server) => (
                  <MenuItem key={server.id} value={server.id}>
                    {server.name}
                  </MenuItem>
                ))}
              </Select>
              {serversData && servers.length === 0 && (
                <Typography variant="caption" color="text.secondary" sx={{ mt: 0.5 }}>
                  No MCP servers are registered yet. Register one under MCP servers first.
                </Typography>
              )}
            </FormControl>
          </Grid>
          <Grid
            size={{ xs: 12, xl: 4 }}
            sx={{ display: { xs: "none", xl: "block" } }}
          />
          <Grid size={{ xs: 12, md: 6, xl: 4 }}>
            <TextInput
              label="Name"
              placeholder="e.g. GitHub MCP Proxy"
              maxLength={INPUT_LIMITS.NAME}
              hideCharacterCount={proxyName.length < INPUT_LIMITS.NAME}
              value={proxyName}
              onChange={(event) => handleNameChange(event.target.value)}
            />
          </Grid>
          <Grid size={{ xs: 12, md: 6, xl: 4 }}>
            <TextInput
              label="Handle"
              placeholder="e.g. github-mcp-proxy"
              maxLength={MAX_HANDLE_LENGTH}
              hideCharacterCount={!isHandleEditable || handle.length < MAX_HANDLE_LENGTH}
              value={handle}
              onChange={(event) => handleHandleChange(event.target.value)}
              error={Boolean(handleLengthError)}
              helperText={
                handleLengthError ??
                (mcpServer
                  ? "The MCP server's handle: a server's proxy is named after it."
                  : "Generated from the name. Unique and immutable once registered.")
              }
              disabled={!isHandleEditable && !handle}
              slotProps={{
                htmlInput: { readOnly: !isHandleEditable },
                input: {
                  endAdornment: !isHandleEditable && !mcpServer && (
                    <InputAdornment position="end">
                      <IconButton
                        size="small"
                        aria-label="Edit handle"
                        onClick={() => setIsHandleEditable(true)}
                      >
                        <Edit size={16} />
                      </IconButton>
                    </InputAdornment>
                  ),
                },
              }}
            />
          </Grid>
          <Grid
            size={{ xs: 12, xl: 4 }}
            sx={{ display: { xs: "none", xl: "block" } }}
          />
          <Grid size={{ xs: 12, md: 6, xl: 4 }}>
            <TextInput
              label="Version"
              placeholder="1.0.0"
              maxLength={INPUT_LIMITS.SHORT_TEXT}
              hideCharacterCount={proxyVersion.length < INPUT_LIMITS.SHORT_TEXT}
              value={proxyVersion}
              onChange={(event) => handleVersionChange(event.target.value)}
              error={Boolean(errors.version)}
              helperText={errors.version}
            />
          </Grid>
          <Grid size={{ xs: 12, md: 6, xl: 4 }}>
            <TextInput
              label="Context (optional)"
              placeholder="/github"
              maxLength={INPUT_LIMITS.PATH}
              hideCharacterCount={proxyContext.length < INPUT_LIMITS.PATH}
              value={proxyContext}
              onChange={(event) => setProxyContext(event.target.value)}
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
                proxyDescription.length < INPUT_LIMITS.DESCRIPTION
              }
              multiline
              minRows={3}
              value={proxyDescription}
              onChange={(event) => setProxyDescription(event.target.value)}
              placeholder="What is this proxy for?"
            />
          </Grid>
        </Grid>

        <Stack spacing={2}>
          <Typography variant="subtitle1">Endpoints</Typography>
          <Typography variant="body2" color="text.secondary">
            {environments.length > 1
              ? "Add an endpoint and assign it to one or more environments: where the gateway serves the MCP server. Environments without an endpoint are simply left unconfigured."
              : "Add an endpoint: where the gateway serves the MCP server."}
          </Typography>

          <EndpointsEditorSection
            orgId={orgId ?? ""}
            environments={environments}
            endpoints={endpoints}
            onEndpointsChange={setEndpoints}
            addOpen={addOpen}
            onAddOpenChange={setAddOpen}
            editingId={editingId}
            onEditingIdChange={setEditingId}
            emptyStateText="No endpoints added yet."
            maxEndpoints={1}
          />
        </Stack>
      </Form.Stack>

      {addOpen || editingId !== null ? null : (
        <Stack direction="row" spacing={1}>
          <Button variant="outlined" onClick={() => allowNavigation(onCancel)}>
            Cancel
          </Button>
          <Button
            variant="contained"
            disabled={!canCreate}
            onClick={handleCreate}
            startIcon={
              isCreating ? (
                <CircularProgress size={16} color="inherit" />
              ) : undefined
            }
          >
            {isCreating ? "Creating" : "Create"}
          </Button>
        </Stack>
      )}
    </Stack>
  );
}

function toHandle(value: string): string {
  const handle = value
    .trim()
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "");
  return handle || "mcp-proxy";
}
