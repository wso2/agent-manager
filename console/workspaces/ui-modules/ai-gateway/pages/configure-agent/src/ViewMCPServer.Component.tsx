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

import { MCPIdentityConnectionDetails } from "./MCPIdentityConnectionDetails";
import { useEffect, useId, useMemo, useState } from "react";
import {
  DrawerContent,
  DrawerHeader,
  DrawerWrapper,
  PageLayout,
  TextInput,
  useIsUIModuleInstalled,
} from "@agent-management-platform/views";
import {
  CommandBlock,
  AGENTID_ENV_VAR_ROWS,
  copyToClipboard,
  EnvironmentVariablesReference,
  getErrorMessage,
  monospaceInputSx,
  resolveAuthenticationType,
  resolveMCPEndpointForEnvironment,
  useAgentIdentityCredentials,
  useOrgEnvironmentsState,
  useConfirmIfUnsaved,
  useMCPProxyEndpoints,
  useThunderInstanceForEnv,
  useUnsavedChangesGuard,
  getCapabilityId,
  isToolBlockedByAcl,
} from "@agent-management-platform/shared-component";
import {
  Alert,
  Box,
  Button,
  Card,
  CardContent,
  Chip,
  CircularProgress,
  Divider,
  Form,
  FormControl,
  IconButton,
  ListingTable,
  MenuItem,
  Select,
  Skeleton,
  Stack,
  Tooltip,
  Typography,
} from "@wso2/oxygen-ui";
import {
  AlertTriangle,
  BookOpen,
  Copy,
  ExternalLink,
  RotateCcwKey,
  Wrench,
} from "@wso2/oxygen-ui-icons-react";
import {
  useGetAgent,
  useGetAgentMCPConfig,
  useListEnvironments,
  useListMCPProxies,
  useListMCPProxyScopes,
  useListMCPProxyIssuers,
  useUpdateAgentMCPConfig,
} from "@agent-management-platform/api-client";
import {
  absoluteRouteMap,
  type EnvironmentVariableConfig,
  type MCPProxyIssuerClaim,
  type EnvProviderConfigMappings,
} from "@agent-management-platform/types";
import {
  generatePath,
  useLocation,
  useNavigate,
  useParams,
} from "react-router-dom";
import { EnvironmentVariablesGuideDrawer } from "./Configure/subComponents/EnvironmentVariablesGuideDrawer";
import { MCPServerDisplay } from "./Configure/subComponents/MCPServerDisplay";
import { MCPProxyAPIKeysSection } from "./Configure/subComponents/MCPProxyAPIKeysSection";
import { useResourceAccess } from "@agent-management-platform/feature-management";
import { CONFIGURE_TAB_PARAM } from "./configureTabs";
import { subscriptionKeyCurlLine, subscriptionKeyHeaderOf } from "./subscriptionKey";

type AuthInfoEntry = {
  type: string;
  in: string;
  name: string;
  value?: string;
};

// Mirrors how buildMCPPythonSnippet resolves the (possibly renamed) URL var,
// so both guides stay consistent if that name changes.
function buildAgentIDPythonSnippet(urlEnvVar: string): string {
  return [
    "import os",
    "from typing import Any",
    "import requests",
    "from langchain_mcp_adapters.client import MultiServerMCPClient",
    "",
    "# 1. This tool's URL is also the OAuth 2.0 target resource (RFC 8707) —",
    "# it must be known before minting the token, not just before calling the tool.",
    `mcp_server_url = os.environ.get("${urlEnvVar}", "").strip()`,
    "",
    "# 2. Request a token using the injected AgentID credentials, scoped to",
    "# this specific tool via the resource parameter.",
    'client_id = os.environ["AMP_AGENTID_CLIENT_ID"]',
    'client_secret = os.environ["AMP_AGENTID_CLIENT_SECRET"]',
    'token_endpoint = os.environ["AMP_AGENTID_TOKEN_ENDPOINT"]',
    'scopes = os.environ["AMP_AGENTID_SCOPES"]',
    "",
    "token_response = requests.post(",
    "    token_endpoint,",
    "    auth=(client_id, client_secret),",
    "    data={",
    '        "grant_type": "client_credentials",',
    '        "scope": scopes,',
    '        "resource": mcp_server_url,',
    "    },",
    "    timeout=30,",
    ")",
    "token_response.raise_for_status()",
    'access_token = token_response.json()["access_token"]',
    "",
    "# 3. Call this tool's URL with the token as a normal Bearer header.",
    "server_configs: dict[str, dict[str, Any]] = {",
    '    "mcp_server": {',
    '        "url": mcp_server_url,',
    '        "transport": "streamable_http",',
    '        "headers": {',
    '            "Authorization": f"Bearer {access_token}",',
    "        },",
    "    }",
    "} if mcp_server_url else {}",
    "",
    "mcp_client = MultiServerMCPClient(server_configs)",
    "tools = await mcp_client.get_tools()",
  ].join("\n");
}

type ToolRow = { id: string; blocked: boolean; claims: MCPProxyIssuerClaim[] };

/**
 * Compact loading/error fallback shared by ConnectIdentityCredentials and
 * ConnectIdentityEndpoints below — lighter-weight than the Agent ID page's
 * (@agent-management-platform/env-thunders) ListingTable.EmptyState-based
 * QueryStateFallback, since these render as stacked sections inside an
 * already content-dense drawer rather than each owning their own dedicated
 * panel.
 */
const ConnectQueryFallback: React.FC<{
  isLoading: boolean;
  error: unknown;
}> = ({ isLoading, error }) => {
  if (isLoading) {
    return <Skeleton variant="rounded" height={96} />;
  }
  return (
    <Alert severity="error" icon={<AlertTriangle size={18} />}>
      {getErrorMessage(error)}
    </Alert>
  );
};

/**
 * Client ID (always visible once provisioned) + one-time secret reveal, for
 * the "Connect to MCP Server" drawer's OAuth (AgentID) branch — an external
 * agent needs the actual credential values here, not an env-var name/
 * description pair, since nothing is injected into its runtime for it.
 */
const ConnectIdentityCredentials: React.FC<{
  orgId: string;
  projectId: string;
  agentId: string;
  envId: string;
}> = ({ orgId, projectId, agentId, envId }) => {
  const {
    binding, provisioned, isLoading, isError, error, revealed, isRegenerating, regenerate,
  } = useAgentIdentityCredentials({ orgId, projectId, agentId, envId });
  // The regenerate route is authorized by amp:agent:update, not an agent-identity scope.
  const { canWrite } = useResourceAccess("agent");

  if (isLoading || isError) {
    return <ConnectQueryFallback isLoading={isLoading} error={error} />;
  }

  if (binding?.status === "failed") {
    return (
      <Typography variant="body2" color="text.secondary">
        Provisioning failed — check the identity settings for details.
      </Typography>
    );
  }

  if (!binding?.clientId && !revealed) {
    return (
      <Typography variant="body2" color="text.secondary">
        Provisioning in progress…
      </Typography>
    );
  }

  return (
    <Stack spacing={1.5}>
      <TextInput
        label="Client ID"
        value={revealed?.clientId ?? binding?.clientId ?? ""}
        copyable
        fullWidth
        size="small"
        slotProps={{ input: { readOnly: true } }}
        sx={monospaceInputSx}
      />
      <TextInput
        label="Client Secret"
        value={revealed?.clientSecret ?? "••••••••"}
        type={revealed ? "password" : "text"}
        showPasswordToggle={Boolean(revealed)}
        copyable={Boolean(revealed)}
        fullWidth
        size="small"
        slotProps={{ input: { readOnly: true } }}
        sx={monospaceInputSx}
      />
      <Stack direction="row" alignItems="center" justifyContent="space-between" gap={1}>
        <Typography variant="body2" color="text.secondary">
          {revealed
            ? "This secret will not be shown again — copy it now."
            : "The client secret is only shown once, right after regenerating."}
        </Typography>
        {canWrite && provisioned && (
          <Button
            variant="text"
            size="small"
            onClick={() => void regenerate()}
            disabled={isRegenerating}
            startIcon={
              isRegenerating ? <CircularProgress size={16} /> : <RotateCcwKey size={16} />
            }
            sx={{ flexShrink: 0 }}
          >
            {isRegenerating ? "Regenerating..." : "Regenerate secret"}
          </Button>
        )}
      </Stack>
    </Stack>
  );
};

/**
 * Issuer/token/JWKS endpoints for the environment's identity provider —
 * alongside ConnectIdentityCredentials, this is everything an external agent
 * needs to request and use a token, without visiting a separate page.
 */
const ConnectIdentityEndpoints: React.FC<{ orgId: string; envId: string }> = ({
  orgId, envId,
}) => {
  const { thunderInstance, isLoading, isError, error } = useThunderInstanceForEnv({
    orgId, envId,
  });

  if (isLoading || isError) {
    return <ConnectQueryFallback isLoading={isLoading} error={error} />;
  }

  if (!thunderInstance) {
    return (
      <Typography variant="body2" color="text.secondary">
        No identity provider found for this environment.
      </Typography>
    );
  }

  return (
    <Stack spacing={1.5}>
      <TextInput
        label="Issuer URL"
        value={thunderInstance.issuerUrl}
        copyable
        fullWidth
        size="small"
        slotProps={{ input: { readOnly: true } }}
      />
      <TextInput
        label="Token Endpoint"
        value={thunderInstance.tokenUrl}
        copyable
        fullWidth
        size="small"
        slotProps={{ input: { readOnly: true } }}
      />
      <TextInput
        label="JWKS Endpoint"
        value={thunderInstance.jwksUrl}
        copyable
        fullWidth
        size="small"
        slotProps={{ input: { readOnly: true } }}
      />
    </Stack>
  );
};

export const ViewMCPServerComponent = () => {
  const { orgId, projectId, agentId, proxyId } = useParams<{
    orgId: string;
    projectId: string;
    agentId: string;
    proxyId: string;
  }>();
  const decodedConfigId = useMemo(() => decodeRouteParam(proxyId), [proxyId]);
  const environmentSelectId = useId();
  const environmentSelectLabelId = useId();
  const navigate = useNavigate();
  const { canWrite } = useResourceAccess("agent");
  const location = useLocation();

  const authInfoByEnv = (
    location.state as {
      authInfoByEnv?: Record<string, AuthInfoEntry>;
      openEnvPanel?: boolean;
    } | null
  )?.authInfoByEnv;

  const [panelOpen, setPanelOpen] = useState(() =>
    Boolean(
      (location.state as { openEnvPanel?: boolean } | null)?.openEnvPanel ||
        authInfoByEnv,
    ),
  );
  // Selected environment drives only the external connect / API-key panels; the
  // deployment-status list itself is not a per-env editor.
  const [selectedEnvName, setSelectedEnvName] = useState("");
  const [envVarNames, setEnvVarNames] = useState<Record<string, string>>({});
  const [scopesCopied, setScopesCopied] = useState(false);

  const {
    data: config,
    isLoading,
    isError,
    error,
  } = useGetAgentMCPConfig({
    orgName: orgId,
    projName: projectId,
    agentName: agentId,
    configId: decodedConfigId,
  });

  const {
    data: agent,
    isLoading: isLoadingAgent,
    isError: isAgentError,
  } = useGetAgent({
    orgName: orgId,
    projName: projectId,
    agentName: agentId,
  });
  const isExternal = agent?.provisioning?.type === "external";
  const externalIdentity = agent?.identity?.source === "trusted_idp" ? agent.identity : undefined;

  const { data: environments = [], isError: isEnvironmentsError } = useListEnvironments({
    orgName: orgId,
  });
  const getEnvDisplayName = (name: string) =>
    environments.find((env) => env.name === name)?.displayName ?? name;
  const { environments: orgEnvs } = useOrgEnvironmentsState(orgId);
  const { data: proxiesData } = useListMCPProxies(
    { orgName: orgId },
    { limit: 50, offset: 0, project: projectId },
  );
  const servers = useMemo(() => proxiesData?.list ?? [], [proxiesData]);
  const updateConfig = useUpdateAgentMCPConfig();

  const backHref =
    orgId && projectId && agentId
      ? `${generatePath(
          absoluteRouteMap.children.org.children.projects.children.agents
            .children.configure.path,
          { orgId, projectId, agentId },
        )}?${CONFIGURE_TAB_PARAM}=tools`
      : "#";

  // Show every environment of the organization, plus any mapped envs that no
  // longer exist, so each carries a deployment status.
  const envNames = useMemo(() => {
    const configured = Object.keys(config?.envMappings ?? {});
    const ordered = orgEnvs.map((env) => env.name);
    const extras = configured.filter((name) => !ordered.includes(name));
    const union = [...ordered, ...extras];
    return union.length > 0 ? union : configured;
  }, [config, orgEnvs]);

  // The tool config references a single, environment-agnostic MCP proxy. Derive it
  // from any environment that has a mapping.
  const configProxyName = useMemo(() => {
    for (const mapping of Object.values(config?.envMappings ?? {})) {
      const name = getMCPProxyName(mapping.configuration);
      if (name) return name;
    }
    return undefined;
  }, [config]);
  const configProxy = useMemo(
    () => servers.find((s) => s.id === configProxyName),
    [servers, configProxyName],
  );
  // A project proxy is owned by its project and is not shown on the organization's MCP proxy
  // page, so only an org proxy links there.
  const configProxyHref =
    orgId && configProxyName && configProxy && !configProxy.projectName
      ? generatePath(
          absoluteRouteMap.children.org.children.mcpProxies.children.view.path,
          { orgId, proxyId: configProxyName },
        )
      : undefined;

  // Default the selected environment (external connect / API-key panels) to the
  // first environment once names resolve, and keep it valid.
  useEffect(() => {
    if (envNames.length === 0) return;
    if (!envNames.includes(selectedEnvName)) {
      setSelectedEnvName(envNames[0]);
    }
  }, [envNames, selectedEnvName]);

  const providerConfig = config?.envMappings?.[selectedEnvName]?.configuration;

  // An org proxy's endpoints, or a project proxy's environments (read from its
  // project route) in the same shape.
  const {
    proxy: sourceProxyDetails,
    isLoading: isLoadingProxyDetails,
    isError: isProxyDetailsError,
  } = useMCPProxyEndpoints({
    orgName: orgId,
    proxyId: configProxyName ?? "",
  });
  const selectedEnvUuid = environments.find(
    (env) => env.name === selectedEnvName,
  )?.id;
  // The endpoint serving the selected environment: a project proxy's binding there, or the
  // org proxy's placed endpoint (see resolveMCPEndpointForEnvironment).
  const sourceProxyEndpoint = resolveMCPEndpointForEnvironment(
    sourceProxyDetails,
    selectedEnvUuid,
  );
  const apiKeyHeaderName = getMCPAPIKeyHeaderName(sourceProxyEndpoint?.security);
  // With subscription-validation attached, every call also carries the subscriber's key from the
  // developer portal, whatever the endpoint's own security.
  const subscriptionHeader = subscriptionKeyHeaderOf(sourceProxyEndpoint);
  const subscriptionNote = subscriptionHeader ? (
    <Alert severity="info">
      <Typography variant="body2">
        This MCP server takes subscriptions. Subscribe to it on one of its plans in the developer
        portal, then send the subscription key you get in the{" "}
        <code>{subscriptionHeader}</code> header on every call. Without it, calls get 403.
      </Typography>
    </Alert>
  ) : null;
  const subscriptionHeaderField = subscriptionHeader ? (
    <TextInput
      label="Subscription Key Header"
      value={subscriptionHeader}
      copyable
      copyTooltipText="Copy Subscription Key Header"
      slotProps={{ input: { readOnly: true } }}
      size="small"
    />
  ) : null;
  // Same rule the MCP Servers Security tab renders and the creation flow derives
  // its variables from, so all three surfaces agree on API key vs OAuth vs None.
  const authenticationType = resolveAuthenticationType(sourceProxyEndpoint);
  const usesIdentitySecurity = authenticationType === "identity";
  // The agent's client credentials and the identity provider come from Agent
  // Identity; without that module there is nothing to fetch or show. Undefined
  // while the module is still being detected: neither is shown until it is known.
  const identityStatus = useIsUIModuleInstalled("agent-identity");
  const identityInstalled = identityStatus === true;
  const identityOff = identityStatus === false;
  const usesAPIKeySecurity = authenticationType === "apiKey";
  // A failed or in-flight proxy fetch leaves sourceProxyEndpoint undefined,
  // which resolveAuthenticationType reads as "None" — indistinguishable from a
  // genuinely unsecured endpoint. Treating that as real would hide whichever
  // fields/rows the endpoint's actual security needs and show misleading
  // copy, the same #1597 failure mode with the polarity reversed. Callers must
  // gate on this rather than trusting authenticationType directly while true.
  const isMCPSecurityUnresolved = isLoadingProxyDetails || isProxyDetailsError;

  // Scopes are a proxy-level catalog (action -> tools it authorizes), not
  // per-endpoint, so this fetch doesn't depend on the selected environment.
  const {
    data: scopesData,
    isLoading: isLoadingScopes,
    isError: isScopesError,
  } = useListMCPProxyScopes(
    { orgName: orgId ?? "", proxyId: configProxyName ?? "" },
    {
      enabled:
        !!orgId &&
        !!configProxyName &&
        usesIdentitySecurity &&
        !externalIdentity &&
        !isLoadingAgent &&
        !isAgentError,
    },
  );
  const issuerQuery = useListMCPProxyIssuers(
    { orgName: orgId, proxyId: configProxyName },
    { enabled: usesIdentitySecurity && !!externalIdentity && !!configProxyName },
  );
  const externalIssuer = issuerQuery.data?.list.find(
    (entry) => entry.spec.issuer === externalIdentity?.issuer,
  );
  const connectionDetails = externalIdentity ? (
    <MCPIdentityConnectionDetails
      issuer={externalIdentity.issuer}
      entry={externalIssuer}
      environment={selectedEnvName}
      loading={issuerQuery.isLoading}
      error={!!issuerQuery.error}
      onRetry={() => void issuerQuery.refetch()}
    />
  ) : null;
  // Both feed toolRows below — while either is still in flight, it would
  // compute against stale/empty data and the Tools section would flash "No
  // tools available" before the real list shows up.
  const isLoadingTools =
    isLoadingAgent ||
    isLoadingProxyDetails ||
    (usesIdentitySecurity && (externalIdentity ? issuerQuery.isLoading : isLoadingScopes));
  // A failure here would otherwise look identical to "this environment
  // genuinely has no tools" — surfaced separately in the Tools section below.
  const isToolsError =
    isAgentError ||
    isEnvironmentsError ||
    isProxyDetailsError ||
    (usesIdentitySecurity && (externalIdentity ? !!issuerQuery.error : isScopesError));

  // Tools belong to the endpoint bound to the selected environment.
  const toolRows = useMemo<ToolRow[]>(() => {
    const scopesByTool: Record<string, string[]> = {};
    for (const scope of scopesData?.scopes ?? []) {
      for (const toolId of scope.tools) {
        (scopesByTool[toolId] ??= []).push(scope.scope);
      }
    }

    return (sourceProxyEndpoint?.capabilities?.tools ?? [])
      .map((raw) => {
        const id = getCapabilityId("tool", raw);
        if (!id) return null;
        return {
          id,
          blocked: isToolBlockedByAcl(sourceProxyEndpoint, id),
          claims: externalIdentity
            ? (externalIssuer?.spec.tools?.find((tool) => tool.name === id)?.claims ?? [])
            : (scopesByTool[id] ?? []).map((scope) => ({ claim: "scope", values: [scope] })),
        };
      })
      .filter((row): row is ToolRow => row !== null);
  }, [sourceProxyEndpoint, scopesData, externalIdentity, externalIssuer]);

  // The proxy's full scope catalog, deduped — shown in the "Connect to MCP
  // Server" drawer's OAuth branch so an external agent knows what to
  // request, independent of which tool(s) it plans to call.
  const uniqueScopes = useMemo(
    () => [...new Set(scopesData?.scopes.map((scope) => scope.scope) ?? [])],
    [scopesData],
  );

  const envVarRows = useMemo<EnvironmentVariableConfig[]>(
    () => config?.environmentVariables ?? [],
    [config],
  );

  // A config may still carry an apikey row from before the proxy's security was
  // switched away from API key; hide it rather than show a stale, irrelevant
  // field. Only an API-key endpoint has one — OAuth mints credentials
  // server-side and an unsecured endpoint needs none (issue #1597).
  const visibleEnvVarRows = useMemo(
    () =>
      usesAPIKeySecurity
        ? envVarRows
        : envVarRows.filter((envVar) => !isAPIKeyEnvVarKey(envVar.key)),
    [envVarRows, usesAPIKeySecurity],
  );

  useEffect(() => {
    const nextNames: Record<string, string> = {};
    for (const envVar of envVarRows) {
      nextNames[envVar.key] = envVar.name;
    }
    setEnvVarNames(nextNames);
  }, [envVarRows]);

  const hasEmptyEnvVarName = visibleEnvVarRows.some(
    (envVar) => (envVarNames[envVar.key] ?? envVar.name).trim() === "",
  );
  const isDirty = visibleEnvVarRows.some(
    (envVar) => (envVarNames[envVar.key] ?? envVar.name) !== envVar.name,
  );

  useUnsavedChangesGuard(panelOpen && isDirty);
  const confirmIfUnsaved = useConfirmIfUnsaved();

  const handleSave = () => {
    if (
      !orgId ||
      !projectId ||
      !agentId ||
      !decodedConfigId ||
      hasEmptyEnvVarName ||
      isMCPSecurityUnresolved
    ) {
      return;
    }
    // Only the shared env var NAMES are editable here. Deployment is handled at the
    // org-level MCP proxy + gateways, so no server mappings are sent.
    updateConfig.mutate(
      {
        params: {
          orgName: orgId,
          projName: projectId,
          agentName: agentId,
          configId: decodedConfigId,
        },
        body: {
          environmentVariables: envVarRows.map((envVar) => ({
            key: envVar.key,
            name: (envVarNames[envVar.key] ?? envVar.name).trim(),
          })),
        },
      },
      {
        onSuccess: () => setPanelOpen(false),
      },
    );
  };

  const resetEnvVarNames = () => {
    const nextNames: Record<string, string> = {};
    for (const envVar of envVarRows) {
      nextNames[envVar.key] = envVar.name;
    }
    setEnvVarNames(nextNames);
  };

  const envVarReferenceRows = useMemo(
    () =>
      visibleEnvVarRows.map((envVar) => ({
        key: envVar.key,
        name: envVarNames[envVar.key] ?? envVar.name,
        description: describeMCPEnvVar(envVar.key),
      })),
    [visibleEnvVarRows, envVarNames],
  );

  const pythonSnippet = useMemo(
    () => buildMCPPythonSnippet(envVarReferenceRows),
    [envVarReferenceRows],
  );

  const agentIDPythonSnippet = useMemo(() => {
    const urlEnvVar =
      envVarReferenceRows.find((row) => /url/i.test(row.key))?.name ??
      "MCP_SERVER_URL";
    return buildAgentIDPythonSnippet(urlEnvVar);
  }, [envVarReferenceRows]);

  if (isLoading) {
    return (
      <PageLayout
        title="Tool Configuration"
        backHref={backHref}
        disableIcon
        backLabel="Back to configure"
      >
        <Stack spacing={2}>
          <Skeleton variant="rounded" height={56} />
          <Skeleton variant="rounded" height={180} />
          <Skeleton variant="rounded" height={240} />
        </Stack>
      </PageLayout>
    );
  }

  if (isError || !config) {
    return (
      <PageLayout
        title="Tool Configuration"
        backHref={backHref}
        disableIcon
        backLabel="Back to configure"
      >
        <Alert severity="error" icon={<AlertTriangle size={18} />}>
          {error instanceof Error
            ? error.message
            : "Configuration not found or failed to load."}
        </Alert>
      </PageLayout>
    );
  }

  const pageTitle =
    config.name || configProxy?.name || configProxyName || "Tool Configuration";
  const showPanel =
    !isLoadingAgent &&
    !isAgentError &&
    ((isExternal && !!providerConfig) ||
      (!isExternal && (envVarRows.length > 0 || usesIdentitySecurity)));

  const envVarsPanel =
    showPanel &&
    (isExternal && providerConfig ? (
      <DrawerWrapper
        open={panelOpen}
        onClose={() => setPanelOpen(false)}
        minWidth={640}
        maxWidth={640}
      >
        <DrawerHeader
          icon={<BookOpen size={24} />}
          title="Connect to MCP Server"
          onClose={() => setPanelOpen(false)}
        />
        <DrawerContent>
          {isMCPSecurityUnresolved ? (
            isLoadingProxyDetails ? (
              <Skeleton variant="rounded" height={160} />
            ) : (
              <Alert severity="error" icon={<AlertTriangle size={18} />}>
                <Typography variant="body2">
                  Couldn&apos;t load this MCP server&apos;s security settings, so
                  the connection details shown here may not match how this tool
                  is actually secured. Reload the page or try again once the
                  server is reachable.
                </Typography>
              </Alert>
            )
          ) : usesIdentitySecurity && (isLoadingAgent || isAgentError) ? (
            isAgentError ? (
              <Alert severity="error">Could not load the agent’s identity.</Alert>
            ) : (
              <Skeleton variant="rounded" height={160} />
            )
          ) : usesIdentitySecurity && externalIdentity ? (
            <Stack spacing={3}>
              <Form.Section>
                <Form.Subheader>Connection</Form.Subheader>
                <Typography variant="body2" color="text.secondary">MCP URL</Typography>
                <CommandBlock display={providerConfig.url ?? ""} language="text" copyLabel="MCP URL" analyticsId="mcp-external-url" />
                {subscriptionHeaderField}
              </Form.Section>
              <Form.Section>
                <Form.Subheader>OAuth · External identity provider</Form.Subheader>
                {connectionDetails}
                <Typography variant="body2" color="text.secondary">
                  Get a token from your identity provider, then send it as a Bearer token.
                </Typography>
              </Form.Section>
              {subscriptionNote}
            </Stack>
          ) : usesIdentitySecurity ? (
            <Stack spacing={3}>
              <Alert severity="info">
                <Typography variant="body2">
                  This MCP uses OAuth. Use the client
                  credentials and identity provider endpoints below to
                  request a token, passing the MCP URL as the{" "}
                  <code>resource</code> parameter, then call the MCP URL with
                  the token as a Bearer header.
                </Typography>
              </Alert>
              {subscriptionNote}

              {(Boolean(providerConfig.url) || subscriptionHeaderField) && (
                <Form.Section>
                  <Form.Subheader>Connection</Form.Subheader>
                  {Boolean(providerConfig.url) && (
                    <TextInput
                      label="MCP URL"
                      value={providerConfig.url ?? ""}
                      copyable
                      copyTooltipText="Copy MCP URL"
                      slotProps={{ input: { readOnly: true } }}
                      size="small"
                    />
                  )}
                  {subscriptionHeaderField}
                </Form.Section>
              )}

              {identityInstalled ? (
                <>
                  <Form.Section>
                    <Form.Subheader>Client Credentials</Form.Subheader>
                    <ConnectIdentityCredentials
                      key={selectedEnvName}
                      orgId={orgId ?? ""}
                      projectId={projectId ?? ""}
                      agentId={agentId ?? ""}
                      envId={selectedEnvName}
                    />
                  </Form.Section>

                  <Form.Section>
                    <Form.Subheader>Identity Provider Endpoints</Form.Subheader>
                    <ConnectIdentityEndpoints orgId={orgId ?? ""} envId={selectedEnvName} />
                  </Form.Section>
                </>
              ) : identityOff ? (
                <Alert severity="warning">
                  <Typography variant="body2">
                    The Agent Identity module is off, so this console can&apos;t show the
                    client credentials or identity provider endpoints for this tool.
                  </Typography>
                </Alert>
              ) : null}

              {uniqueScopes.length > 0 && (
                <Form.Section>
                  <Stack direction="row" alignItems="center" justifyContent="space-between">
                    <Form.Subheader>Available Scopes</Form.Subheader>
                    <Tooltip title={scopesCopied ? "Copied!" : "Copy scopes"}>
                      <IconButton
                        size="small"
                        onClick={() =>
                          void copyToClipboard(uniqueScopes.join(" ")).then((succeeded) => {
                            if (!succeeded) return;
                            setScopesCopied(true);
                            setTimeout(() => setScopesCopied(false), 2000);
                          })
                        }
                        aria-label="Copy scopes"
                      >
                        <Copy size={14} />
                      </IconButton>
                    </Tooltip>
                  </Stack>
                  <Typography variant="body2" color="text.secondary">
                    Request a token that includes the scopes required by the
                    tools you plan to call.
                  </Typography>
                  <Stack direction="row" spacing={0.5} flexWrap="wrap">
                    {uniqueScopes.map((scope) => (
                      <Chip key={scope} size="small" variant="outlined" label={scope} />
                    ))}
                  </Stack>
                </Form.Section>
              )}
            </Stack>
          ) : usesAPIKeySecurity ? (() => {
            const authEntry =
              authInfoByEnv?.[selectedEnvName] ?? providerConfig.authInfo;
            const headerName = apiKeyHeaderName || authEntry?.name || "api-key";
            const headerValue = authEntry?.value || "<api-key>";
            const curlCode = [
              `curl -N ${providerConfig.url || "<endpoint-url>"}`,
              `  --header "${headerName}: ${headerValue}"`,
              ...(subscriptionHeader ? [subscriptionKeyCurlLine(subscriptionHeader)] : []),
            ].join(" \\\n");
            return (
              <Stack spacing={3}>
                {authEntry?.value ? (
                  <>
                    <Alert severity="info">
                      <Typography variant="body2">
                        Configure your external agent with the endpoint and API
                        key below to call this MCP server through the gateway.
                      </Typography>
                    </Alert>
                    <Alert severity="warning">
                      <Typography variant="body2" fontWeight={600}>
                        Make sure to copy your API key now. You will not be able
                        to see it again.
                      </Typography>
                    </Alert>
                  </>
                ) : (
                  <Alert severity="info">
                    <Typography variant="body2">
                      The endpoint is available below. If the MCP server
                      requires an API key, the key was only displayed when this
                      configuration was created.
                    </Typography>
                  </Alert>
                )}
                {subscriptionNote}
                <Form.Section>
                  <Form.Subheader>Connection</Form.Subheader>
                  {Boolean(providerConfig.url) && (
                    <TextInput
                      label="Endpoint URL"
                      value={providerConfig.url ?? ""}
                      copyable
                      copyTooltipText="Copy Endpoint URL"
                      slotProps={{ input: { readOnly: true } }}
                      size="small"
                    />
                  )}
                  <TextInput
                    label="Header Name"
                    value={headerName}
                    copyable
                    copyTooltipText="Copy Header Name"
                    slotProps={{ input: { readOnly: true } }}
                    size="small"
                  />
                  {authEntry?.value && (
                    <TextInput
                      label="API Key"
                      type="password"
                      value={authEntry.value}
                      copyable
                      copyTooltipText="Copy API Key"
                      slotProps={{ input: { readOnly: true } }}
                      size="small"
                    />
                  )}
                  {subscriptionHeaderField}
                </Form.Section>
                <Form.Section>
                  <Form.Subheader>Example cURL</Form.Subheader>
                  <CommandBlock
                    display={curlCode}
                    language="bash"
                    copyLabel="cURL command"
                    analyticsId="mcp-curl"
                  />
                </Form.Section>
              </Stack>
            );
          })() : (
            // Unsecured endpoint: no header, no key, and no "the key was only
            // shown at creation" copy — that phrasing implies a credential that
            // was never minted, since this server takes none (issue #1597).
            <Stack spacing={3}>
              {subscriptionNote ?? (
                <Alert severity="info">
                  <Typography variant="body2">
                    This tool has no security configured. Call the endpoint
                    directly — no header or API key is required.
                  </Typography>
                </Alert>
              )}
              <Form.Section>
                <Form.Subheader>Connection</Form.Subheader>
                {Boolean(providerConfig.url) && (
                  <TextInput
                    label="Endpoint URL"
                    value={providerConfig.url ?? ""}
                    copyable
                    copyTooltipText="Copy Endpoint URL"
                    slotProps={{ input: { readOnly: true } }}
                    size="small"
                  />
                )}
                {subscriptionHeaderField}
              </Form.Section>
              <Form.Section>
                <Form.Subheader>Example cURL</Form.Subheader>
                <CommandBlock
                  copyLabel="cURL command"
                  display={[
                    `curl -N ${providerConfig.url || "<endpoint-url>"}`,
                    ...(subscriptionHeader ? [subscriptionKeyCurlLine(subscriptionHeader)] : []),
                  ].join(" \\\n")}
                  language="bash"
                  analyticsId="mcp-curl"
                />
              </Form.Section>
            </Stack>
          )}
        </DrawerContent>
      </DrawerWrapper>
    ) : (
      <EnvironmentVariablesGuideDrawer
        open={panelOpen}
        // Closing discards the renamed variables (rather than hiding them from
        // the guard while they sit in state), so confirm first when dirty.
        onClose={() =>
          confirmIfUnsaved(() => {
            resetEnvVarNames();
            setPanelOpen(false);
          }, isDirty)
        }
        onCancel={() => {
          resetEnvVarNames();
          setPanelOpen(false);
        }}
        onSave={canWrite ? handleSave : undefined}
        isDirty={isDirty}
        isSaving={updateConfig.isPending}
        hasInvalidNames={hasEmptyEnvVarName || isMCPSecurityUnresolved}
        error={updateConfig.isError ? updateConfig.error : undefined}
        description={
          "These variable names are injected into the agent at runtime with environment-specific values. Rename them here if your code already uses different names, then save."
        }
        rows={envVarReferenceRows}
        onNameChange={canWrite ? (key, value) =>
          setEnvVarNames((prev) => ({
            ...prev,
            [key]: value,
          })) : undefined}
      >
        <Divider sx={{ my: 2 }} />
        {isMCPSecurityUnresolved ? (
          isLoadingProxyDetails ? (
            <Skeleton variant="rounded" height={160} />
          ) : (
            <Alert severity="error" icon={<AlertTriangle size={18} />}>
              <Typography variant="body2">
                Couldn&apos;t load this MCP server&apos;s security settings, so
                the fields and integration guide shown here may not match how
                this tool is actually secured. Reload the page or try again
                once the server is reachable before saving.
              </Typography>
            </Alert>
          )
        ) : usesIdentitySecurity ? (
          <Stack spacing={3}>
            <Alert severity="info">
              <Typography variant="body2">
                This tool uses OAuth (AgentID) security. These values are
                injected into your agent&apos;s pod at runtime, use them in
                your code to request a token. Scopes are configured on this
                MCP Server&apos;s own security settings.
              </Typography>
            </Alert>
            <Form.Section>
              <EnvironmentVariablesReference
                variant="plain"
                title="AgentID Variables"
                description="These names are fixed, only their values change per environment, and they're injected automatically at runtime alongside the URL above."
                rows={AGENTID_ENV_VAR_ROWS}
              />
            </Form.Section>
            <Form.Section>
              <Form.Subheader>Integration Guide</Form.Subheader>
              <Typography variant="body2" color="text.secondary">
                Copy this pattern into your agent code to request a token
                and call the tool with it.
              </Typography>
              <CommandBlock
                language="python"
                copyLabel="Python snippet"
                analyticsId="mcp-identity-python-snippet"
                display={agentIDPythonSnippet}
              />
            </Form.Section>
          </Stack>
        ) : (
          <Form.Section>
            <Form.Subheader>Integration Guide</Form.Subheader>
            <Typography variant="body2" color="text.secondary">
              {usesAPIKeySecurity
                ? "Copy this pattern into your agent code to load MCP tools through the injected proxy URL and API key."
                : "Copy this pattern into your agent code to load MCP tools through the injected proxy URL. This server requires no API key."}
            </Typography>
            <CommandBlock
              language="python"
              copyLabel="Python snippet"
              analyticsId="mcp-python-snippet"
              display={pythonSnippet}
            />
          </Form.Section>
        )}
      </EnvironmentVariablesGuideDrawer>
    ));

  return (
    <PageLayout
      title={pageTitle}
      backHref={backHref}
      disableIcon
      backLabel="Back to configuration listing"
      actions={
        showPanel ? (
          <Button
            variant="outlined"
            size="small"
            startIcon={<BookOpen size={16} />}
            onClick={() => setPanelOpen(true)}
          >
            {isExternal
              ? "Connect to MCP Server"
              : "Environment Variables & Integration Guide"}
          </Button>
        ) : undefined
      }
    >
      <Stack spacing={3}>
        <Box>
          <Typography variant="subtitle1" sx={{ mb: 1 }}>MCP Server</Typography>
          {configProxy ? (
            <Card variant="outlined">
              <CardContent sx={{ position: "relative" }}>
                {configProxyHref && (
                  <Tooltip title="View MCP Server" placement="top" arrow>
                    <IconButton
                      size="small"
                      color="primary"
                      onClick={() => navigate(configProxyHref)}
                      aria-label={`View MCP Server ${configProxy.name ?? configProxyName} in the organization`}
                      sx={{ position: "absolute", top: 8, right: 8 }}
                    >
                      <ExternalLink size={16} />
                    </IconButton>
                  </Tooltip>
                )}
                <MCPServerDisplay
                  server={configProxy}
                  isSelected={false}
                  hideCheckbox
                />
              </CardContent>
            </Card>
          ) : (
            <Typography variant="body2" color="text.secondary">
              {configProxyName ?? "No MCP server referenced."}
            </Typography>
          )}
        </Box>

        {envNames.length > 1 && (
          <Stack direction="row" spacing={2} alignItems="center" justifyContent="flex-end">
            <Typography
              id={environmentSelectLabelId}
              variant="body2"
              color="text.secondary"
            >
              Environment
            </Typography>
            <FormControl size="small" sx={{ minWidth: 260 }}>
              <Select
                id={environmentSelectId}
                labelId={environmentSelectLabelId}
                value={selectedEnvName}
                onChange={(event) =>
                  setSelectedEnvName(event.target.value as string)
                }
              >
                {envNames.map((name) => (
                  <MenuItem key={name} value={name}>
                    {getEnvDisplayName(name)}
                  </MenuItem>
                ))}
              </Select>
            </FormControl>
          </Stack>
        )}

        <Box>
          <Typography variant="subtitle1" sx={{ mb: 1 }}>Tools</Typography>
          {usesIdentitySecurity && (
            <Typography variant="body2" color="text.secondary" sx={{ mb: 1 }}>
              {externalIdentity
                ? "All claim keys must match; values for the same key are alternatives."
                : "All listed claim values are required."}
            </Typography>
          )}
          {isLoadingTools ? (
            <Skeleton variant="rounded" height={160} />
          ) : isToolsError ? (
            <ListingTable.Container>
              <ListingTable.EmptyState
                illustration={<AlertTriangle size={56} />}
                title="Failed to load tools"
                description="Something went wrong while loading this environment's tools. Please try again."
              />
            </ListingTable.Container>
          ) : toolRows.length === 0 ? (
            <ListingTable.Container>
              <ListingTable.EmptyState
                illustration={<Wrench size={56} />}
                title="No tools available"
                description="This environment's endpoint hasn't reported any tools yet."
              />
            </ListingTable.Container>
          ) : (
            <ListingTable.Container>
              <ListingTable variant="table">
                <ListingTable.Head>
                  <ListingTable.Row>
                    <ListingTable.Cell>Tool</ListingTable.Cell>
                    <ListingTable.Cell width="140px">Tool status</ListingTable.Cell>
                    {usesIdentitySecurity && <ListingTable.Cell>Required claims</ListingTable.Cell>}
                  </ListingTable.Row>
                </ListingTable.Head>
                <ListingTable.Body>
                  {toolRows.map((tool) => (
                    <ListingTable.Row key={tool.id} variant="table">
                      <ListingTable.Cell>
                        <Typography variant="body2" sx={{ fontFamily: "monospace" }}>
                          {tool.id}
                        </Typography>
                      </ListingTable.Cell>
                      <ListingTable.Cell>
                        <Chip
                          size="small"
                          variant="outlined"
                          label={tool.blocked ? "Blocked" : "Enabled"}
                          color={tool.blocked ? "error" : "success"}
                        />
                      </ListingTable.Cell>
                      {usesIdentitySecurity && (
                        <ListingTable.Cell>
                          <Stack direction="row" spacing={0.5} useFlexGap sx={{ flexWrap: "wrap" }}>
                            {externalIdentity && !externalIssuer ? (
                              <Typography variant="body2">Issuer not accepted</Typography>
                            ) : tool.claims.length ? (
                              tool.claims.map((claim) => (
                                <Chip
                                  key={JSON.stringify([claim.claim, claim.values])}
                                  size="small"
                                  variant="outlined"
                                  label={`${claim.claim}: ${claim.values.join(" or ")}`}
                                  sx={{
                                    maxWidth: "100%",
                                    height: "auto",
                                    "& .MuiChip-label": {
                                      whiteSpace: "normal",
                                      overflowWrap: "anywhere",
                                    },
                                  }}
                                />
                              ))
                            ) : (
                              <Typography variant="body2" color="text.secondary">
                                Valid token
                              </Typography>
                            )}
                          </Stack>
                        </ListingTable.Cell>
                      )}
                    </ListingTable.Row>
                  ))}
                </ListingTable.Body>
              </ListingTable>
            </ListingTable.Container>
          )}
        </Box>

        {usesIdentitySecurity && externalIdentity && (
          <Box>
            <Typography variant="subtitle1" sx={{ mb: 1 }}>Security</Typography>
            <Card variant="outlined">
              <CardContent>
                <Stack spacing={2}>
                  <Typography variant="subtitle2">OAuth · External identity provider</Typography>
                  {connectionDetails}
                </Stack>
              </CardContent>
            </Card>
          </Box>
        )}

        {isExternal && providerConfig && usesAPIKeySecurity && (
          <MCPProxyAPIKeysSection
            orgName={orgId}
            projName={projectId}
            agentName={agentId}
            configId={decodedConfigId}
            envName={selectedEnvName}
          />
        )}
      </Stack>

      {envVarsPanel}
    </PageLayout>
  );
};

function decodeRouteParam(value?: string) {
  if (!value) return "";
  try {
    return decodeURIComponent(value);
  } catch {
    return value;
  }
}

function getMCPProxyName(
  config?: EnvProviderConfigMappings["configuration"],
): string | undefined {
  return (
    config?.proxyName ??
    config?.proxyId ??
    config?.mcpProxyName ??
    config?.mcpProxyId ??
    config?.providerName
  );
}

function getMCPAPIKeyHeaderName(security?: {
  enabled?: boolean;
  apiKey?: { enabled?: boolean; key?: string };
}): string | undefined {
  if (security?.enabled === false || security?.apiKey?.enabled === false) {
    return undefined;
  }
  const headerName = security?.apiKey?.key?.trim();
  return headerName || "X-API-Key";
}

function describeMCPEnvVar(key: string): string {
  if (/url/i.test(key)) return "Base URL of the MCP server endpoint";
  if (isAPIKeyEnvVarKey(key))
    return "API key for authenticating with the MCP server endpoint";
  return key
    .replace(/([A-Z])/g, " $1")
    .replace(/^./, (str) => str.toUpperCase());
}

function isAPIKeyEnvVarKey(key: string): boolean {
  return /api[-_]?key/i.test(key);
}

function buildMCPPythonSnippet(rows: { key: string; name: string }[]): string {
  const urlEnvVar =
    rows.find((row) => /url/i.test(row.key))?.name ?? "MCP_SERVER_URL";
  // The caller already filters the apikey row out of `rows` for anything but an
  // API-key-secured endpoint (visibleEnvVarRows, issue #1597), so its absence
  // here is the real signal — not something to paper over with a hardcoded
  // fallback name. An unsecured endpoint has no key to read at all.
  const apiKeyEnvVar = rows.find((row) => /api[-_]?key/i.test(row.key))?.name;

  if (!apiKeyEnvVar) {
    return [
      "import os",
      "from typing import Any",
      "from langchain_mcp_adapters.client import MultiServerMCPClient",
      "",
      `raw_urls = os.environ.get("${urlEnvVar}", "")`,
      'mcp_server_urls = [url.strip() for url in raw_urls.split(",") if url.strip()]',
      "",
      "server_configs: dict[str, dict[str, Any]] = {",
      '    f"mcp_server_{i}": {',
      '        "url": url,',
      '        "transport": "streamable_http",',
      "    }",
      "    for i, url in enumerate(mcp_server_urls)",
      "} if mcp_server_urls else {}",
      "",
      "mcp_client = MultiServerMCPClient(server_configs)",
      "tools = await mcp_client.get_tools()",
    ].join("\n");
  }

  return [
    "import os",
    "from typing import Any",
    "from langchain_mcp_adapters.client import MultiServerMCPClient",
    "",
    `raw_urls = os.environ.get("${urlEnvVar}", "")`,
    'mcp_server_urls = [url.strip() for url in raw_urls.split(",") if url.strip()]',
    `mcp_api_key = os.environ.get("${apiKeyEnvVar}", "").strip()`,
    "",
    "server_configs: dict[str, dict[str, Any]] = {",
    '    f"mcp_server_{i}": {',
    '        "url": url,',
    '        "transport": "streamable_http",',
    '        "headers": {',
    '            "API-Key": mcp_api_key,',
    '            "Authorization": "",',
    "        },",
    "    }",
    "    for i, url in enumerate(mcp_server_urls)",
    "} if mcp_server_urls and mcp_api_key else {}",
    "",
    "mcp_client = MultiServerMCPClient(server_configs)",
    "tools = await mcp_client.get_tools()",
  ].join("\n");
}

export default ViewMCPServerComponent;
