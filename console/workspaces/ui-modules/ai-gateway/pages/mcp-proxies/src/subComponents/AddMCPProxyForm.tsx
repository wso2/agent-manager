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
import { useNavigate, useParams, useSearchParams } from "react-router-dom";
import {
  useCreateMCPProxy,
  useGetMCPServer,
  useListMCPServers,
  useListProjectMCPServers,
} from "@agent-management-platform/api-client";
import {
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
import { mcpProxyPaths, useUnsavedChangesGuard } from "@agent-management-platform/shared-component";
import { z } from "zod";
import { GatewayPicker } from "./GatewayPicker";
import { newProxyEndpoint } from "./mcpEndpoints";
import { generatedProxyName, randomNameSuffix } from "./proxyName";
import { useEgressGateways } from "./useEgressGateways";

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
  const { orgId, projectId } = useParams<{ orgId: string; projectId?: string }>();
  // A project proxy's context is already served under its project.
  const contextBase = projectId ? "/" : "/default/";
  const createMCPProxy = useCreateMCPProxy();
  const egress = useEgressGateways(orgId ?? "");
  // The proxy fronts a registered MCP server (a core resource), which gives it its upstream,
  // credential and tools. Both live in the same scope, so a project offers only its own servers.
  const { data: orgServers } = useListMCPServers(
    { orgName: projectId ? "" : (orgId ?? "") },
    { limit: 100 },
  );
  const { data: projectServers } = useListProjectMCPServers({
    orgName: orgId,
    projName: projectId,
  });
  const serversData = projectId ? projectServers : orgServers;
  const [searchParams] = useSearchParams();
  const preselectedServer = searchParams.get("mcpServer");
  // Fetched by ID too: the list returns one page, which may not include it.
  const { data: requestedServer } = useGetMCPServer({
    orgName: orgId ?? "",
    mcpServerId: preselectedServer ?? undefined,
  });
  const servers = useMemo(() => {
    const list = serversData?.servers ?? [];
    return requestedServer &&
      requestedServer.projectName === projectId &&
      !list.some((s) => s.id === requestedServer.id)
      ? [...list, requestedServer]
      : list;
  }, [serversData, requestedServer, projectId]);
  const [mcpServer, setMcpServer] = useState("");

  const [nameSuffix] = useState(randomNameSuffix);
  const [proxyName, setProxyName] = useState("");
  const [proxyVersion, setProxyVersion] = useState(DEFAULT_PROXY_VERSION);
  const [proxyDescription, setProxyDescription] = useState("");
  const [proxyContext, setProxyContext] = useState("");
  const [handle, setHandle] = useState("");
  const [handleEdited, setHandleEdited] = useState(false);
  const [isHandleEditable, setIsHandleEditable] = useState(false);
  // Null until the user picks; the default is not their change.
  const [pickedGateways, setPickedGateways] = useState<string[] | null>(null);
  const gateways = pickedGateways ?? egress.defaultSelection;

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
    pickedGateways !== null;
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
      const previousContext = proxyName ? `${contextBase}${toHandle(proxyName)}` : "";
      setProxyName(value);
      if (!proxyContext || proxyContext === previousContext) {
        setProxyContext(value ? `${contextBase}${toHandle(value)}` : "");
      }
      if (!handleEdited && !mcpServer) {
        setHandle(toHandle(value));
      }
    },
    [contextBase, proxyContext, proxyName, handleEdited, mcpServer],
  );

  const handleHandleChange = useCallback((value: string) => {
    setHandleEdited(true);
    setHandle(toHandle(value));
  }, []);

  // Generates the proxy name/context from the chosen server, again when the server changes,
  // unless the user typed their own. They remain editable; the handle is the server's.
  // Set once preselection ran, or once the user picked a server themselves.
  const preselected = useRef(false);
  const handleServerChange = useCallback(
    (serverHandle: string) => {
      preselected.current = true;
      setMcpServer(serverHandle);
      const server = servers.find((s) => s.id === serverHandle);
      const previous = servers.find((s) => s.id === mcpServer);
      const isGenerated =
        !proxyName || proxyName === generatedProxyName(previous?.name ?? "", nameSuffix);
      if (isGenerated && server) {
        handleNameChange(generatedProxyName(server.name, nameSuffix));
      }
      // The API refuses any handle but the server's. Set last: the name change derives one.
      setHandle(serverHandle);
      setIsHandleEditable(false);
    },
    [handleNameChange, mcpServer, nameSuffix, proxyName, servers],
  );

  useEffect(() => {
    if (preselected.current || !preselectedServer) return;
    const server = servers.find((s) => s.id === preselectedServer);
    if (!server) return;
    preselected.current = true;
    // Fill only what the user hasn't typed yet; their own edits stay dirty.
    const fill = { ...baseline, server: server.id };
    const generated = generatedProxyName(server.name, nameSuffix);
    setMcpServer(server.id);
    if (!proxyName) {
      fill.name = generated;
      setProxyName(generated);
    }
    fill.handle = server.id;
    setHandle(server.id);
    if (!proxyContext) {
      fill.context = `${contextBase}${toHandle(proxyName || generated)}`;
      setProxyContext(fill.context);
    }
    setBaseline(fill);
  }, [
    baseline, contextBase, nameSuffix, preselectedServer, proxyContext, proxyName, servers,
  ]);

  const handleCreate = useCallback(async () => {
    if (!orgId || !mcpServer || gateways.length === 0) return;
    if (!validateForm({ version: proxyVersion })) return;

    const name = proxyName.trim();

    // The MCP server gives the proxy its upstream and tools; its one endpoint names the
    // gateways to deploy to.
    const body: MCPProxy = {
      id: mcpServer || toHandle(handle || name),
      name,
      version: proxyVersion.trim(),
      description: proxyDescription.trim() || undefined,
      context: proxyContext.trim() || undefined,
      mcpServer,
      projectName: projectId,
      endpoints: [newProxyEndpoint(gateways)],
    };

    const created = await createMCPProxy.mutateAsync({ params: { orgName: orgId }, body });
    // Land inside the server that was just registered, not back on the listing.
    const proxyId = created?.id ?? body.id;
    const paths = mcpProxyPaths(orgId, projectId);
    allowNavigation(() =>
      navigate(proxyId ? paths.view(proxyId) : paths.list),
    );
  }, [
    allowNavigation,
    createMCPProxy,
    gateways,
    navigate,
    orgId,
    projectId,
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
    gateways.length > 0 &&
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
                  {projectId
                    ? "No MCP servers are registered in this project yet. Register one under MCP servers first."
                    : "No MCP servers are registered yet. Register one under MCP servers first."}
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
              helperText={projectId ? `Served under /${projectId}` : undefined}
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
          <Typography variant="subtitle1">Gateways</Typography>
          <Typography variant="body2" color="text.secondary">
            {egress.gateways.length > 1 && "Pick where the proxy is deployed. "}
            You can change this later on its Deployment tab.
          </Typography>
          <GatewayPicker
            gateways={egress.gateways}
            isLoading={egress.isLoading}
            error={egress.error}
            value={gateways}
            onChange={setPickedGateways}
            disabled={isCreating}
          />
        </Stack>
      </Form.Stack>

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
