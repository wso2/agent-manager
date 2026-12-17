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
import { Alert, Box, Button, Divider, Stack } from "@wso2/oxygen-ui";
import { useSetA2AProxy, useSetAgentCardSource } from "@agent-management-platform/api-client";
import { INPUT_LIMITS, type AgentCardPathParams } from "@agent-management-platform/types";
import { validateEndpointUrl } from "@agent-management-platform/shared-component";
import { TextInput } from "@agent-management-platform/views";
import { A2AProxyFields, RoutingHeader } from "./A2AProxyFields";
import { draftFromProxy, KEEP_ORIGIN_HINT, originOf, proxyRequestOf, upstreamAuthError } from "./a2aProxyDraft";

interface AgentCardSourceFormProps {
  params: AgentCardPathParams;
  currentUrl?: string;
  /** Called after a successful save or on cancel; the form offers Cancel when it is set. */
  onDone?: () => void;
  /** Offers gateway routing with the new URL; only once the environment is known to be direct. */
  offerRouting?: boolean;
  /** The agent is already routed through the gateway, which needs the URL. */
  routed?: boolean;
  /** A stored upstream secret pins the card to the origin of currentUrl. */
  keepOrigin?: boolean;
}

const INVALID_HINT = "Enter a public http(s) URL";
const ROUTING_NEEDS_URL = "Enter the agent card URL to route this agent through the gateway";

// useApiMutation already shows the failure in a snackbar.
const alreadyReported = () => undefined;

/** Card URL for an external agent in one environment. */
export function AgentCardSourceForm({
  params, currentUrl, onDone, offerRouting = false, routed = false, keepOrigin = false,
}: AgentCardSourceFormProps) {
  const [url, setUrl] = useState(currentUrl ?? "");
  const { mutateAsync: saveSource, isPending: isSaving } = useSetAgentCardSource();
  const { mutateAsync: saveProxy, isPending: isRouting } = useSetA2AProxy();
  const [proxyDraft, setProxyDraft] = useState(() => draftFromProxy(undefined));
  const routes = offerRouting && proxyDraft.enabled;

  const trimmed = url.trim();
  const proxyError = routes ? upstreamAuthError(proxyDraft, undefined, trimmed) : null;
  const invalid = trimmed !== "" && validateEndpointUrl(trimmed) !== null;
  const leavesOrigin =
    keepOrigin && trimmed !== "" && !invalid && originOf(trimmed) !== originOf(currentUrl ?? "");
  const missing = trimmed === "" && (routes || routed);
  const urlError = missing
    ? ROUTING_NEEDS_URL
    : invalid
      ? INVALID_HINT
      : leavesOrigin
        ? "Keep the same scheme, host and port"
        : undefined;
  const busy = isSaving || isRouting;
  const canSave =
    !!trimmed && !invalid && !leavesOrigin && trimmed !== currentUrl && !busy && !proxyError;
  // Awaited rather than chained on mutate callbacks: saving the URL unmounts this form.
  const submit = async () => {
    if (!canSave) return;
    const sourceSaved = await saveSource({ params, body: { url: trimmed }, routingFollows: routes })
      .then(() => true, () => false);
    if (!sourceSaved) return;
    onDone?.();
    // The URL stays saved if routing fails; the environment is then left direct.
    if (routes) {
      await saveProxy({ params, body: proxyRequestOf(proxyDraft), create: true })
        .catch(alreadyReported);
    }
  };

  return (
    <Stack
      component="form"
      spacing={2.5}
      onSubmit={(e: React.FormEvent) => {
        e.preventDefault();
        void submit();
      }}
      onKeyDown={(e: React.KeyboardEvent) => {
        if (e.key === "Escape") onDone?.();
      }}
    >
      {keepOrigin && <Alert severity="info">{KEEP_ORIGIN_HINT}</Alert>}
      {/* Editing keeps the width of the field it replaces. */}
      <Box sx={onDone ? undefined : { maxWidth: { lg: "66%" } }}>
        <TextInput
          label="Agent card URL"
          placeholder="e.g. https://agent.example.com/.well-known/agent-card.json"
          size="small"
          autoFocus={!!onDone}
          value={url}
          onChange={(e: React.ChangeEvent<HTMLInputElement>) => setUrl(e.target.value)}
          error={!!urlError}
          helperText={urlError}
          maxLength={INPUT_LIMITS.URL}
          hideCharacterCount
          fullWidth
        />
      </Box>
      {offerRouting && (
        <>
          <Divider />
          <RoutingHeader
            enabled={proxyDraft.enabled}
            onToggle={(enabled) => setProxyDraft((d) => ({ ...d, enabled }))}
            disabled={busy}
          />
          {proxyDraft.enabled && (
            <Box sx={{ maxWidth: { lg: "66%" } }}>
              <A2AProxyFields
                draft={proxyDraft}
                onChange={setProxyDraft}
                hasStoredSecret={false}
                error={proxyError}
                disabled={busy}
              />
            </Box>
          )}
        </>
      )}
      <Stack direction="row" spacing={1}>
        {onDone && <Button variant="text" onClick={onDone}>Cancel</Button>}
        {/* While editing, the routing section below has the card's contained Save. */}
        <Button type="submit" variant={onDone ? "outlined" : "contained"} disabled={!canSave}>
          {onDone ? "Save URL" : "Save"}
        </Button>
      </Stack>
    </Stack>
  );
}
