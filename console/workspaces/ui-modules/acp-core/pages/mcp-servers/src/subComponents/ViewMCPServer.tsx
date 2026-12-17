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
import { generatePath, Link, useLocation, useNavigate, useParams } from "react-router-dom";
import {
  useDeleteMCPServer,
  useRuntimeConfig,
  useFetchMCPServerInfo,
  useGetMCPServer,
  useListAllMCPProxies,
  useUpdateMCPServer,
} from "@agent-management-platform/api-client";
import {
  absoluteRouteMap,
  INPUT_LIMITS,
  type MCPServer,
  type MCPServerInfoFetchResponse,
  type UpstreamAuth,
} from "@agent-management-platform/types";
import {
  EntityAvatar,
  OverflowTooltip,
  returnToState,
  SecondaryText,
  TextInput,
  useDocumentTitle,
} from "@agent-management-platform/views";
import {
  useFeatureAccess,
  useResourceAccess,
} from "@agent-management-platform/feature-management";
import {
  formatRelativeTime,
  getErrorMessage,
  ManagedBadge,
  managedLockReason,
  useConfirmationDialog,
  useUnsavedChangesGuard,
} from "@agent-management-platform/shared-component";
import {
  Alert,
  Box,
  Button,
  Card,
  Chip,
  CircularProgress,
  Divider,
  Grid,
  IconButton,
  PageContent,
  Skeleton,
  Stack,
  Tab,
  Tabs,
  Tooltip,
  Typography,
} from "@wso2/oxygen-ui";
import {
  ArrowLeft,
  Clock,
  Info,
  Plus,
  RefreshCw,
  SquarePen,
  Trash,
  Waypoints,
} from "@wso2/oxygen-ui-icons-react";
import { CapabilityAccordions } from "./UpstreamServerInfo";
import { UnsavedChangesBar } from "./UnsavedChangesBar";

type TabId = "overview" | "backend";

interface Draft {
  url: string;
  authHeader: string;
  /** Empty keeps the stored credential. */
  authValue: string;
}

const versionOf = (server: MCPServer) => {
  const v = server.serverInfo?.version;
  return typeof v === "string" ? v.trim() : "";
};

const draftOf = (server: MCPServer): Draft => ({
  url: server.upstream.url,
  authHeader: server.upstream.auth?.header ?? "",
  authValue: "",
});

function MetaRow({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <Stack direction="row" spacing={1.5} alignItems="center" flexWrap="wrap" useFlexGap>
      <Typography variant="body2" color="text.secondary">
        {label}:
      </Typography>
      {children}
    </Stack>
  );
}

/** An MCP server: its details, what it offers, and how it is reached. */
export function ViewMCPServer() {
  const { orgId = "", mcpServerId = "" } = useParams<{ orgId: string; mcpServerId: string }>();
  const { data: server, isLoading, error } = useGetMCPServer({ orgName: orgId, mcpServerId });
  const listPath = generatePath(absoluteRouteMap.children.org.children.mcpServers.path, { orgId });
  const [tab, setTab] = useState<TabId>("overview");
  useDocumentTitle(server?.name ?? mcpServerId);

  return (
    <PageContent fullWidth>
      <Box sx={{ mb: 3 }}>
        <Button
          component={Link}
          to={listPath}
          variant="text"
          startIcon={<ArrowLeft size={16} />}
          sx={{ px: 0, minWidth: 0 }}
        >
          Back to MCP servers
        </Button>
      </Box>
      {error ? (
        <Alert severity="error">{getErrorMessage(error)}</Alert>
      ) : isLoading || !server ? (
        <Stack spacing={3}>
          <Skeleton variant="rounded" height={140} />
          <Skeleton variant="rounded" height={320} />
        </Stack>
      ) : (
        <MCPServerDetails
          key={server.id}
          orgId={orgId}
          server={server}
          tab={tab}
          onTabChange={setTab}
        />
      )}
    </PageContent>
  );
}

function MCPServerDetails({
  orgId,
  server,
  tab,
  onTabChange,
}: {
  orgId: string;
  server: MCPServer;
  tab: TabId;
  onTabChange: (tab: TabId) => void;
}) {
  const navigate = useNavigate();
  const location = useLocation();
  const canUpdate = useFeatureAccess("mcp_server_update");
  const canFetch = useFeatureAccess("mcp_server_create");
  const { data: runtimeConfig } = useRuntimeConfig();
  const gatewayOn = Boolean(runtimeConfig?.modules?.includes("ai-gateway"));
  const canCreateProxy = useFeatureAccess("mcp_proxy_write") && gatewayOn;
  const canReadProxy = useFeatureAccess("mcp_proxy_read") && gatewayOn;
  const { data: proxyList, isLoading: proxiesLoading } = useListAllMCPProxies({
    orgName: canReadProxy ? orgId : "",
  });
  const linkedProxies = (proxyList?.list ?? []).filter((p) => p.mcpServer === server.id);
  const { canWrite: canDelete } = useResourceAccess("mcp_server");
  const { addConfirmation } = useConfirmationDialog();
  const update = useUpdateMCPServer();
  const remove = useDeleteMCPServer();
  const fetchInfo = useFetchMCPServerInfo();

  const [draft, setDraft] = useState<Draft>(() => draftOf(server));
  const [info, setInfo] = useState<MCPServerInfoFetchResponse | null>(null);
  const [fetchError, setFetchError] = useState<string | null>(null);

  // A module manages the server: only its description can change here.
  const locked = Boolean(server.managed);
  const saved = useMemo(() => draftOf(server), [server]);
  // A refreshed server updates the fields the user hasn't edited; edits are kept.
  const prevSaved = useRef(saved);
  useEffect(() => {
    const prev = prevSaved.current;
    prevSaved.current = saved;
    setDraft((d) => ({
      ...d,
      url: d.url === prev.url ? saved.url : d.url,
      authHeader: d.authHeader === prev.authHeader ? saved.authHeader : d.authHeader,
    }));
  }, [saved]);
  const set = (patch: Partial<Draft>) => setDraft((d) => ({ ...d, ...patch }));
  const storedAuth = server.upstream.auth;
  const urlChanged = draft.url.trim() !== saved.url;

  const changes =
    (["url", "authHeader"] as const).filter(
      (k) => draft[k].trim() !== saved[k],
    ).length +
    (draft.authValue ? 1 : 0) +
    (info ? 1 : 0);
  const { allowNavigation } = useUnsavedChangesGuard(changes > 0);

  const auth = useMemo<UpstreamAuth | undefined>(() => {
    const header = draft.authHeader.trim();
    if (!header) return undefined;
    return { type: "api-key", header, value: draft.authValue.trim() || storedAuth?.value || "" };
  }, [draft.authHeader, draft.authValue, storedAuth?.value]);

  // Bumped by Discard and URL edits, so a refetch they superseded can't land afterwards.
  const refetchGen = useRef(0);

  // Server info fetched with other connection settings no longer applies.
  const invalidateProbe = () => {
    refetchGen.current += 1;
    setInfo(null);
  };

  const discard = () => {
    refetchGen.current += 1;
    setDraft(saved);
    setInfo(null);
    setFetchError(null);
  };

  const handleRefetch = useCallback(async () => {
    setFetchError(null);
    if (draft.authHeader.trim() && storedAuth?.header && !draft.authValue) {
      setFetchError("Enter the credential value again to refetch the server info.");
      return;
    }
    const gen = ++refetchGen.current;
    try {
      const result = await fetchInfo.mutateAsync({
        params: { orgName: orgId },
        body: { url: draft.url.trim(), ...(auth ? { auth } : {}) },
      });
      if (gen === refetchGen.current) setInfo(result);
    } catch (err) {
      if (gen !== refetchGen.current) return;
      setInfo(null);
      setFetchError(getErrorMessage(err));
    }
  }, [auth, draft.authHeader, draft.authValue, draft.url, fetchInfo, orgId, storedAuth?.header]);

  const handleSave = useCallback(async () => {
    const reported = info ?? server;
    const body: MCPServer = {
      ...server,
      upstream: { url: draft.url.trim(), ...(auth ? { auth } : {}) },
      mcpSpecVersions: info ? info.supportedVersions : server.mcpSpecVersions,
      tools: reported.tools ?? [],
      prompts: reported.prompts ?? [],
      resources: reported.resources ?? [],
      serverInfo: { ...reported.serverInfo, version: versionOf(server) || undefined },
    };
    const sentValue = draft.authValue;
    const sentInfo = info;
    try {
      await update.mutateAsync({ params: { orgName: orgId, mcpServerId: server.id }, body });
      // Clear only what was saved; edits made while saving stay unsaved.
      setDraft((d) => (d.authValue === sentValue ? { ...d, authValue: "" } : d));
      setInfo((current) => (current === sentInfo ? null : current));
    } catch {
      // The mutation reports the error.
    }
  }, [auth, draft, info, orgId, server, update]);

  const handleDelete = () =>
    addConfirmation({
      analytics: { entity: "mcp-server", action: "delete" },
      title: "Delete MCP Server",
      description:
        "Are you sure you want to delete this MCP server? A server an MCP proxy fronts can't be deleted.",
      confirmButtonText: "Delete",
      confirmButtonColor: "error",
      confirmButtonIcon: <Trash size={16} />,
      onConfirm: () =>
        remove.mutate(
          { orgName: orgId, mcpServerId: server.id },
          {
            onSuccess: () =>
              allowNavigation(() =>
                navigate(
                  generatePath(absoluteRouteMap.children.org.children.mcpServers.path, { orgId }),
                ),
              ),
          },
        ),
    });

  const blockedReason =
    urlChanged && !info ? "Refetch the server info to save the new URL" : undefined;
  const capabilities = info ?? server;
  const versions = (info ? info.supportedVersions : server.mcpSpecVersions) ?? [];
  const shownVersion = versionOf(server);
  const createProxyPath = `${generatePath(
    absoluteRouteMap.children.org.children.mcpProxies.children.add.path,
    { orgId },
  )}?mcpServer=${encodeURIComponent(server.id)}`;
  // One proxy opens it; several open the proxies list.
  const mcpProxies = absoluteRouteMap.children.org.children.mcpProxies;
  const viewProxyPath =
    linkedProxies.length === 1 && linkedProxies[0].id
      ? generatePath(mcpProxies.children.view.path, { orgId, proxyId: linkedProxies[0].id })
      : generatePath(mcpProxies.path, { orgId });
  const editPath = generatePath(
    absoluteRouteMap.children.org.children.mcpServers.children.view.children.edit.path,
    { orgId, mcpServerId: server.id },
  );
  const backendDisabled = !canUpdate || locked;

  return (
    <Stack spacing={3}>
      <Card variant="outlined" sx={{ p: 3 }}>
        <Stack direction="row" spacing={2.5} alignItems="flex-start">
          <EntityAvatar name={server.name || server.id} color="primary.main" shape="circular" size={64} />
          <Stack spacing={1} sx={{ flex: 1, minWidth: 0 }}>
            <Stack direction="row" spacing={1.5} alignItems="center" sx={{ minWidth: 0 }}>
              <OverflowTooltip title={server.name || server.id}>
                <Typography variant="h1" noWrap sx={{ minWidth: 0 }}>
                  {server.name || server.id}
                </Typography>
              </OverflowTooltip>
              {shownVersion && (
                <Chip
                  label={shownVersion}
                  size="small"
                  color="primary"
                  variant="outlined"
                  sx={{ flexShrink: 0 }}
                />
              )}
              <ManagedBadge managed={server.managed} />
              {canUpdate && (
                <Tooltip title="Edit details">
                  <IconButton
                    aria-label="Edit details"
                    size="small"
                    sx={{ flexShrink: 0 }}
                    onClick={() => navigate(editPath, { state: returnToState(location) })}
                  >
                    <SquarePen size={18} strokeWidth={1} />
                  </IconButton>
                </Tooltip>
              )}
            </Stack>
            {server.description && (
              <OverflowTooltip title={server.description}>
                <SecondaryText
                  sx={{
                    maxWidth: 720,
                    display: "-webkit-box",
                    WebkitLineClamp: 2,
                    WebkitBoxOrient: "vertical",
                    overflow: "hidden",
                  }}
                >
                  {server.description}
                </SecondaryText>
              </OverflowTooltip>
            )}
            {versions.length > 0 && (
              <MetaRow label="MCP versions">
                {versions.map((v) => (
                  <Chip key={v} label={v} size="small" variant="outlined" />
                ))}
              </MetaRow>
            )}
            <MetaRow label="Last updated">
              <Stack direction="row" spacing={0.75} alignItems="center">
                <Clock size={14} />
                <Typography variant="body2">
                  {formatRelativeTime(server.updatedAt ?? server.createdAt)}
                </Typography>
              </Stack>
            </MetaRow>
          </Stack>
          <Stack
            justifyContent="space-between"
            alignItems="flex-end"
            spacing={2}
            sx={{ alignSelf: "stretch", flexShrink: 0 }}
          >
            {canReadProxy && linkedProxies.length > 0 ? (
              <Button
                variant="outlined"
                startIcon={<Waypoints size={16} />}
                onClick={() => navigate(viewProxyPath, { state: returnToState(location) })}
              >
                {linkedProxies.length === 1 ? "View MCP proxy" : "View MCP proxies"}
              </Button>
            ) : canCreateProxy && !(canReadProxy && proxiesLoading) ? (
              <Button
                variant="contained"
                startIcon={<Plus size={16} />}
                onClick={() => navigate(createProxyPath, { state: returnToState(location) })}
              >
                Create MCP proxy
              </Button>
            ) : (
              <span />
            )}
            {canDelete && !locked && (
              <Tooltip title="Delete MCP server">
                <IconButton aria-label="Delete MCP server" color="error" onClick={handleDelete}>
                  <Trash size={18} />
                </IconButton>
              </Tooltip>
            )}
          </Stack>
        </Stack>
      </Card>

      <Card variant="outlined">
        <Tabs value={tab} onChange={(_, value: TabId) => onTabChange(value)} sx={{ px: 1 }}>
          <Tab value="overview" label="Overview" />
          <Tab value="backend" label="Backend connection" />
        </Tabs>
        <Divider />
        <Box sx={{ p: 3 }}>
          {tab === "overview" ? (
            <Stack spacing={2}>
              <Stack direction="row" spacing={1} alignItems="center">
                <Typography variant="h6">Capabilities</Typography>
                <Tooltip title="The tools, resources and prompts the server reports.">
                  <Box component="span" sx={{ display: "inline-flex", color: "text.secondary" }}>
                    <Info size={16} />
                  </Box>
                </Tooltip>
              </Stack>
              <CapabilityAccordions
                tools={capabilities.tools}
                resources={capabilities.resources}
                prompts={capabilities.prompts}
              />
            </Stack>
          ) : (
            <Stack spacing={2.5} sx={{ maxWidth: { lg: "50%" } }}>
              {server.managed && (
                <Alert severity="info">{managedLockReason(server.managed)}</Alert>
              )}
              <TextInput
                label="MCP server URL"
                placeholder="e.g. https://mcp.example.com/mcp"
                maxLength={INPUT_LIMITS.URL}
                hideCharacterCount
                value={draft.url}
                disabled={backendDisabled}
                onChange={(e) => {
                  invalidateProbe();
                  set({ url: e.target.value });
                }}
              />
              <Grid container spacing={2}>
                <Grid size={{ xs: 12, sm: 6 }}>
                  <TextInput
                    label="Authentication header"
                    placeholder="e.g. Authorization"
                    maxLength={INPUT_LIMITS.KEY}
                    hideCharacterCount
                    value={draft.authHeader}
                    disabled={backendDisabled}
                    onChange={(e) => {
                      invalidateProbe();
                      set({ authHeader: e.target.value });
                    }}
                  />
                </Grid>
                <Grid size={{ xs: 12, sm: 6 }}>
                  <TextInput
                    label="Value"
                    placeholder={
                      storedAuth?.header ? "Leave empty to keep the stored value" : "e.g. Bearer <token>"
                    }
                    type="password"
                    showPasswordToggle
                    maxLength={INPUT_LIMITS.SECRET}
                    hideCharacterCount
                    value={draft.authValue}
                    disabled={backendDisabled || !draft.authHeader.trim()}
                    onChange={(e) => {
                      invalidateProbe();
                      set({ authValue: e.target.value });
                    }}
                  />
                </Grid>
              </Grid>
              {fetchError && <Alert severity="error">{fetchError}</Alert>}
              {info && (
                <Alert severity="success">Server info refetched. Save the changes to keep it.</Alert>
              )}
              {!backendDisabled && canFetch && (
                <Box>
                  <Button
                    variant="outlined"
                    onClick={() => void handleRefetch()}
                    disabled={!draft.url.trim() || fetchInfo.isPending}
                    startIcon={
                      fetchInfo.isPending ? <CircularProgress size={16} /> : <RefreshCw size={16} />
                    }
                  >
                    Refetch server info
                  </Button>
                </Box>
              )}
            </Stack>
          )}
        </Box>
      </Card>

      {canUpdate && (
        <UnsavedChangesBar
          count={changes}
          onDiscard={discard}
          onSave={() => void handleSave()}
          saving={update.isPending}
          blockedReason={blockedReason}
        />
      )}

    </Stack>
  );
}

export default ViewMCPServer;
