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
import { Alert, Box, Button, Chip, Stack } from "@wso2/oxygen-ui";
import { ShieldCheck, Trash } from "@wso2/oxygen-ui-icons-react";
import { useDeleteA2AProxy, useRefreshA2AProxy, useSetA2AProxy } from "@agent-management-platform/api-client";
import { monospaceInputSx, useConfirmationDialog } from "@agent-management-platform/shared-component";
import { a2aProxyAuthHeader, type A2AProxy, type A2AProxyStatus, type AgentCardPathParams } from "@agent-management-platform/types";
import { useFeatureAccess } from "@agent-management-platform/feature-management";
import { TextInput } from "@agent-management-platform/views";
import { A2AProxyFields, RoutingHeader } from "./A2AProxyFields";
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
  DEPLOYING: { label: "Deploying", color: "warning" },
  DEPLOYED: { label: "Deployed", color: "success" },
  UNDEPLOYING: { label: "Undeploying", color: "warning" },
  UNDEPLOYED: { label: "Not deployed", color: "default" },
  FAILED: { label: "Failed", color: "error" },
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
  return (
    <Stack spacing={2}>
      <RoutingHeader enabled={false} />
      <Alert severity={failed && !hidden ? "error" : "info"}>
        {hidden
          ? "Your role can't view gateway routing."
          : failed
            ? "Couldn't load gateway routing."
            : "Loading gateway routing…"}
      </Alert>
    </Stack>
  );
}

/** The proxied environment's gateway URL once deployed, otherwise why it isn't deployed yet. */
function ProxyDetail({ proxy }: { proxy: A2AProxy }) {
  const { state, reason, gatewayUrl = "" } = proxy.status ?? {};
  if (!gatewayUrl) {
    return <Alert severity="info">No ingress gateway is mapped to this environment.</Alert>;
  }
  if (state === "DEPLOYED") {
    return (
      <TextInput
        label="Gateway URL"
        size="small"
        fullWidth
        value={gatewayUrl}
        copyable
        copyTooltipText="Copy gateway URL"
        slotProps={{ input: { readOnly: true } }}
        sx={monospaceInputSx}
      />
    );
  }
  if (state === "FAILED" || !reason) {
    return null;
  }
  return state === "DEPLOYING"
    ? <Alert severity="warning">Waiting to deploy: {reason}</Alert>
    : <Alert severity="info">{reason}</Alert>;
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
      message: `Serving the previous configuration. The last update failed: ${reason}`,
    };
  }
  return null;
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
    <Stack spacing={2.5}>
      <RoutingHeader
        enabled={draft.enabled}
        onToggle={canEdit ? (enabled) => setDraft((d) => ({ ...d, enabled })) : undefined}
        disabled={busy}
        status={proxyState && (
          <Chip size="small" variant="outlined" label={PROXY_CHIP[proxyState].label} color={PROXY_CHIP[proxyState].color} />
        )}
        actions={canEditSecurity && proxy && (
          <Button size="small" variant="outlined" startIcon={<ShieldCheck size={14} />} onClick={() => setSecurityOpen(true)}>
            Security settings
          </Button>
        )}
      />
      {proxyProblem && (
        <Alert
          severity={proxyProblem.severity}
          action={
            canUpdate && (
              <Button size="small" color="inherit" disabled={isRepublishing} onClick={() => republish(params)}>Retry</Button>
            )
          }
        >
          {proxyProblem.message}
        </Alert>
      )}
      {proxy && <ProxyDetail proxy={proxy} />}
      {canEdit && draft.enabled && (
        <Box sx={{ maxWidth: { lg: "66%" } }}>
          <A2AProxyFields
            draft={draft}
            onChange={setDraft}
            hasStoredSecret={hasStoredSecret(proxy)}
            error={error}
            disabled={busy}
          />
        </Box>
      )}
      {canEdit && (
        <Box>
          <Button variant="contained" disabled={!canSave} onClick={save}>Save</Button>
        </Box>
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
    </Stack>
  );
}
