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

import { useState } from "react";
import { useNavigate, useParams } from "react-router-dom";
import { useCreateMCPProxy } from "@agent-management-platform/api-client";
import { type MCPProxy, INPUT_LIMITS } from "@agent-management-platform/types";
import {
  Button,
  CircularProgress,
  Grid,
  IconButton,
  InputAdornment,
  Stack,
  Typography,
} from "@wso2/oxygen-ui";
import { Edit } from "@wso2/oxygen-ui-icons-react";
import { FormGridSpacer, TextInput, useFormValidation } from "@agent-management-platform/views";
import {
  MCPServerConnectStep,
  mcpProxyPaths,
  useMCPServerConnection,
  useUnsavedChangesGuard,
} from "@agent-management-platform/shared-component";
import { z } from "zod";
import { GatewayPicker } from "./GatewayPicker";
import { newProxyEndpoint } from "./mcpEndpoints";
import {
  generatedProxyName,
  proxyVersion,
  randomNameSuffix,
  SEMVER_PATTERN,
  toHandle,
} from "./proxyName";
import { useEgressGateways, useGatewaySelection } from "./useEgressGateways";

// Matches the service's handle length limit (agent-manager-service/services/mcp_proxy_service.go).
const MAX_HANDLE_LENGTH = 100;

// The console's form grid sizes.
const SHORT_FIELD = { xs: 12, md: 6, xl: 4 };
const LONG_FIELD = { xs: 12, xl: 8 };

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

/**
 * Creates an MCP proxy straight from an MCP server's URL, in the project the URL names if any:
 * connect and fetch what the server offers, then name the proxy and pick its gateways. A
 * registered MCP server gets its proxy on the server's own page.
 */
export function AddMCPProxyForm({ onCancel }: AddMCPProxyFormProps) {
  const navigate = useNavigate();
  const { orgId = "", projectId } = useParams<{ orgId: string; projectId?: string }>();
  const createMCPProxy = useCreateMCPProxy();
  const egress = useEgressGateways(orgId);
  const { gateways, setPicked, hasPicked } = useGatewaySelection(egress);
  const connection = useMCPServerConnection(orgId);
  const [step, setStep] = useState<"connect" | "details">("connect");
  const [nameSuffix] = useState(randomNameSuffix);

  // Null until the user types their own; until then each follows the server or the name.
  const [typedName, setTypedName] = useState<string | null>(null);
  const [typedVersion, setTypedVersion] = useState<string | null>(null);
  const [typedHandle, setTypedHandle] = useState<string | null>(null);
  const [typedContext, setTypedContext] = useState<string | null>(null);
  const [description, setDescription] = useState("");

  const { errors, validateField, setFieldError } =
    useFormValidation<{ version: string }>(addMCPProxySchema);

  const serverInfo = connection.info?.serverInfo;
  const serverName = typeof serverInfo?.name === "string" ? serverInfo.name : "";
  const name = typedName ?? generatedProxyName(serverName, nameSuffix);
  const version = typedVersion ?? proxyVersion(serverInfo?.version);
  // The field keeps a trailing hyphen while typing; what is checked and sent has it trimmed.
  const handleDraft = typedHandle ?? toHandle(name);
  const handle = toHandle(handleDraft);
  // A project proxy's context is already served under its project.
  const contextBase = projectId ? "/" : "/default/";
  const context = typedContext ?? (toHandle(name) && `${contextBase}${toHandle(name)}`);

  const isDirty =
    connection.isDirty ||
    Boolean(description) ||
    hasPicked ||
    [typedName, typedVersion, typedHandle, typedContext].some((v) => v !== null);
  const { allowNavigation } = useUnsavedChangesGuard(isDirty);

  const isHandleEditable = typedHandle !== null;
  const handleError =
    name.trim() && !handle
      ? "Enter a handle with letters or digits."
      : handle.length > MAX_HANDLE_LENGTH
        ? `Handle must be at most ${MAX_HANDLE_LENGTH} characters (currently ${handle.length}).`
        : undefined;

  const isCreating = createMCPProxy.isPending;
  const canCreate =
    Boolean(connection.info && name.trim() && handle && version.trim()) &&
    !errors.version &&
    !handleError &&
    gateways.length > 0 &&
    !isCreating;

  const handleCreate = async () => {
    const body: MCPProxy = {
      id: handle,
      name: name.trim(),
      version: version.trim(),
      description: description.trim() || undefined,
      context: context.trim() || undefined,
      projectName: projectId,
      // The service reads the tools from the URL itself.
      endpoints: [{ ...newProxyEndpoint(gateways), upstream: { main: connection.upstream } }],
    };
    try {
      const created = await createMCPProxy.mutateAsync({ params: { orgName: orgId }, body });
      const proxyId = created?.id ?? handle;
      allowNavigation(() => navigate(mcpProxyPaths(orgId, projectId).view(proxyId)));
    } catch {
      // The mutation reports the error.
    }
  };

  if (step === "connect") {
    return (
      <MCPServerConnectStep
        connection={connection}
        onCancel={() => allowNavigation(onCancel)}
        onNext={() => setStep("details")}
      />
    );
  }

  return (
    <Stack spacing={2.5} sx={{ mt: -2 }}>
      <Grid container spacing={2}>
        <Grid size={SHORT_FIELD}>
          <TextInput
            label="Name"
            placeholder="e.g. GitHub MCP Proxy"
            maxLength={INPUT_LIMITS.NAME}
            hideCharacterCount={name.length < INPUT_LIMITS.NAME}
            value={name}
            onChange={(e) => setTypedName(e.target.value)}
          />
        </Grid>
        <Grid size={SHORT_FIELD}>
          <TextInput
            label="Version"
            placeholder="e.g. 1.0.0"
            maxLength={INPUT_LIMITS.SHORT_TEXT}
            hideCharacterCount={version.length < INPUT_LIMITS.SHORT_TEXT}
            value={version}
            onChange={(e) => {
              setTypedVersion(e.target.value);
              setFieldError("version", validateField("version", e.target.value));
            }}
            error={Boolean(errors.version)}
            helperText={errors.version}
          />
        </Grid>
        <FormGridSpacer />
        <Grid size={SHORT_FIELD}>
          <TextInput
            label="Handle"
            placeholder="e.g. github-mcp-proxy"
            maxLength={MAX_HANDLE_LENGTH}
            hideCharacterCount={!isHandleEditable || handleDraft.length < MAX_HANDLE_LENGTH}
            value={handleDraft}
            onChange={(e) =>
              setTypedHandle(e.target.value.toLowerCase().replace(/[^a-z0-9]+/g, "-"))
            }
            error={Boolean(handleError)}
            helperText={
              handleError ?? "Generated from the name. Unique, and can\u2019t be changed later."
            }
            slotProps={{
              htmlInput: { readOnly: !isHandleEditable },
              input: {
                endAdornment: !isHandleEditable && (
                  <InputAdornment position="end">
                    <IconButton
                      size="small"
                      aria-label="Edit handle"
                      onClick={() => setTypedHandle(handleDraft)}
                    >
                      <Edit size={16} />
                    </IconButton>
                  </InputAdornment>
                ),
              },
            }}
          />
        </Grid>
        <Grid size={SHORT_FIELD}>
          <TextInput
            label="Context (optional)"
            placeholder="e.g. /github"
            maxLength={INPUT_LIMITS.PATH}
            hideCharacterCount={context.length < INPUT_LIMITS.PATH}
            value={context}
            onChange={(e) => setTypedContext(e.target.value)}
            helperText={projectId ? `Served under /${projectId}` : undefined}
          />
        </Grid>
        <FormGridSpacer />
        <Grid size={LONG_FIELD}>
          <TextInput
            label="Description (optional)"
            placeholder="e.g. Reads and updates GitHub issues"
            maxLength={INPUT_LIMITS.DESCRIPTION}
            hideCharacterCount={description.length < INPUT_LIMITS.DESCRIPTION}
            multiline
            minRows={3}
            value={description}
            onChange={(e) => setDescription(e.target.value)}
          />
        </Grid>
        <FormGridSpacer />
        <Grid size={LONG_FIELD}>
          <TextInput
            label="Target"
            value={connection.upstream.url}
            slotProps={{ input: { readOnly: true } }}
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
          onChange={setPicked}
          disabled={isCreating}
        />
      </Stack>

      <Stack direction="row" spacing={1}>
        <Button variant="outlined" disabled={isCreating} onClick={() => setStep("connect")}>
          Back
        </Button>
        <Button
          variant="contained"
          disabled={!canCreate}
          onClick={() => void handleCreate()}
          startIcon={isCreating ? <CircularProgress size={16} color="inherit" /> : undefined}
        >
          Create MCP proxy
        </Button>
      </Stack>
    </Stack>
  );
}
