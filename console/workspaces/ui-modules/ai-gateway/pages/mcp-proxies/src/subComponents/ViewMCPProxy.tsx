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

import isEqual from "lodash/isEqual";
import {
  type SyntheticEvent,
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import {
  useGetMCPProxy,
  useListEnvironments,
  useListGateways,
  useUpdateMCPProxy,
} from "@agent-management-platform/api-client";
import { useResourceAccess } from "@agent-management-platform/feature-management";
import {
  absoluteRouteMap,
  PLUGIN_PAGE_TABS,
  isSelfHostedGateway,
  stripBasePath,
  type MCPEndpointConfig,
  type MCPProxyEndpoint,
} from "@agent-management-platform/types";
import {
  Alert,
  Box,
  Button,
  Card,
  Chip,
  Dialog,
  DialogActions,
  DialogContent,
  DialogContentText,
  DialogTitle,
  Divider,
  FormControl,
  Grid,
  IconButton,
  MenuItem,
  Select,
  Skeleton,
  Stack,
  Tab,
  Tabs,
  Tooltip,
  Typography,
} from "@wso2/oxygen-ui";
import { AlertTriangle, Copy, Edit, Lock } from "@wso2/oxygen-ui-icons-react";
import {
  generatePath,
  useNavigate,
  useParams,
  useSearchParams,
} from "react-router-dom";
import {
  ManagedBadge,
  normalizeVersion,
  uniqueEnvironments,
} from "@agent-management-platform/shared-component";
import {
  CreatedMetadata,
  LockedPageTab,
  PageLayout,
  usePageTabs,
} from "@agent-management-platform/views";
import { MCPProxyManageToolsTab } from "./MCPProxyManageToolsTab";
import { MCPProxyConnectionTab } from "./MCPProxyConnectionTab";
import { MCPProxyOverviewTab } from "./MCPProxyOverviewTab";
import { MCPProxyPoliciesTab } from "./MCPProxyPoliciesTab";
import { MCPProxyRewriteTab } from "./MCPProxyRewriteTab";
import { MCPProxySecurityTab } from "./MCPProxySecurityTab";
import { MCPProxySubscriptionPlansTab } from "./MCPProxySubscriptionPlansTab";
import { getCapabilityId, placementStatusLabel } from "./mcpEndpoints";
import { useCopyWithFeedback } from "./useCopyWithFeedback";

// slug is a URL-safe stand-in for each tab, so the selected tab (and
// environment, below) are shareable/deep-linkable and survive a page reload
// instead of resetting to Overview/first-environment.
const BASE_TABS = [
  { label: "Overview", slug: "overview" },
  { label: "Connection", slug: "connection" },
  { label: "Manage Tools", slug: "manage-tools" },
  { label: "Security", slug: "security" },
  { label: "Rewrite", slug: "rewrite" },
  { label: "Policies", slug: "policies" },
];
// Plans are core resources, but an MCP proxy offers them for the subscriptions the AI Hub module
// copies in from developer portals: the tab is there only while that module is.
const PLANS_TAB = { label: "Subscription Plans", slug: "subscription-plans" };
const TABS = [...BASE_TABS, PLANS_TAB];

export function ViewMCPProxy() {
  const { orgId, proxyId } = useParams<{ orgId: string; proxyId: string }>();
  const routeProxyId = proxyId ?? "";
  const [searchParams, setSearchParams] = useSearchParams();

  // Plans are the core's, so the Subscription Plans tab needs only this (the AI Gateway's) module.
  const tabDefs = TABS;
  const {
    data: proxy,
    isLoading,
    error,
    refetch: refetchProxy,
  } = useGetMCPProxy({
    orgName: orgId,
    proxyId: routeProxyId,
  });

  // Tabs other modules add (e.g. Publish), after the proxy's own; only on an
  // organization MCP proxy.
  const pageTabs = usePageTabs(PLUGIN_PAGE_TABS.mcpProxy);
  const moduleTabs = useMemo(
    () => (proxy && !proxy.projectName ? pageTabs : []),
    [proxy, pageTabs],
  );
  const allTabs = useMemo(
    () => [
      ...tabDefs.map((tab) => ({ ...tab, locked: false })),
      ...moduleTabs.map((tab) => ({ label: tab.label, slug: tab.id, locked: !!tab.requires })),
    ],
    [tabDefs, moduleTabs],
  );

  const tabSlug = searchParams.get("tab");
  const tabIndex = tabSlug
    ? Math.max(0, allTabs.findIndex((tab) => tab.slug === tabSlug))
    : 0;
  // Render blocks below key off the slug, not the raw index, so reordering or
  // removing a tab in tabDefs doesn't require manually renumbering every block.
  const activeTabSlug = allTabs[tabIndex]?.slug;
  const moduleTab = moduleTabs.find((tab) => tab.id === activeTabSlug);
  const selectedEndpointId = searchParams.get("endpoint") ?? "";

  const navigate = useNavigate();

  // Unsaved edits reported by the Security tab. While set, switching tabs,
  // endpoints or pages first asks the user to confirm leaving.
  const [hasUnsavedChanges, setHasUnsavedChanges] = useState(false);
  const [pendingLeave, setPendingLeave] = useState<(() => void) | null>(null);
  // Lets the confirmed navigation through the history patch below.
  const bypassGuardRef = useRef(false);

  const guardUnsaved = useCallback(
    (action: () => void) => {
      if (hasUnsavedChanges) {
        setPendingLeave(() => action);
        return;
      }
      action();
    },
    [hasUnsavedChanges],
  );

  const handleStay = useCallback(() => setPendingLeave(null), []);

  const handleLeave = useCallback(() => {
    const action = pendingLeave;
    setPendingLeave(null);
    setHasUnsavedChanges(false);
    bypassGuardRef.current = true;
    try {
      action?.();
    } finally {
      bypassGuardRef.current = false;
    }
  }, [pendingLeave]);

  // BrowserRouter has no useBlocker, so intercept in-app navigation to other
  // pages (sidebar, breadcrumbs, links) at the History API. Same-path changes
  // are skipped: tab and endpoint switches only touch the query string and are
  // guarded explicitly where they happen.
  //
  // Back/Forward fire popstate, which can't be cancelled. So while dirty, a
  // duplicate entry for this same URL is pushed on top: Back lands on the
  // original entry, the route doesn't change, and the dialog asks first.
  useEffect(() => {
    if (!hasUnsavedChanges) return undefined;
    const { history } = window;
    const originalPush = history.pushState.bind(history);
    const originalReplace = history.replaceState.bind(history);
    const isSentinel = () =>
      (history.state as { unsavedGuard?: boolean } | null)?.unsavedGuard === true;
    const pushSentinel = () =>
      originalPush({ ...(history.state ?? {}), unsavedGuard: true }, "");
    let leaving = false;

    if (!isSentinel()) pushSentinel();

    const intercept =
      (original: History["pushState"], replace: boolean): History["pushState"] =>
      (data, unused, url) => {
        if (bypassGuardRef.current || url == null) {
          original(data, unused, url);
          return;
        }
        const target = new URL(String(url), window.location.href);
        if (target.pathname === window.location.pathname) {
          original(data, unused, url);
          return;
        }
        const state = (data as { usr?: unknown } | null)?.usr;
        setPendingLeave(() => () => {
          leaving = true;
          // Replace the sentinel so it doesn't linger as a stray history entry.
          // target.pathname is the browser path (base path included); navigate
          // re-applies the basename, so strip it first.
          navigate(`${stripBasePath(target.pathname)}${target.search}${target.hash}`, {
            replace: replace || isSentinel(),
            state,
          });
        });
      };

    const handlePopState = () => {
      if (leaving) return;
      pushSentinel();
      setPendingLeave(() => () => {
        leaving = true;
        // Step past this page's own entry, which sits under the sentinel.
        history.go(-2);
      });
    };

    history.pushState = intercept(originalPush, false);
    history.replaceState = intercept(originalReplace, true);
    window.addEventListener("popstate", handlePopState);
    return () => {
      history.pushState = originalPush;
      history.replaceState = originalReplace;
      window.removeEventListener("popstate", handlePopState);
      // Saved or discarded in place: drop the sentinel so Back works normally.
      if (!leaving && isSentinel()) history.back();
    };
  }, [hasUnsavedChanges, navigate]);

  const setSelectedEndpointId = useCallback(
    (endpointId: string) => {
      setSearchParams(
        (prev) => {
          const next = new URLSearchParams(prev);
          next.set("endpoint", endpointId);
          return next;
        },
        { replace: true },
      );
    },
    [setSearchParams],
  );

  const handleTabChange = useCallback(
    (_event: SyntheticEvent, value: number) => {
      guardUnsaved(() =>
        setSearchParams(
          (prev) => {
            const next = new URLSearchParams(prev);
            next.set("tab", allTabs[value].slug);
            return next;
          },
          { replace: true },
        ),
      );
    },
    [allTabs, guardUnsaved, setSearchParams],
  );

  const handleCopy = useCopyWithFeedback();

  const { data: environments = [] } = useListEnvironments({
    orgName: orgId ?? "",
  });
  const updateMCPProxy = useUpdateMCPProxy();
  const { canWrite } = useResourceAccess("mcp_proxy");

  const endpoints = useMemo<MCPProxyEndpoint[]>(
    () => proxy?.endpoints ?? [],
    [proxy?.endpoints],
  );

  // Options for the endpoint dropdown, labelled with the endpoint name (falling back to
  // its handle).
  const endpointOptions = useMemo(() => {
    return endpoints.map((endpoint) => ({
      id: endpoint.id,
      label: endpoint.name || endpoint.id,
    }));
  }, [endpoints]);

  // Keep the selected endpoint valid: default to the first endpoint and reset when the
  // current selection is no longer present.
  useEffect(() => {
    if (endpoints.length === 0) {
      return;
    }
    if (!endpoints.some((endpoint) => endpoint.id === selectedEndpointId)) {
      setSelectedEndpointId(endpoints[0].id);
    }
  }, [endpoints, selectedEndpointId, setSelectedEndpointId]);

  const selectedEndpoint = useMemo<MCPProxyEndpoint | undefined>(
    () => endpoints.find((endpoint) => endpoint.id === selectedEndpointId),
    [endpoints, selectedEndpointId],
  );

  const currentEndpointRef = useRef(selectedEndpoint);
  currentEndpointRef.current = selectedEndpoint;
  const draftEndpointRef = useRef<MCPProxyEndpoint | undefined>(undefined);
  const reportSecurityDirty = useCallback((dirty: boolean) => {
    if (dirty && !draftEndpointRef.current && currentEndpointRef.current) {
      draftEndpointRef.current = structuredClone(currentEndpointRef.current);
    } else if (!dirty) {
      draftEndpointRef.current = undefined;
    }
    setHasUnsavedChanges(dirty);
  }, []);

  // The MCP versions the proxy's server supports (copied onto each endpoint when read).
  const selectedEndpointSpecVersions = useMemo<string[]>(
    () => selectedEndpoint?.mcpSpecVersions ?? [],
    [selectedEndpoint],
  );

  // Tools of the proxy's other endpoints. A scope covers the tools of every endpoint, so the
  // security tab needs them to keep them when it saves the selected endpoint's assignments.
  const otherEndpointTools = useMemo(() => {
    const names = new Set<string>();
    for (const endpoint of endpoints) {
      if (endpoint.id === selectedEndpointId) continue;
      for (const raw of endpoint.capabilities?.tools ?? []) {
        const name = getCapabilityId("tool", raw);
        if (name) names.add(name);
      }
    }
    return [...names];
  }, [endpoints, selectedEndpointId]);

  // The selected endpoint's flat config, consumed by every config tab. Environment
  // bindings and per-env deployment status are surfaced separately as chips.
  const selectedConfig: MCPEndpointConfig | undefined = selectedEndpoint;

  // The tabs scope the policy catalog to the selected endpoint's gateways, and further to
  // one environment's when the endpoint is bound to exactly one. Only a project proxy's
  // endpoint has environment bindings; one bound to several stays endpoint-wide.
  const selectedPolicyEnvironmentUuid =
    selectedEndpoint?.environments?.length === 1
      ? selectedEndpoint.environments[0].environmentUuid
      : undefined;

  // One chip per gateway the selected endpoint is placed on, with the state the server
  // reports there (Deploying, Deployed, Failed, ...). Read straight from the document's
  // status, so it needs no gateway list and shows a failed deploy as failed.
  const selectedEnvChips = useMemo(
    () =>
      (selectedEndpoint?.placements ?? []).map((placement) => ({
        id: placement.gatewayId,
        label: placement.gatewayName || placement.gatewayId,
        status: placementStatusLabel(placement.status),
      })),
    [selectedEndpoint],
  );

  // The environments the selected endpoint is reachable from — used by the Security
  // tab's Create Scope panel to offer roles. Every gateway serves the organization's
  // environment, so a deployed endpoint is reachable from it.
  const selectedEnvironments = useMemo(() => {
    const deployed = (selectedEndpoint?.placements ?? []).some(
      (placement) => placement.status === "DEPLOYED",
    );
    return deployed ? uniqueEnvironments(environments) : [];
  }, [selectedEndpoint, environments]);

  const { data: gatewaysData } = useListGateways({ orgName: orgId ?? "" });
  const isOnSelfHostedGateway = useMemo(() => {
    // The endpoint names gateways by handle (metadata.name).
    const selfHostedHandles = new Set(
      (gatewaysData?.gateways ?? []).filter(isSelfHostedGateway).map((gw) => gw.name),
    );
    return (selectedEndpoint?.gateways ?? []).some((handle) => selfHostedHandles.has(handle));
  }, [gatewaysData, selectedEndpoint]);

  // Merge-and-save callback used by every config tab. It merges a partial into the
  // selected endpoint's flat config and PUTs the whole proxy with that one endpoint
  // replaced.
  const updateSelectedEndpointConfig = useCallback(
    async (fields: Partial<MCPEndpointConfig>) => {
      if (!orgId || !proxy?.id || !selectedEndpointId) {
        throw new Error("MCP proxy or endpoint is not loaded.");
      }
      const refreshed = await refetchProxy();
      if (refreshed.error || !refreshed.data) {
        throw new Error(
          "Could not refresh the MCP proxy. Your changes have not been saved.",
        );
      }
      const current = refreshed.data;
      const originalEndpoint =
        draftEndpointRef.current ??
        proxy.endpoints?.find((e) => e.id === selectedEndpointId);
      const currentEndpoint = current.endpoints?.find(
        (e) => e.id === selectedEndpointId,
      );
      const settings = (endpoint: MCPProxyEndpoint | undefined) =>
        Object.fromEntries(
          Object.entries(endpoint ?? {}).filter(
            ([key]) => key !== "placements",
          ),
        );
      if (
        !currentEndpoint ||
        !isEqual(settings(originalEndpoint), settings(currentEndpoint))
      ) {
        throw new Error(
          "This endpoint changed on the server. Reload before saving.",
        );
      }
      const nextEndpoints = (current.endpoints ?? []).map((endpoint) =>
        endpoint.id === selectedEndpointId
          ? { ...endpoint, ...fields }
          : endpoint,
      );
      return updateMCPProxy.mutateAsync({
        params: { orgName: orgId, proxyId: proxy.id },
        body: { ...current, endpoints: nextEndpoints },
      });
    },
    [orgId, proxy, selectedEndpointId, updateMCPProxy, refetchProxy],
  );

  // Saves the plans the proxy offers; they belong to the whole proxy, not to one endpoint.
  const saveSubscriptionPlans = useCallback(
    async (subscriptionPlans: string[], nextEndpoints?: MCPProxyEndpoint[]) => {
      if (!orgId || !proxy?.id) {
        throw new Error("MCP proxy is not loaded.");
      }
      return updateMCPProxy.mutateAsync({
        params: { orgName: orgId, proxyId: proxy.id },
        body: { ...proxy, subscriptionPlans, ...(nextEndpoints && { endpoints: nextEndpoints }) },
      });
    },
    [orgId, proxy, updateMCPProxy],
  );

  const displayName = proxy?.name ?? proxy?.id ?? proxyId ?? "MCP Proxy";
  const hasEndpoints = endpoints.length > 0;
  // The proxy fetch's own isLoading flips to false as soon as `proxy` arrives,
  // but selecting the first endpoint (when the URL doesn't already name one)
  // happens in a follow-up effect — so for a render or two, endpoints exist
  // but selectedEndpoint/selectedConfig is still undefined. Tabs that treat
  // that as "loaded, and there's nothing here" (e.g. Manage Tools) flash an
  // empty list before the real config shows up; folding this into the
  // isLoading passed to every tab keeps them on their loading skeleton until
  // the endpoint actually resolves.
  const isResolvingEndpoint = hasEndpoints && !selectedEndpoint;
  const isTabContentLoading = isLoading || isResolvingEndpoint;
  const backHref = generatePath(
    absoluteRouteMap.children.org.children.mcpProxies.path,
    { orgId: orgId ?? "" },
  );

  return (
    <>
      <PageLayout
        title={displayName}
        backHref={backHref}
        backLabel="Back to MCP proxies"
        isLoading={isLoading}
        titleTail={
          proxy?.version || proxy?.managed ? (
            <>
              {proxy.version ? (
                <Chip
                  label={normalizeVersion(proxy.version)}
                  size="small"
                  variant="outlined"
                  sx={{ ml: 1 }}
                />
              ) : null}
              {proxy.managed ? (
                <Box component="span" sx={{ ml: 1 }}>
                  <ManagedBadge managed={proxy.managed} />
                </Box>
              ) : null}
            </>
          ) : undefined
        }
        description={
          proxy?.description ? (
            <Typography variant="body2" color="text.secondary">
              {proxy.description}
            </Typography>
          ) : undefined
        }
        meta={
          <CreatedMetadata createdAt={proxy?.createdAt} />
        }
        actions={
          proxy && canWrite ? (
            <Button
              variant="outlined"
              size="small"
              startIcon={<Edit size={16} />}
              onClick={() =>
                navigate(
                  generatePath(
                    absoluteRouteMap.children.org.children.mcpProxies.children.view
                      .children.edit.path,
                    { orgId: orgId ?? "", proxyId: routeProxyId },
                  ),
                )
              }
            >
              Edit MCP proxy
            </Button>
          ) : undefined
        }
      >
        {isLoading && (
          <Stack spacing={3}>
            <Skeleton variant="rounded" height={56} />
            <Skeleton variant="rounded" height={360} />
          </Stack>
        )}

        {error ? (
          <Alert severity="error" icon={<AlertTriangle size={18} />}>
            {error instanceof Error
              ? error.message
              : "Failed to load the MCP proxy. Please try again."}
          </Alert>
        ) : null}

        {proxy && !error && (
          <Stack spacing={4}>
            {endpoints.length > 1 && (
              <Stack
                direction="row"
                spacing={1}
                alignItems="center"
                justifyContent="flex-end"
                flexWrap="wrap"
                useFlexGap
              >
                <FormControl size="small" sx={{ minWidth: 260 }}>
                  <Select
                    value={selectedEndpointId}
                    onChange={(event) => {
                      const endpointId = event.target.value as string;
                      guardUnsaved(() => setSelectedEndpointId(endpointId));
                    }}
                    renderValue={(value) => {
                      const option = endpointOptions.find(
                        (o) => o.id === value,
                      );
                      return `${option?.label ?? value} Endpoint`;
                    }}
                  >
                    {endpointOptions.map((option) => (
                      <MenuItem key={option.id} value={option.id}>
                        {option.label}
                      </MenuItem>
                    ))}
                  </Select>
                </FormControl>
              </Stack>
            )}

            <Grid container spacing={2}>
              <Grid size={{ xs: 12, sm: 6 }}>
                <Card variant="outlined" sx={{ p: 2, height: "100%" }}>
                  <Stack spacing={0.5}>
                    <Typography
                      variant="caption"
                      color="text.secondary"
                      sx={{ fontWeight: 500 }}
                    >
                      Context
                    </Typography>
                    <Stack direction="row" alignItems="center" spacing={0.5}>
                      <Typography
                        variant="body2"
                        sx={{
                          fontFamily: "monospace",
                          wordBreak: "break-all",
                        }}
                      >
                        {proxy.context || "—"}
                      </Typography>
                      {proxy.context && (
                        <Tooltip title="Copy Context">
                          <IconButton
                            size="small"
                            aria-label="Copy Context"
                            onClick={() =>
                              handleCopy(proxy.context as string, "Context")
                            }
                          >
                            <Copy size={14} />
                          </IconButton>
                        </Tooltip>
                      )}
                    </Stack>
                  </Stack>
                </Card>
              </Grid>

              <Grid size={{ xs: 12, sm: 6 }}>
                <Card variant="outlined" sx={{ p: 2, height: "100%" }}>
                  <Stack spacing={0.5}>
                    <Typography
                      variant="caption"
                      color="text.secondary"
                      sx={{ fontWeight: 500 }}
                    >
                      MCP Spec Versions
                    </Typography>
                    <Typography
                      variant="body2"
                      sx={{ fontFamily: "monospace" }}
                    >
                      {selectedEndpointSpecVersions.join(", ") || "—"}
                    </Typography>
                  </Stack>
                </Card>
              </Grid>
            </Grid>

            {hasEndpoints ? (
              <Card variant="outlined">
                <Stack
                  direction="row"
                  alignItems="center"
                  justifyContent="space-between"
                  sx={{ pr: 2 }}
                >
                  <Tabs value={tabIndex} onChange={handleTabChange}>
                    {allTabs.map((tab) => (
                      <Tab
                        key={tab.slug}
                        label={tab.label}
                        icon={tab.locked ? <Lock size={14} /> : undefined}
                        iconPosition="end"
                      />
                    ))}
                  </Tabs>
                  {/* The endpoint picker applies to the server's own tabs only. */}
                  {!moduleTab && (
                    <Typography
                      variant="caption"
                      color="text.secondary"
                      sx={{ whiteSpace: "nowrap" }}
                    >
                      Showing{" "}
                      <Typography
                        component="span"
                        variant="caption"
                        sx={{ fontWeight: 600 }}
                      >
                        {selectedEndpoint?.name || selectedEndpoint?.id}
                      </Typography>
                    </Typography>
                  )}
                </Stack>
                <Divider />
                <Box sx={{ p: 3 }}>
                  {activeTabSlug === "overview" && (
                    <MCPProxyOverviewTab
                      proxy={proxy}
                      config={selectedConfig}
                      envChips={selectedEnvChips}
                      isLoading={isTabContentLoading}
                    />
                  )}
                  {activeTabSlug === "connection" && (
                    <MCPProxyConnectionTab
                      config={selectedConfig}
                      mcpServer={proxy?.mcpServer}
                      mcpServerUnreadable={proxy?.mcpServerUnreadable}
                      selectedEndpointId={selectedEndpointId}
                      isLoading={isTabContentLoading}
                      onUpdate={updateSelectedEndpointConfig}
                      isUpdating={updateMCPProxy.isPending}
                      managed={proxy?.managed}
                    />
                  )}
                  {activeTabSlug === "manage-tools" && (
                    <MCPProxyManageToolsTab
                      config={selectedConfig}
                      selectedEndpointId={selectedEndpointId}
                      orgName={orgId}
                      proxyId={routeProxyId}
                      environmentUuid={selectedPolicyEnvironmentUuid}
                      isLoading={isTabContentLoading}
                      onUpdate={updateSelectedEndpointConfig}
                      isUpdating={updateMCPProxy.isPending}
                      managed={proxy?.managed}
                    />
                  )}
                  {activeTabSlug === "security" && (
                    <MCPProxySecurityTab
                      config={selectedConfig}
                      selectedEndpointId={selectedEndpointId}
                      orgName={orgId}
                      proxyId={routeProxyId}
                      environments={selectedEnvironments}
                      otherEndpointTools={otherEndpointTools}
                      gatewayNames={selectedEndpoint?.gateways ?? []}
                      isOnSelfHostedGateway={isOnSelfHostedGateway}
                      isLoading={isTabContentLoading}
                      onUpdate={updateSelectedEndpointConfig}
                      isUpdating={updateMCPProxy.isPending}
                      onDirtyChange={reportSecurityDirty}
                      managed={proxy?.managed}
                    />
                  )}
                  {activeTabSlug === "rewrite" && (
                    <MCPProxyRewriteTab
                      config={selectedConfig}
                      selectedEndpointId={selectedEndpointId}
                      orgName={orgId}
                      proxyId={routeProxyId}
                      environmentUuid={selectedPolicyEnvironmentUuid}
                      isLoading={isTabContentLoading}
                      onUpdate={updateSelectedEndpointConfig}
                      isUpdating={updateMCPProxy.isPending}
                      managed={proxy?.managed}
                    />
                  )}
                  {activeTabSlug === "subscription-plans" && proxy && (
                    <MCPProxySubscriptionPlansTab
                      proxy={proxy}
                      orgName={orgId}
                      onSave={saveSubscriptionPlans}
                      isSaving={updateMCPProxy.isPending}
                    />
                  )}
                  {activeTabSlug === "policies" && (
                    <MCPProxyPoliciesTab
                      config={selectedConfig}
                      selectedEndpointId={selectedEndpointId}
                      orgName={orgId}
                      proxyId={routeProxyId}
                      environmentUuid={selectedPolicyEnvironmentUuid}
                      onUpdate={updateSelectedEndpointConfig}
                      isUpdating={updateMCPProxy.isPending}
                      managed={proxy?.managed}
                    />
                  )}
                  {moduleTab &&
                    (moduleTab.Component ? (
                      <moduleTab.Component orgName={orgId ?? ""} proxy={proxy} />
                    ) : (
                      <LockedPageTab tab={moduleTab} />
                    ))}
                </Box>
              </Card>
            ) : (
              <Card variant="outlined" sx={{ p: 3 }}>
                <Alert severity="info">
                  This MCP proxy has no endpoints configured. Use &quot;Edit MCP
                  Server&quot; above to add one.
                </Alert>
              </Card>
            )}
          </Stack>
        )}
      </PageLayout>

      <Dialog open={pendingLeave !== null} onClose={handleStay}>
        <DialogTitle>You have unsaved changes</DialogTitle>
        <DialogContent>
          <DialogContentText>
            Your changes on the Security tab haven&apos;t been saved. If you
            leave now, they will be lost.
          </DialogContentText>
        </DialogContent>
        <DialogActions>
          <Button onClick={handleStay}>Stay</Button>
          <Button variant="contained" color="error" onClick={handleLeave}>
            Leave
          </Button>
        </DialogActions>
      </Dialog>
    </>
  );
}

export default ViewMCPProxy;
