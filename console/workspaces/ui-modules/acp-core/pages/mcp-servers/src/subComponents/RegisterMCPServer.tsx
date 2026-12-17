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

import { type ComponentType, useCallback, useMemo, useRef, useState } from "react";
import { generatePath, Navigate, useNavigate, useParams } from "react-router-dom";
import {
  useCreateMCPServer,
  useFetchMCPServerInfo,
} from "@agent-management-platform/api-client";
import {
  absoluteRouteMap,
  INPUT_LIMITS,
  PLUGIN_MOUNT_POINTS,
  type MCPServerInfoFetchResponse,
  type MCPServerRegisterExtension,
  type MCPServerRegisterPanelProps,
  type UpstreamAuth,
} from "@agent-management-platform/types";
import {
  PageLayout,
  TextInput,
  useExternalComponentModulesByMountPoint,
} from "@agent-management-platform/views";
import { useFeatureAccess } from "@agent-management-platform/feature-management";
import {
  getErrorMessage,
  useUnsavedChangesGuard,
} from "@agent-management-platform/shared-component";
import {
  Accordion,
  AccordionDetails,
  AccordionSummary,
  Alert,
  Box,
  Button,
  Card,
  CardContent,
  CircularProgress,
  Divider,
  Grid,
  Stack,
  Tooltip,
  Typography,
} from "@wso2/oxygen-ui";
import { ChevronDown, HelpCircle, Zap } from "@wso2/oxygen-ui-icons-react";
import { UpstreamServerInfo } from "./UpstreamServerInfo";

// Matches the service's handle rules: lowercase letters, digits and hyphens.
const MAX_HANDLE_LENGTH = 100;

export const SAMPLE_MCP_SERVER_URL =
  "https://db720294-98fd-40f4-85a1-cc6a3b65bc9a-prod.e1-us-east-azure.choreoapis.dev/godzilla/mcp-everything-server/v1.0/mcp";

export function toHandle(value: string): string {
  return value
    .trim()
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "")
    .slice(0, MAX_HANDLE_LENGTH);
}

type Step = "connect" | "details";

const ADVANCED_SX = {
  borderRadius: "12px",
  overflow: "hidden",
  "&::before": { display: "none" },
  "& .MuiAccordionSummary-root": { minHeight: 48, px: 2 },
  "& .MuiAccordionSummary-content": { my: 1.5 },
};

/**
 * Registers an MCP server: connect and fetch its info, then name it.
 */
export function RegisterMCPServer() {
  const { orgId = "" } = useParams<{ orgId: string }>();
  const navigate = useNavigate();
  // Registering, and the fetch-server-info it starts with, need mcp_server:create.
  const canWrite = useFeatureAccess("mcp_server_create");
  const fetchInfo = useFetchMCPServerInfo();
  const create = useCreateMCPServer();

  const [step, setStep] = useState<Step>("connect");
  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const [version, setVersion] = useState("");
  const [touched, setTouched] = useState({ name: false, version: false });
  const [url, setUrl] = useState("");
  const [authHeader, setAuthHeader] = useState("");
  const [authValue, setAuthValue] = useState("");
  const [advancedOpen, setAdvancedOpen] = useState(false);
  const [info, setInfo] = useState<MCPServerInfoFetchResponse | null>(null);
  const [fetchError, setFetchError] = useState<string | null>(null);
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

  const listPath = generatePath(absoluteRouteMap.children.org.children.mcpServers.path, {
    orgId,
  });
  const isDirty = Boolean(name || version || description || url || authHeader || authValue);
  const { allowNavigation } = useUnsavedChangesGuard(isDirty);

  const auth = useMemo<UpstreamAuth | undefined>(() => {
    const header = authHeader.trim();
    return header ? { type: "api-key", header, value: authValue.trim() } : undefined;
  }, [authHeader, authValue]);

  // A change to where or how the server is reached makes the fetched info stale.
  const resetInfo = () => {
    setInfo(null);
    setFetchError(null);
  };

  // Drops a fetch result for a URL the user has since changed.
  const urlRef = useRef(url);
  urlRef.current = url;

  const handleFetch = useCallback(async (target: string, sendAuth = true) => {
    setFetchError(null);
    try {
      const result = await fetchInfo.mutateAsync({
        params: { orgName: orgId },
        body: { url: target.trim(), ...(sendAuth && auth ? { auth } : {}) },
      });
      if (urlRef.current !== target) return;
      setInfo(result);
      const serverName = result.serverInfo?.name;
      if (!name && typeof serverName === "string") setName(serverName);
      const serverVersion = result.serverInfo?.version;
      if (!version && typeof serverVersion === "string" && serverVersion.trim()) {
        const v = serverVersion.trim();
        setVersion(v.startsWith("v") ? v : `v${v}`);
      }
    } catch (error) {
      if (urlRef.current !== target) return;
      setInfo(null);
      setFetchError(getErrorMessage(error));
    }
  }, [auth, fetchInfo, name, orgId, version]);

  const handle = toHandle(name);

  const handleRegister = useCallback(async () => {
    if (!info) return;
    const created = await create.mutateAsync({
      params: { orgName: orgId },
      body: {
        id: handle,
        name: name.trim(),
        description: description.trim() || undefined,
        upstream: { url: url.trim(), ...(auth ? { auth } : {}) },
        mcpSpecVersions: info.supportedVersions,
        tools: info.tools ?? [],
        prompts: info.prompts ?? [],
        resources: info.resources ?? [],
        serverInfo: { ...info.serverInfo, version: version.trim() },
      },
    });
    // The server exists either way; a failed step reports its own error.
    for (const ext of Object.values(extensions)) {
      await ext
        .afterRegister({ id: created.id, name: name.trim(), version: version.trim() })
        .catch(() => undefined);
    }
    allowNavigation(() =>
      navigate(
        generatePath(absoluteRouteMap.children.org.children.mcpServers.children.view.path, {
          orgId,
          mcpServerId: created.id,
        }),
      ),
    );
  }, [
    allowNavigation, auth, create, description, extensions, handle, info, name, navigate, orgId,
    url, version,
  ]);

  if (!canWrite) {
    return <Navigate to={listPath} replace />;
  }

  const canFetch = Boolean(url.trim()) && !fetchInfo.isPending;
  const extensionsReady = Object.values(extensions).every((ext) => ext.ready);
  const canRegister =
    Boolean(info && name.trim() && handle && version.trim()) &&
    extensionsReady &&
    !create.isPending &&
    !registering;
  const nameError = touched.name && !name.trim() ? "Enter a name" : undefined;
  const versionError = touched.version && !version.trim() ? "Enter a version" : undefined;
  const cancel = () => allowNavigation(() => navigate(listPath));

  const connectForm = (
    <Stack spacing={1}>
      <Box>
        <TextInput
          label="MCP server URL"
          placeholder="e.g. https://mcp.example.com/mcp"
          maxLength={INPUT_LIMITS.URL}
          hideCharacterCount
          value={url}
          onChange={(e) => {
            setUrl(e.target.value);
            resetInfo();
          }}
        />
        <Button
          variant="text"
          size="small"
          startIcon={<Zap size={16} />}
          onClick={() => {
            // Never send the user's credential to the sample host.
            setUrl(SAMPLE_MCP_SERVER_URL);
            setAuthHeader("");
            setAuthValue("");
            resetInfo();
            void handleFetch(SAMPLE_MCP_SERVER_URL, false);
          }}
          disabled={fetchInfo.isPending}
          sx={{ mt: 1 }}
        >
          Try with sample URL
        </Button>
      </Box>
      <Accordion
        variant="outlined"
        disableGutters
        expanded={advancedOpen}
        onChange={(_, open) => setAdvancedOpen(open)}
        sx={ADVANCED_SX}
      >
        <AccordionSummary expandIcon={<ChevronDown size={18} />}>
          <Stack direction="row" spacing={1} alignItems="center">
            <Typography variant="body2" fontWeight={500}>
              Advanced configurations
            </Typography>
            <Tooltip title="Add a header when the server needs a credential to connect.">
              <Box
                component="span"
                aria-label="About advanced configurations"
                sx={{ display: "inline-flex", color: "text.secondary" }}
              >
                <HelpCircle size={16} />
              </Box>
            </Tooltip>
          </Stack>
        </AccordionSummary>
        <AccordionDetails sx={{ px: 2, pt: 0, pb: 2 }}>
          <Divider sx={{ mx: -2, mb: 2 }} />
          <Stack spacing={1.5}>
            <Typography variant="body2" fontWeight={600}>
              Configure authentication header
            </Typography>
            <Grid container spacing={2}>
              <Grid size={{ xs: 12, sm: 6 }}>
                <TextInput
                  label="Header"
                  placeholder="e.g. Authorization"
                  maxLength={INPUT_LIMITS.KEY}
                  hideCharacterCount
                  value={authHeader}
                  onChange={(e) => {
                    setAuthHeader(e.target.value);
                    resetInfo();
                  }}
                />
              </Grid>
              <Grid size={{ xs: 12, sm: 6 }}>
                <TextInput
                  label="Value"
                  placeholder="e.g. Bearer <token>"
                  type="password"
                  showPasswordToggle
                  maxLength={INPUT_LIMITS.SECRET}
                  hideCharacterCount
                  value={authValue}
                  onChange={(e) => {
                    setAuthValue(e.target.value);
                    resetInfo();
                  }}
                />
              </Grid>
            </Grid>
          </Stack>
        </AccordionDetails>
      </Accordion>
      {fetchError && <Alert severity="error">{fetchError}</Alert>}
    </Stack>
  );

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
          value={url.trim()}
          slotProps={{ input: { readOnly: true } }}
        />
      </Grid>
    </Grid>
  );

  return (
    <PageLayout
      title="Register an MCP Server"
      backHref={listPath}
      backLabel="Back to MCP servers"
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
        <Grid container spacing={3} alignItems="flex-start" sx={{ mt: -2 }}>
          <Grid size={{ xs: 12, md: 6, lg: 5 }}>
            <Stack spacing={2.5}>
              <Card variant="outlined">
                <CardContent sx={{ p: 3 }}>{connectForm}</CardContent>
              </Card>
              <Stack direction="row" spacing={1}>
                <Button variant="outlined" onClick={cancel}>
                  Cancel
                </Button>
                {info ? (
                  <Button variant="contained" onClick={() => setStep("details")}>
                    Next
                  </Button>
                ) : (
                  <Button
                    variant="contained"
                    onClick={() => void handleFetch(url)}
                    disabled={!canFetch}
                    startIcon={fetchInfo.isPending ? <CircularProgress size={16} /> : undefined}
                  >
                    Fetch server info
                  </Button>
                )}
              </Stack>
            </Stack>
          </Grid>
          {info && (
            <Grid size={{ xs: 12, md: 6, lg: 7 }}>
              <UpstreamServerInfo info={info} />
            </Grid>
          )}
        </Grid>
      )}
    </PageLayout>
  );
}

export default RegisterMCPServer;
