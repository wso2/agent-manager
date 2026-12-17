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

import { type ComponentType, useCallback, useMemo, useState } from "react";
import { Navigate, useNavigate, useParams } from "react-router-dom";
import { useCreateMCPServer } from "@agent-management-platform/api-client";
import {
  INPUT_LIMITS,
  PLUGIN_MOUNT_POINTS,
  type MCPServerRegisterExtension,
  type MCPServerRegisterPanelProps,
} from "@agent-management-platform/types";
import {
  PageLayout,
  TextInput,
  useExternalComponentModulesByMountPoint,
  useReturnTo,
} from "@agent-management-platform/views";
import { useFeatureAccess } from "@agent-management-platform/feature-management";
import {
  MCPServerConnectStep,
  mcpServerPaths,
  useMCPServerConnection,
  useUnsavedChangesGuard,
} from "@agent-management-platform/shared-component";
import { Button, CircularProgress, Grid, Stack } from "@wso2/oxygen-ui";

// Matches the service's handle rules: lowercase letters, digits and hyphens.
const MAX_HANDLE_LENGTH = 100;

export function toHandle(value: string): string {
  return value
    .trim()
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "")
    .slice(0, MAX_HANDLE_LENGTH);
}

type Step = "connect" | "details";

/**
 * Registers an MCP server, in the project the URL names if any: connect and fetch its info,
 * then name it.
 */
export function RegisterMCPServer() {
  const { orgId = "", projectId } = useParams<{ orgId: string; projectId?: string }>();
  const navigate = useNavigate();
  // Registering, and the fetch-server-info it starts with, need mcp_server:create.
  const canWrite = useFeatureAccess("mcp_server_create");
  const create = useCreateMCPServer();

  const [step, setStep] = useState<Step>("connect");
  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const [version, setVersion] = useState("");
  const [touched, setTouched] = useState({ name: false, version: false });
  // The server's own name and version are the starting point.
  const connection = useMCPServerConnection(orgId, ({ serverInfo }) => {
    const { name: serverName, version: serverVersion } = serverInfo ?? {};
    if (typeof serverName === "string") setName((current) => current || serverName);
    if (typeof serverVersion === "string" && serverVersion.trim()) {
      const v = serverVersion.trim();
      setVersion((current) => current || (v.startsWith("v") ? v : `v${v}`));
    }
  });
  const { info, upstream } = connection;
  const [registering, setRegistering] = useState(false);
  // What modules set up along with the server (e.g. a gateway proxy), by module.
  const panels = useExternalComponentModulesByMountPoint(PLUGIN_MOUNT_POINTS.mcpServerRegister);
  const [extensions, setExtensions] = useState<Record<string, MCPServerRegisterExtension>>({});
  const panelChange = useMemo(() => {
    const byModule: Record<string, MCPServerRegisterPanelProps["onChange"]> = {};
    panels.forEach((panel) => {
      byModule[panel.moduleName] = (ext) =>
        setExtensions((prev) => {
          const next = { ...prev };
          if (ext) next[panel.moduleName] = ext;
          else delete next[panel.moduleName];
          return next;
        });
    });
    return byModule;
  }, [panels]);

  const listPath = mcpServerPaths(orgId, projectId).list;
  // Cancel and Back go to the page that opened this one, such as the organization overview.
  const returnTo = useReturnTo(listPath);
  const isDirty = connection.isDirty || Boolean(name || version || description);
  const { allowNavigation } = useUnsavedChangesGuard(isDirty);

  const handle = toHandle(name);

  const handleRegister = useCallback(async () => {
    if (!info) return;
    const created = await create.mutateAsync({
      params: { orgName: orgId },
      body: {
        id: handle,
        name: name.trim(),
        description: description.trim() || undefined,
        upstream,
        mcpSpecVersions: info.supportedVersions,
        tools: info.tools ?? [],
        prompts: info.prompts ?? [],
        resources: info.resources ?? [],
        serverInfo: { ...info.serverInfo, version: version.trim() },
        projectName: projectId,
      },
    });
    // The server exists either way; a failed step reports its own error.
    for (const ext of Object.values(extensions)) {
      await ext
        .afterRegister({ id: created.id, name: name.trim(), version: version.trim() })
        .catch(() => undefined);
    }
    allowNavigation(() => navigate(mcpServerPaths(orgId, projectId).view(created.id)));
  }, [
    allowNavigation, create, description, extensions, handle, info, name, navigate, orgId,
    projectId, upstream, version,
  ]);

  if (!canWrite) {
    return <Navigate to={listPath} replace />;
  }

  const extensionsReady = Object.values(extensions).every((ext) => ext.ready);
  const canRegister =
    Boolean(info && name.trim() && handle && version.trim()) &&
    extensionsReady &&
    !create.isPending &&
    !registering;
  const nameError = touched.name && !name.trim() ? "Enter a name" : undefined;
  const versionError = touched.version && !version.trim() ? "Enter a version" : undefined;
  const cancel = () => allowNavigation(() => navigate(returnTo));

  const detailsForm = (
    <Grid container spacing={2}>
      <Grid size={{ xs: 12, md: 8 }}>
        <TextInput
          label="Name"
          placeholder="e.g. GitHub"
          maxLength={INPUT_LIMITS.NAME}
          hideCharacterCount
          value={name}
          onChange={(e) => setName(e.target.value)}
          onBlur={() => setTouched((t) => ({ ...t, name: true }))}
          error={Boolean(nameError)}
          helperText={nameError}
        />
      </Grid>
      <Grid size={{ xs: 12, md: 4 }}>
        <TextInput
          label="Version"
          placeholder="e.g. v1.0.0"
          maxLength={INPUT_LIMITS.NAME}
          hideCharacterCount
          value={version}
          onChange={(e) => setVersion(e.target.value)}
          onBlur={() => setTouched((t) => ({ ...t, version: true }))}
          error={Boolean(versionError)}
          helperText={versionError}
        />
      </Grid>
      <Grid size={{ xs: 12 }}>
        <TextInput
          label="Description (optional)"
          placeholder="e.g. Reads and updates GitHub issues"
          maxLength={INPUT_LIMITS.DESCRIPTION}
          hideCharacterCount
          multiline
          minRows={3}
          value={description}
          onChange={(e) => setDescription(e.target.value)}
        />
      </Grid>
      <Grid size={{ xs: 12 }}>
        <TextInput
          label="Target"
          value={upstream.url}
          slotProps={{ input: { readOnly: true } }}
        />
      </Grid>
    </Grid>
  );

  return (
    <PageLayout
      title="Register an MCP Server"
      backHref={returnTo}
      backLabel={returnTo === listPath ? "Back to MCP servers" : "Back"}
      disableIcon
    >
      <Stack
        spacing={2.5}
        sx={{ mt: -2, maxWidth: { lg: "66%" }, display: step === "details" ? "flex" : "none" }}
      >
        {detailsForm}
        {panels.map((panel) => {
          const Panel = panel.component as unknown as ComponentType<MCPServerRegisterPanelProps>;
          return (
            <Panel
              key={panel.moduleName}
              orgId={orgId}
              projectId={projectId}
              serverName={name}
              onChange={panelChange[panel.moduleName]}
              busy={registering}
            />
          );
        })}
        <Stack direction="row" spacing={1}>
          <Button variant="outlined" onClick={() => setStep("connect")}>
            Back
          </Button>
          <Button
            variant="contained"
            disabled={!canRegister}
            onClick={() => {
              setRegistering(true);
              void handleRegister()
                .catch(() => undefined)
                .finally(() => setRegistering(false));
            }}
            startIcon={registering ? <CircularProgress size={16} /> : undefined}
          >
            Register
          </Button>
        </Stack>
      </Stack>
      {step === "connect" && (
        <MCPServerConnectStep
          connection={connection}
          onCancel={cancel}
          onNext={() => setStep("details")}
        />
      )}
    </PageLayout>
  );
}

export default RegisterMCPServer;
