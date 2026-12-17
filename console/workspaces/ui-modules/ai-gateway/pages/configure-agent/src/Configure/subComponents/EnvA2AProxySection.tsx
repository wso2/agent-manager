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

import { lazy, Suspense, useEffect, useState } from "react";
import { Alert, Box, Button, Chip, IconButton, Tooltip, Typography } from "@wso2/oxygen-ui";
import { Copy, ShieldCheck, Trash } from "@wso2/oxygen-ui-icons-react";
import { useDeleteA2AProxy, useRefreshA2AProxy, useSetA2AProxy } from "@agent-management-platform/api-client";
import { copyToClipboard, useConfirmationDialog } from "@agent-management-platform/shared-component";
import { a2aProxyAuthHeader, type A2AProxy, type A2AProxyStatus, type AgentCardPathParams } from "@agent-management-platform/types";
import { useFeatureAccess } from "@agent-management-platform/feature-management";
import { A2AProxyFields } from "./A2AProxyFields";
import {
  draftChanged,
  draftFromProxy,
  dropsStoredSecret,
  hasStoredSecret,
  proxyRequestOf,
  upstreamAuthError,
} from "./a2aProxyDraft";

const ProxySecurityDrawer = lazy(() =>
  import("./ProxySecurityDrawer").then((m) => ({ default: m.ProxySecurityDrawer })),
);

type ChipColor = "default" | "warning" | "success" | "error";

const PROXY_CHIP: Record<A2AProxyStatus, { label: string; color: ChipColor }> = {
  DEPLOYING: { label: "Deploying to gateway", color: "warning" },
  DEPLOYED: { label: "Routed through gateway", color: "success" },
  UNDEPLOYING: { label: "Removing from gateway", color: "warning" },
  UNDEPLOYED: { label: "Not on gateway", color: "default" },
  FAILED: { label: "Gateway deploy failed", color: "error" },
};

interface EnvA2AProxySectionProps {
  params: AgentCardPathParams;
  /** The registered card URL, which a new upstream secret requires to be https. */
  cardUrl: string;
  /** Undefined while the environment is direct; render only once that is known. */
  proxy?: A2AProxy;
  /** A routing save for this environment is in flight, from this section or another form. */
  saving?: boolean;
}

/** Stands in for the routing controls until the environment's routing is known. */
export function A2AProxyUnknown({ failed, hidden = false }: { failed: boolean; hidden?: boolean }) {
  if (hidden) {
    return (
      <Typography variant="body2" color="text.secondary" sx={{ mb: 2 }}>
        Your role can&apos;t view gateway routing.
      </Typography>
    );
  }
  return failed ? (
    <Typography variant="body2" color="error" sx={{ mb: 2 }}>Couldn&apos;t load gateway routing.</Typography>
  ) : (
    <Typography variant="body2" color="text.secondary" sx={{ mb: 2 }}>Loading gateway routing…</Typography>
  );
}

/** The proxied environment's gateway URL once deployed, otherwise why it isn't deployed yet. */
function ProxyDetail({ proxy }: { proxy: A2AProxy }) {
  const { state, reason, gatewayUrl = "" } = proxy.status ?? {};
  if (state === "DEPLOYED" || !gatewayUrl) {
    return <GatewayUrl url={gatewayUrl} />;
  }
  if (state === "FAILED" || !reason) {
    return null;
  }
  return (
    <Typography variant="body2" color="text.secondary" sx={{ mb: 1 }}>{reason}</Typography>
  );
}

type ProxyProblem = { severity: "error" | "warning"; message: string };

/** What to flag: a failed deploy, or a deployed proxy whose latest update was given up on. */
function proxyProblemOf(proxy?: A2AProxy): ProxyProblem | null {
  const { state, reason } = proxy?.status ?? {};
  if (state === "FAILED") {
    return { severity: "error", message: reason || "The gateway deploy failed." };
  }
  if (state === "DEPLOYED" && reason) {
    return {
      severity: "warning",
      message: `serving the previous configuration — last update failed: ${reason}`,
    };
  }
  return null;
}

function GatewayUrl({ url }: { url: string }) {
  const [copied, setCopied] = useState(false);

  if (!url) {
    return (
      <Typography variant="body2" color="text.secondary" sx={{ mb: 1 }}>
        No ingress gateway is mapped to this environment.
      </Typography>
    );
  }

  const copy = () => void copyToClipboard(url).then((succeeded) => {
    if (!succeeded) return;
    setCopied(true);
    setTimeout(() => setCopied(false), 2000);
  });

  return (
    <Box display="flex" alignItems="center" gap={0.5} sx={{ mb: 1, minWidth: 0 }}>
      <Typography variant="body2" sx={{ fontFamily: "monospace", wordBreak: "break-all" }}>{url}</Typography>
      <Tooltip title={copied ? "Copied!" : "Copy gateway URL"}>
        <IconButton size="small" onClick={copy} aria-label="Copy gateway URL">
          <Copy size={14} />
        </IconButton>
      </Tooltip>
    </Box>
  );
}

/** Gateway routing for one environment of an external agent that has a registered card URL. */
export function EnvA2AProxySection({
  params, cardUrl, proxy, saving = false,
}: EnvA2AProxySectionProps) {
  const [draft, setDraft] = useState(() => draftFromProxy(proxy));
  const [securityOpen, setSecurityOpen] = useState(false);
  const { mutate: saveProxy, isPending: isSaving } = useSetA2AProxy();
  const { mutate: removeProxy, isPending: isRemoving } = useDeleteA2AProxy();
  const { mutate: republish, isPending: isRepublishing } = useRefreshA2AProxy();
  const { addConfirmation } = useConfirmationDialog();
  // The security drawer saves deploy settings.
  const canEditSecurity = useFeatureAccess("agent_deploy_settings_update");
  const canCreate = useFeatureAccess("a2a_proxy_create");
  const canUpdate = useFeatureAccess("a2a_proxy_update");
  const canDelete = useFeatureAccess("a2a_proxy_delete");
  const proxied = !!proxy;
  const proxyProblem = proxyProblemOf(proxy);
  const proxyState = proxy?.status?.state;
  // The fields show when any saving action is allowed; Save checks the one the draft asks for.
  const canEdit = proxy ? canUpdate || canDelete : canCreate;
  const savedHeader = a2aProxyAuthHeader(proxy);

  // Re-seed when the saved routing changes, not on every status poll, so typing is not overwritten.
  // eslint-disable-next-line react-hooks/exhaustive-deps
  useEffect(() => setDraft(draftFromProxy(proxy)), [proxied, savedHeader]);

  const error = upstreamAuthError(draft, proxy, cardUrl);
  const busy = isSaving || isRemoving || saving;
  // Saving creates, updates or (routing off) deletes the proxy: each needs its own permission.
  const actionAllowed = !proxy ? canCreate : draft.enabled ? canUpdate : canDelete;
  const canSave = draftChanged(draft, proxy) && !error && !busy && actionAllowed;

  // The secret is write-only: once saved it is forgotten here, so the field cannot resubmit it.
  const submitDraft = () => saveProxy(
    { params, body: proxyRequestOf(draft, proxy), create: !proxy },
    {
      onSuccess: () => setDraft((d) => (
        { ...d, value: "", secret: d.header.trim() ? "keep" : "replace" }
      )),
    },
  );

  const save = () => {
    if (!canSave) return;
    if (draft.enabled && !dropsStoredSecret(draft, proxy)) {
      submitDraft();
      return;
    }
    addConfirmation(draft.enabled
      ? {
          analytics: { entity: "a2a-proxy", action: "clear-upstream-secret" },
          title: "Remove the stored upstream value?",
          description: "The gateway stops sending the header to the agent, and the value cannot be recovered.",
          confirmButtonText: "Remove value",
          confirmButtonColor: "error",
          confirmButtonIcon: <Trash size={16} />,
          onConfirm: submitDraft,
        }
      : {
          analytics: { entity: "a2a-proxy", action: "disable" },
          title: "Stop routing through the gateway?",
          description: "Callers need the agent's own address again, gateway API keys and CORS stop applying, and any stored upstream value is removed.",
          confirmButtonText: "Stop routing",
          confirmButtonColor: "error",
          confirmButtonIcon: <Trash size={16} />,
          onConfirm: () => removeProxy(params),
        });
  };

  return (
    <Box sx={{ mb: 2 }}>
      <Box display="flex" alignItems="center" gap={1} sx={{ mb: 1 }}>
        <Typography variant="overline" color="text.secondary">Gateway routing</Typography>
        {proxyState && (
          <Chip size="small" variant="outlined" label={PROXY_CHIP[proxyState].label} color={PROXY_CHIP[proxyState].color} />
        )}
        {canEditSecurity && proxy && (
          <Button size="small" variant="text" startIcon={<ShieldCheck size={14} />} onClick={() => setSecurityOpen(true)}>
            Security settings
          </Button>
        )}
      </Box>
      {proxy && <ProxyDetail proxy={proxy} />}
      {proxyProblem && (
        <Alert
          severity={proxyProblem.severity}
          sx={{ mb: 1 }}
          action={
            canUpdate && (
              <Button size="small" color="inherit" disabled={isRepublishing} onClick={() => republish(params)}>Retry</Button>
            )
          }
        >
          {proxyProblem.message}
        </Alert>
      )}
      {canEdit && (
        <>
          <A2AProxyFields
            draft={draft}
            onChange={setDraft}
            hasStoredSecret={hasStoredSecret(proxy)}
            error={error}
            disabled={busy}
          />
          <Box display="flex" justifyContent="flex-end" sx={{ mt: 1 }}>
            <Button size="small" variant="contained" disabled={!canSave} onClick={save}>Save</Button>
          </Box>
        </>
      )}
      {canEditSecurity && proxy && securityOpen && (
        <Suspense fallback={null}>
          <ProxySecurityDrawer
            open
            onClose={() => setSecurityOpen(false)}
            orgName={params.orgName ?? ""}
            projName={params.projName ?? ""}
            agentName={params.agentName ?? ""}
            environment={params.envId ?? ""}
          />
        </Suspense>
      )}
    </Box>
  );
}
