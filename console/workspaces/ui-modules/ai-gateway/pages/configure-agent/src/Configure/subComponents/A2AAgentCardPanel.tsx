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
import { Alert, Box, Button, Chip, CircularProgress, Divider, Stack, Typography } from "@wso2/oxygen-ui";
import { Bot, FileText, RefreshCw, Trash } from "@wso2/oxygen-ui-icons-react";
import {
  useDeleteAgentCardSource,
  useGetA2AProxy,
  useGetAgentCard,
  useIsSavingA2AProxy,
  useRefreshAgentCard,
} from "@agent-management-platform/api-client";
import {
  CommandBlock,
  formatRelativeTime,
  monospaceInputSx,
  useConfirmationDialog,
} from "@agent-management-platform/shared-component";
import { TextInput } from "@agent-management-platform/views";
import type { AgentCardStatus } from "@agent-management-platform/types";
import { useFeatureAccess } from "@agent-management-platform/feature-management";
import { A2ASectionHeader } from "./A2ASectionHeader";
import { hasStoredSecret } from "./a2aProxyDraft";
import { AgentCardSourceForm } from "./AgentCardSourceForm";
import { AgentCardUrlField } from "./AgentCardUrlField";
import { A2AProxyUnknown, EnvA2AProxySection } from "./EnvA2AProxySection";

interface A2AAgentCardPanelProps {
  orgId: string;
  projectId: string;
  agentId: string;
  envId: string;
  external: boolean;
}

const STATUS_CHIP: Record<AgentCardStatus, { label: string; color: "warning" | "success" | "error" }> = {
  pending: { label: "Pending", color: "warning" },
  fetched: { label: "Fetched", color: "success" },
  failed: { label: "Failed", color: "error" },
};

type Json = Record<string, unknown>;

const isObject = (v: unknown): v is Json => typeof v === "object" && v !== null && !Array.isArray(v);
const asString = (v: unknown): string | undefined => (typeof v === "string" && v !== "" ? v : undefined);
const objectsIn = (v: unknown): Json[] => (Array.isArray(v) ? v.filter(isObject) : []);
const stringsIn = (v: unknown): string[] => (Array.isArray(v) ? v.filter((x): x is string => typeof x === "string") : []);

/** Stored A2A agent card for one environment, with its source controls. */
export function A2AAgentCardPanel({
  orgId, projectId, agentId, envId, external,
}: A2AAgentCardPanelProps) {
  const params = { orgName: orgId, projName: projectId, agentName: agentId, envId };
  // Reading the proxy needs its own scope; without it the routing is shown as hidden, not failed.
  const canReadProxy = useFeatureAccess("a2a_proxy_read");
  const { data: proxyData, isError: proxyIsError } =
    useGetA2AProxy(params, { enabled: !!external && canReadProxy });
  const proxyIsDirect = proxyData === null;
  const proxy = proxyData ?? undefined;
  const proxySaving = useIsSavingA2AProxy(params);
  // A failed background refetch keeps the last known routing on screen.
  const proxyKnown = proxyData !== undefined;
  const proxyFailed = proxy?.status?.state === "FAILED";
  const { data, isLoading, isError } = useGetAgentCard(params, { poll: !proxyFailed });
  const { mutate: refresh, isPending: isRefreshing } = useRefreshAgentCard();
  const { mutate: removeSource, isPending: isRemoving } = useDeleteAgentCardSource();
  const { addConfirmation } = useConfirmationDialog();
  // Card-source writes need agent update and deploy; on a proxied agent, the proxy scope too.
  const canWrite = useFeatureAccess("agent_deploy_settings_update");
  const canCreateProxy = useFeatureAccess("a2a_proxy_create");
  const canUpdateProxy = useFeatureAccess("a2a_proxy_update");
  const canDeleteProxy = useFeatureAccess("a2a_proxy_delete");
  const [showJson, setShowJson] = useState(false);
  const [editingUrl, setEditingUrl] = useState(false);

  const noSource = data === null;
  const card = data ?? undefined;
  // A failed gateway deploy parks the card, so "Pending" would never clear; the alert says why.
  const parkedBehindFailedPublish = proxyFailed && card?.status === "pending";
  // Card content is third-party: read it as untyped JSON.
  const cardJson: Json = isObject(card?.card) ? card.card : {};
  const cardName = asString(cardJson.name);
  const cardDescription = asString(cardJson.description);
  const version = asString(cardJson.version)?.replace(/^v/i, "");
  const interfaces = objectsIn(cardJson.supportedInterfaces);
  const skills = objectsIn(cardJson.skills);
  const sourceUrl = card?.sourceUrl;
  const showUrlForm = canWrite && external && noSource;
  const secretPinsOrigin = hasStoredSecret(proxy);
  // Unknown routing may be proxied, so only a known-direct agent skips the proxy scopes.
  const canEditUrl = canWrite && external && (proxyIsDirect || canUpdateProxy);
  const canRemove = canWrite && external && !!sourceUrl && (proxyIsDirect || canDeleteProxy);

  const confirmRemove = () => addConfirmation({
    analytics: { entity: "agent-card-source", action: "remove" },
    title: "Remove agent card URL",
    description: proxy
      ? "The stored agent card for this environment will be removed, and the agent will stop being routed "
        + "through the gateway. You can register a URL again later."
      : "The stored agent card for this environment will be removed. You can register a URL again later.",
    confirmButtonText: "Remove",
    confirmButtonColor: "error",
    confirmButtonIcon: <Trash size={16} />,
    onConfirm: () => removeSource(params),
  });

  const editing = canEditUrl && editingUrl;
  const canRefetch = canWrite && !(noSource && external);
  const showStatus = card && card.status !== "fetched" && !parkedBehindFailedPublish;
  const cardDescriptionLine = noSource
    ? external
      ? "No agent card URL is registered for this environment. "
        + "Register one to serve this agent over A2A."
      : "No agent card has been fetched for this environment yet."
    : card?.fetchedAt
      ? `Fetched ${formatRelativeTime(card.fetchedAt)}`
      : "Tells A2A clients what this agent can do and how to reach it.";

  return (
    <Stack spacing={3} divider={<Divider />}>
      <Stack spacing={2.5}>
        <A2ASectionHeader
          icon={<FileText size={20} />}
          selected={card?.status === "fetched"}
          title="Agent card"
          description={cardDescriptionLine}
          status={showStatus && (
            <Chip
              variant="outlined"
              size="small"
              label={STATUS_CHIP[card.status].label}
              color={STATUS_CHIP[card.status].color}
            />
          )}
          actions={
            <>
              {/* With a URL, refetching is in its field. */}
              {canRefetch && !sourceUrl && (
                <Button
                  size="small"
                  variant="outlined"
                  startIcon={
                    isRefreshing ? <CircularProgress size={14} /> : <RefreshCw size={14} />
                  }
                  disabled={isRefreshing}
                  onClick={() => refresh(params)}
                >
                  Refetch
                </Button>
              )}
              {canRemove && (
                <Button
                  size="small"
                  variant="outlined"
                  color="error"
                  startIcon={<Trash size={14} />}
                  disabled={isRemoving}
                  onClick={confirmRemove}
                >
                  Remove
                </Button>
              )}
            </>
          }
        />
        {isLoading && <CircularProgress size={20} aria-label="Loading the agent card" />}
        {isError && !noSource && (
          <Alert severity="error">Unable to load the agent card. Try again later.</Alert>
        )}
        {card?.status === "failed" && card.lastError && (
          <Alert severity="error">Fetch failed: {card.lastError}</Alert>
        )}
        {card?.status === "pending" && card.lastError && !parkedBehindFailedPublish && (
          <Alert severity="warning">Last fetch failed, retrying: {card.lastError}</Alert>
        )}
        {sourceUrl && !editing && (
          <AgentCardUrlField
            url={sourceUrl}
            onRefetch={canRefetch ? () => refresh(params) : undefined}
            isRefetching={isRefreshing}
            onEdit={canEditUrl ? () => setEditingUrl(true) : undefined}
          />
        )}
        {sourceUrl && editing && (
          <AgentCardSourceForm
            params={params}
            currentUrl={sourceUrl}
            keepOrigin={secretPinsOrigin}
            routed={!!proxy}
            onDone={() => setEditingUrl(false)}
          />
        )}
        {showUrlForm && (
          <AgentCardSourceForm
            params={params}
            currentUrl={sourceUrl}
            offerRouting={proxyIsDirect && canCreateProxy}
          />
        )}
      </Stack>
      {external && (sourceUrl || showUrlForm) && !proxyKnown && (
        <A2AProxyUnknown failed={proxyIsError} hidden={!canReadProxy} />
      )}
      {external && sourceUrl && proxyKnown && (
        <EnvA2AProxySection
          params={params}
          cardUrl={sourceUrl}
          proxy={proxy}
          saving={proxySaving}
        />
      )}
      {card?.card && (
        <Stack spacing={3}>
          <A2ASectionHeader
            icon={<Bot size={20} />}
            title={cardName ?? "Unnamed agent"}
            description={cardDescription}
            status={version && <Chip size="small" variant="outlined" label={`v${version}`} />}
            actions={
              <Button size="small" variant="outlined" onClick={() => setShowJson((v) => !v)}>
                {showJson ? "Hide JSON" : "View JSON"}
              </Button>
            }
          />
          {showJson && (
            <CommandBlock display={JSON.stringify(card.card, null, 2)} language="json" copyLabel="agent card JSON" analyticsId="agent-card-json" />
          )}
          {interfaces.length > 0 && (
            <Stack spacing={1}>
              <Typography variant="subtitle2">Interfaces</Typography>
              {interfaces.map((iface, i) => {
                const url = asString(iface.url);
                const binding = asString(iface.protocolBinding);
                return (
                  <Box key={`${i}-${url ?? ""}`} display="flex" gap={1.5} alignItems="center">
                    {binding && <Chip size="small" variant="outlined" label={binding} sx={{ minWidth: 96 }} />}
                    <TextInput
                      value={url ?? ""}
                      fullWidth
                      copyable
                      copyTooltipText="Copy URL"
                      size="small"
                      slotProps={{ input: { readOnly: true } }}
                      sx={monospaceInputSx}
                    />
                  </Box>
                );
              })}
            </Stack>
          )}
          {skills.length > 0 && (
            <Stack spacing={1.5}>
              <Typography variant="subtitle2">Skills</Typography>
              {skills.map((skill, i) => {
                const name = asString(skill.name);
                const description = asString(skill.description);
                const tags = stringsIn(skill.tags);
                return (
                  <Box
                    key={`${i}-${asString(skill.id) ?? name ?? ""}`}
                    sx={{ p: 2, border: 1, borderColor: "divider", borderRadius: 1 }}
                  >
                    <Typography variant="subtitle2">{name}</Typography>
                    {description && (
                      <Typography variant="body2" color="text.secondary" sx={{ mt: 0.5 }}>{description}</Typography>
                    )}
                    {tags.length > 0 && (
                      <Box display="flex" gap={0.75} flexWrap="wrap" sx={{ mt: 1.5 }}>
                        {tags.map((tag, j) => <Chip key={`${j}-${tag}`} size="small" variant="outlined" label={tag} />)}
                      </Box>
                    )}
                  </Box>
                );
              })}
            </Stack>
          )}
        </Stack>
      )}
    </Stack>
  );
}
