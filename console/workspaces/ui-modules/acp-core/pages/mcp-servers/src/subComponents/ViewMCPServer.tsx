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
import { useLocation, useNavigate, useParams } from "react-router-dom";
import {
  useFetchMCPServerInfo,
  useGetMCPServer,
  useUpdateMCPServer,
} from "@agent-management-platform/api-client";
import {
  INPUT_LIMITS,
  PLUGIN_PAGE_TABS,
  type MCPServer,
  type MCPServerInfoFetchResponse,
  type MCPServerTabProps,
  type UpstreamAuth,
} from "@agent-management-platform/types";
import {
  LockedPageTab,
  PageLayout,
  PageMetaItem,
  returnToState,
  TextInput,
  usePageTabs,
} from "@agent-management-platform/views";
import { useFeatureAccess } from "@agent-management-platform/feature-management";
import {
  CapabilityAccordions,
  formatRelativeTime,
  getErrorMessage,
  ManagedBadge,
  managedLockReason,
  mcpServerPaths,
  monospaceInputSx,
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
  Stack,
  Tab,
  Tabs,
  Tooltip,
  Typography,
} from "@wso2/oxygen-ui";
import {
  Clock,
  Edit,
  Info,
  Lock,
  Plug,
  RefreshCw,
} from "@wso2/oxygen-ui-icons-react";
import { UnsavedChangesBar } from "./UnsavedChangesBar";

/** One of the page's own tabs, or a module's (PLUGIN_PAGE_TABS.mcpServer), by moduleTabId. */
type TabId = string;

/** Apart from the page's own tabs, and from another plugin's tab of the same id. */
const moduleTabId = (key: string): TabId => `module:${key}`;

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

/** An MCP server: its details, what it offers, and how it is reached. */
export function ViewMCPServer() {
  const { orgId = "", projectId, mcpServerId = "" } = useParams<{
    orgId: string;
    projectId?: string;
    mcpServerId: string;
  }>();
  const { data: server, isLoading, error } = useGetMCPServer({ orgName: orgId, mcpServerId });
  const paths = mcpServerPaths(orgId, projectId);
  const listPath = paths.list;
  const [tab, setTab] = useState<TabId>("overview");

  if (server && !error) {
    return (
      <MCPServerDetails
        key={server.id}
        orgId={orgId}
        server={server}
        listPath={listPath}
        editPath={paths.edit(server.id)}
        tab={tab}
        onTabChange={setTab}
      />
    );
  }
  return (
    <PageLayout
      title={server?.name ?? mcpServerId}
      backHref={listPath}
      backLabel="Back to MCP servers"
    >
      {error ? (
        <Alert severity="error">{getErrorMessage(error)}</Alert>
      ) : (
        isLoading && (
          <Box sx={{ display: "grid", placeItems: "center", minHeight: 320 }}>
            <CircularProgress aria-label="Loading MCP server" />
          </Box>
        )
      )}
    </PageLayout>
  );
}

function MCPServerDetails({
  orgId,
  server,
  listPath,
  editPath,
  tab,
  onTabChange,
}: {
  orgId: string;
  server: MCPServer;
  listPath: string;
  editPath: string;
  tab: TabId;
  onTabChange: (tab: TabId) => void;
}) {
  const navigate = useNavigate();
  const location = useLocation();
  const canUpdate = useFeatureAccess("mcp_server_update");
  const canFetch = useFeatureAccess("mcp_server_create");
  const moduleTabs = usePageTabs(PLUGIN_PAGE_TABS.mcpServer);
  const moduleTab = moduleTabs.find((t) => moduleTabId(t.key) === tab);
  const update = useUpdateMCPServer();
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
  useUnsavedChangesGuard(changes > 0);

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

  const blockedReason =
    urlChanged && !info ? "Refetch the server info to save the new URL" : undefined;
  const capabilities = info ?? server;
  const versions = (info ? info.supportedVersions : server.mcpSpecVersions) ?? [];
  const shownVersion = versionOf(server);
  const tabProps: MCPServerTabProps = { orgName: orgId, server };
  const backendDisabled = !canUpdate || locked;

  return (
    <PageLayout
      title={server.name || server.id}
      backHref={listPath}
      backLabel="Back to MCP servers"
      titleTail={
        shownVersion || server.managed ? (
          <>
            {shownVersion && (
              <Chip label={shownVersion} size="small" variant="outlined" sx={{ ml: 1 }} />
            )}
            {server.managed && (
              <Box component="span" sx={{ ml: 1 }}>
                <ManagedBadge managed={server.managed} />
              </Box>
            )}
          </>
        ) : undefined
      }
      description={
        server.description ? (
          <Typography variant="body2" color="text.secondary">
            {server.description}
          </Typography>
        ) : undefined
      }
      meta={
        <>
          <PageMetaItem icon={<Clock size={12} />} label="Last updated">
            {formatRelativeTime(server.updatedAt ?? server.createdAt)}
          </PageMetaItem>
          {versions.length > 0 && (
            <PageMetaItem icon={<Plug size={12} />} label="MCP versions">
              MCP {versions.join(", ")}
            </PageMetaItem>
          )}
        </>
      }
      actions={
        canUpdate ? (
          <Button
            variant="outlined"
            size="small"
            startIcon={<Edit size={16} />}
            onClick={() => navigate(editPath, { state: returnToState(location) })}
          >
            Edit MCP server
          </Button>
        ) : undefined
      }
    >
      <Stack spacing={3}>
        <Card variant="outlined">
          <Tabs value={tab} onChange={(_, value: TabId) => onTabChange(value)} sx={{ px: 1 }}>
            <Tab value="overview" label="Overview" />
            <Tab value="backend" label="Backend connection" />
            {moduleTabs.map((t) => (
              <Tab
                key={t.key}
                value={moduleTabId(t.key)}
                label={t.label}
                icon={t.requires ? <Lock size={14} /> : undefined}
                iconPosition="end"
              />
            ))}
          </Tabs>
          <Divider />
          <Box sx={{ p: 3 }}>
            {moduleTab ? (
              moduleTab.Component ? (
                <moduleTab.Component {...tabProps} />
              ) : (
                <LockedPageTab tab={moduleTab} />
              )
            ) : tab !== "backend" ? (
              <Stack spacing={2}>
                {saved.url && (
                  <TextInput
                    label="MCP URL"
                    size="small"
                    fullWidth
                    value={saved.url}
                    copyable
                    copyTooltipText="Copy MCP URL"
                    slotProps={{ input: { readOnly: true } }}
                    sx={monospaceInputSx}
                  />
                )}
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
                        fetchInfo.isPending
                          ? <CircularProgress size={16} />
                          : <RefreshCw size={16} />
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
    </PageLayout>
  );
}

export default ViewMCPServer;
