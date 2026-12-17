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

import { useEffect, useRef, useState } from "react";
import {
  useCreateMCPProxy,
  useListAllMCPProxies,
  useListEnvironments,
} from "@agent-management-platform/api-client";
import {
  INPUT_LIMITS,
  type MCPProxy,
  type MCPServerRegisterPanelProps,
} from "@agent-management-platform/types";
import { TextInput } from "@agent-management-platform/views";
import {
  Alert,
  alpha,
  Box,
  Button,
  Card,
  CardContent,
  CircularProgress,
  Divider,
  IconButton,
  Stack,
  Switch,
  Typography,
} from "@wso2/oxygen-ui";
import { Check, Pencil, Waypoints, X } from "@wso2/oxygen-ui-icons-react";
import { type EndpointDraft } from "./EndpointFormFields";
import { EndpointsEditorSection } from "./EndpointsEditorSection";
import { draftToEndpoint } from "./mcpEndpoints";

const MAX_HANDLE_LENGTH = 100;
const DEFAULT_PROXY_VERSION = "1.0.0";
const SEMVER = /^\d+\.\d+\.\d+(?:-[0-9A-Za-z-.]+)?(?:\+[0-9A-Za-z-.]+)?$/;

function toHandle(value: string): string {
  return value
    .trim()
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "")
    .slice(0, MAX_HANDLE_LENGTH);
}

/** The server's name and handle, or the first "<name> Proxy", "<name> Proxy 2"… not taken. */
export function proxyIdentity(serverName: string, taken: Set<string>) {
  const name = serverName.trim();
  const base = toHandle(name) || "mcp-proxy";
  if (!taken.has(base)) return { name, id: base };
  for (let n = 1; ; n++) {
    const suffix = n === 1 ? "proxy" : `proxy-${n}`;
    const prefix = base.slice(0, MAX_HANDLE_LENGTH - suffix.length - 1).replace(/-+$/, "");
    const id = `${prefix}-${suffix}`;
    if (!taken.has(id)) return { name: n === 1 ? `${name} Proxy` : `${name} Proxy ${n}`, id };
  }
}

/** "v1.2.0" → "1.2.0"; anything that is not a semantic version falls back to 1.0.0. */
function proxyVersion(serverVersion?: string) {
  const v = serverVersion?.trim().replace(/^v/i, "") ?? "";
  return SEMVER.test(v) ? v : DEFAULT_PROXY_VERSION;
}

/**
 * "Route through AI Gateway" on the Register an MCP Server page: when on, an MCP proxy for the
 * new server is created on the chosen environments and gateways right after it registers.
 */
export function RouteThroughGatewayPanel({
  orgId,
  serverName,
  onChange,
  busy = false,
}: MCPServerRegisterPanelProps) {
  const [enabled, setEnabled] = useState(false);
  // The proxy's display name: the server's until the user renames it.
  const [customName, setCustomName] = useState<string | null>(null);
  const [nameDraft, setNameDraft] = useState<string | null>(null);
  const [endpoints, setEndpoints] = useState<EndpointDraft[]>([]);
  const [addOpen, setAddOpen] = useState(false);
  const [editingId, setEditingId] = useState<string | null>(null);
  const { data: environments = [] } = useListEnvironments({ orgName: orgId });
  const {
    data: proxies,
    isSuccess: proxiesLoaded,
    isError: proxiesFailed,
    refetch: refetchProxies,
  } = useListAllMCPProxies({ orgName: enabled ? orgId : "" });
  // mutateAsync is stable across renders, unlike the mutation object.
  const { mutateAsync: createProxy } = useCreateMCPProxy();
  // Names taken by now, read when the proxy is created: the list may change while it waits.
  const latestProxies = useRef({ proxies, refetchProxies });
  latestProxies.current = { proxies, refetchProxies };

  const proxyName = (customName ?? serverName).trim();
  const proxyHandle = toHandle(proxyName);

  const ready =
    proxiesLoaded &&
    Boolean(proxyHandle) &&
    nameDraft === null &&
    endpoints.length > 0 &&
    !addOpen &&
    editingId === null;
  useEffect(() => {
    if (!enabled) {
      onChange(null);
      return;
    }
    onChange({
      ready,
      // Captures the name and endpoints: the page keeps those offered when Register was clicked.
      afterRegister: async (server) => {
        const { refetchProxies: refetch, proxies: cached } = latestProxies.current;
        const list = (await refetch()).data ?? cached;
        const taken = new Set((list?.list ?? []).flatMap((p) => (p.id ? [p.id] : [])));
        const { name, id } = proxyIdentity(proxyName || server.name, taken);
        const usedHandles = new Set<string>();
        const body: MCPProxy = {
          id,
          name,
          version: proxyVersion(server.version),
          context: `/default/${id}`,
          mcpServer: server.id,
          endpoints: endpoints.map((d, i) => draftToEndpoint(d, i, undefined, usedHandles)),
        };
        await createProxy({ params: { orgName: orgId }, body });
      },
    });
  }, [enabled, ready, onChange, proxyName, endpoints, createProxy, orgId]);

  useEffect(() => () => onChange(null), [onChange]);

  const saveName = () => {
    if (nameDraft === null || !toHandle(nameDraft)) return;
    setCustomName(nameDraft.trim());
    setNameDraft(null);
  };

  return (
    <Card variant="outlined" sx={{ p: 0 }}>
      <CardContent sx={{ px: 2, py: 1.5, "&:last-child": { pb: 1.5 } }}>
        <Stack direction="row" spacing={2} alignItems="center">
          <Box
            aria-hidden
            sx={{
              width: 36,
              height: 36,
              flexShrink: 0,
              borderRadius: 1,
              display: "grid",
              placeItems: "center",
              color: "primary.main",
              bgcolor: (theme) => alpha(theme.palette.primary.main, 0.12),
            }}
          >
            <Waypoints size={18} />
          </Box>
          <Box sx={{ flex: 1, minWidth: 0 }}>
            <Typography
              component="label"
              htmlFor="route-through-gateway"
              variant="body1"
              fontWeight={600}
              sx={{ display: "block", cursor: "pointer" }}
            >
              Route through AI Gateway
            </Typography>
            <Typography variant="body2" color="text.secondary">
              Serve this server through the AI Gateway, so agents connect with gateway keys and
              every call goes through its policies, rate limits and usage tracking.
            </Typography>
          </Box>
          <Switch
            disabled={busy}
            checked={enabled}
            onChange={(_, on) => setEnabled(on)}
            id="route-through-gateway"
          />
        </Stack>
        {enabled && (
          <Stack spacing={2.5} sx={{ mt: 2.5 }}>
            <Divider />
            <Card variant="outlined" sx={{ p: 0 }}>
              <CardContent sx={{ px: 2, py: 1.5, "&:last-child": { pb: 1.5 } }}>
                <Stack spacing={0.75}>
                  <Stack direction="row" spacing={1.5} alignItems="center">
                    <Typography variant="body2" fontWeight={500} sx={{ flexShrink: 0 }}>
                      MCP proxy name
                    </Typography>
                    {nameDraft === null ? (
                      <Stack direction="row" spacing={0.5} alignItems="center" sx={{ minWidth: 0 }}>
                        <Box
                          component="code"
                          sx={{
                            px: 1,
                            py: 0.25,
                            borderRadius: 0.5,
                            bgcolor: "action.hover",
                            fontFamily: "monospace",
                            fontSize: 13,
                            fontWeight: 600,
                            overflow: "hidden",
                            textOverflow: "ellipsis",
                            whiteSpace: "nowrap",
                          }}
                        >
                          {proxyName || "Enter a server name first"}
                        </Box>
                        <IconButton
                          size="small"
                          color="primary"
                          aria-label="Edit MCP proxy name"
                          disabled={busy}
                          onClick={() => setNameDraft(proxyName)}
                        >
                          <Pencil size={16} />
                        </IconButton>
                      </Stack>
                    ) : (
                      <Stack direction="row" spacing={0.5} alignItems="flex-start" sx={{ flex: 1 }}>
                        <Box sx={{ flex: 1, maxWidth: 360 }}>
                          <TextInput
                            autoFocus
                            slotProps={{ htmlInput: { "aria-label": "MCP proxy name" } }}
                            placeholder="e.g. GitHub MCP Proxy"
                            maxLength={INPUT_LIMITS.NAME}
                            hideCharacterCount
                            value={nameDraft}
                            onChange={(e) => setNameDraft(e.target.value)}
                            onKeyDown={(e) => {
                              if (e.key === "Enter") {
                                e.preventDefault();
                                saveName();
                              } else if (e.key === "Escape") {
                                setNameDraft(null);
                              }
                            }}
                            error={!toHandle(nameDraft)}
                            helperText={!toHandle(nameDraft) ? "Enter a name" : undefined}
                          />
                        </Box>
                        <IconButton
                          color="primary"
                          aria-label="Save MCP proxy name"
                          disabled={busy || !toHandle(nameDraft)}
                          onClick={saveName}
                        >
                          <Check size={18} />
                        </IconButton>
                        <IconButton aria-label="Cancel renaming" onClick={() => setNameDraft(null)}>
                          <X size={18} />
                        </IconButton>
                      </Stack>
                    )}
                  </Stack>
                  <Typography variant="caption" color="text.secondary">
                    {proxyHandle && (
                      <>
                        Identifier: <Box component="code">{proxyHandle}</Box> (made unique if taken)
                      </>
                    )}
                  </Typography>
                  {proxiesFailed ? (
                    <Alert
                      severity="error"
                      action={
                        <Button color="inherit" size="small" onClick={() => void refetchProxies()}>
                          Retry
                        </Button>
                      }
                    >
                      Couldn&apos;t check existing MCP proxies, so the name can&apos;t be confirmed.
                    </Alert>
                  ) : (
                    !proxiesLoaded && (
                      <Stack direction="row" spacing={1} alignItems="center">
                        <CircularProgress size={12} aria-label="Checking existing MCP proxies" />
                        <Typography variant="caption" color="text.secondary">
                          Checking existing MCP proxies…
                        </Typography>
                      </Stack>
                    )
                  )}
                </Stack>
              </CardContent>
            </Card>
            <Stack spacing={1.5}>
              <Typography variant="subtitle2">Environments and gateways</Typography>
              <Typography variant="body2" color="text.secondary">
                {environments.length > 1
                  ? "Add an endpoint and choose the environments and gateways that serve it."
                  : "Add an endpoint: the gateway that serves this server."}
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
                emptyStateText="No endpoints added yet."
                disabled={busy}
                maxEndpoints={1}
              />
            </Stack>
          </Stack>
        )}
      </CardContent>
    </Card>
  );
}

export default RouteThroughGatewayPanel;
