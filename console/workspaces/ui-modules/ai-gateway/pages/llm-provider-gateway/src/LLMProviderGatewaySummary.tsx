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

// The gateway's part of an LLM provider's Overview: where the gateway serves it, how callers
// reach it, and keys to call it with. A panel at the Overview's mount point
// (PLUGIN_MOUNT_POINTS.llmProviderOverview), so it is simply absent while the gateway is off.
import { useCallback, useMemo, useState } from "react";
import {
  InvokeEndpoints,
  type InvokeEndpoint,
} from "@agent-management-platform/shared-component";
import {
  useCreateLLMProviderAPIKey,
  useListGateways,
  useListLLMDeployments,
  useRotateLLMProviderAPIKey,
} from "@agent-management-platform/api-client";
import {
  Card,
  Chip,
  Grid,
  Link,
  Skeleton,
  Stack,
  Tooltip,
  Typography,
  useTheme,
} from "@wso2/oxygen-ui";
import type { LLMProviderTabProps } from "@agent-management-platform/types";
import { useFeatureAccess } from "@agent-management-platform/feature-management";
import { useProviderWithGatewayConfig } from "./useProviderWithGatewayConfig";
import {
  pendingStatusChip,
  requestedGatewayStatuses,
} from "./subComponents/gatewayDeploymentStatus";


function buildInvokeUrl(vhost: string, context: string): string {
  const base = vhost.startsWith("http") ? vhost : `https://${vhost}`;
  const path = context.startsWith("/") ? context : `/${context}`;
  return `${base.replace(/\/$/, "")}${path}`;
}

export function LLMProviderGatewaySummary({
  orgName,
  providerId,
  onSelectTab,
}: LLMProviderTabProps) {
  const theme = useTheme();
  const canManageKeys = useFeatureAccess("llm_provider_api_key_manage");
  const { providerData } = useProviderWithGatewayConfig(orgName, providerId);
  const onGoToDeploymentTab = onSelectTab ? () => onSelectTab("deployment") : undefined;

  const { data: deploymentsData, isLoading: isLoadingDeployments } =
    useListLLMDeployments({
      orgName: orgName ?? "",
      providerId: providerId ?? "",
    });
  const { data: gatewaysData, isLoading: isLoadingGateways } = useListGateways(
    { orgName: orgName ?? "" },
    { limit: 500 },
  );

  // Keyed by gateway handle (what providerData.gateways holds); the gateway
  // list maps each deployment row's gateway UUID to its handle. Undefined
  // while the deployments list is unavailable: the chips then show placement
  // only, with no status.
  const gatewayStatuses = useMemo(
    () =>
      Array.isArray(deploymentsData)
        ? requestedGatewayStatuses(
            deploymentsData,
            providerData?.gateways ?? [],
            gatewaysData?.gateways ?? [],
          )
        : undefined,
    [deploymentsData, providerData?.gateways, gatewaysData],
  );

  // The gateway serves a provider without a context at the root.
  const context = providerData?.context || "/";
  const endpoints = useMemo<InvokeEndpoint[]>(() => {
    if (!providerData || !orgName || !providerId) return [];
    const gateways = gatewaysData?.gateways ?? [];
    return gateways
      .filter((g) => gatewayStatuses?.get(g.name)?.status === "DEPLOYED")
      .map((g) => ({
        gatewayId: g.uuid,
        url: buildInvokeUrl(g.vhost, context),
        displayName: g.displayName,
        name: g.name,
        environment: g.environments?.[0],
      }));
  }, [
    providerData,
    context,
    gatewayStatuses,
    gatewaysData,
    orgName,
    providerId,
  ]);

  const deployedPlacement = useMemo(() => {
    // providerData.gateways holds gateway handles (metadata.name).
    const deployedHandles = new Set(providerData?.gateways ?? []);
    const allGateways = gatewaysData?.gateways ?? [];
    const knownHandles = new Set(allGateways.map((g) => g.name));
    const environmentChips = new Map<
      string,
      { label: string; color: "success" | "info" | "warning"; reason?: string }
    >();
    // A deployed handle absent from the fetched gateway list (deleted gateway,
    // truncated page) still gets a chip rather than vanishing from the card.
    const unmappedGateways = [...deployedHandles].filter(
      (handle) => !knownHandles.has(handle),
    );
    allGateways.forEach((g) => {
      if (!deployedHandles.has(g.name)) return;
      const environments = g.environments ?? [];
      if (environments.length === 0) {
        unmappedGateways.push(g.name);
        return;
      }
      const status = gatewayStatuses?.get(g.name);
      const pending = status && pendingStatusChip(status);
      environments.forEach((env) => {
        const name = env.displayName || env.name;
        environmentChips.set(name, {
          label: pending ? `${name} · ${pending.label}` : name,
          color: pending ? pending.color : "success",
          reason: status?.statusReason,
        });
      });
    });
    return {
      environmentChips: [...environmentChips],
      unmappedGateways,
    };
  }, [providerData?.gateways, gatewaysData, gatewayStatuses]);

  const [generatedApiKey, setGeneratedApiKey] = useState<string | null>(null);
  const [apiKeyError, setApiKeyError] = useState<string | null>(null);

  const createApiKey = useCreateLLMProviderAPIKey();
  const rotateApiKey = useRotateLLMProviderAPIKey();

  const isApiKeyConflictError = useCallback((err: unknown): boolean => {
    if (err && typeof err === "object") {
      const status =
        (err as { status?: number }).status ??
        (err as { statusCode?: number }).statusCode;
      if (status === 409) return true;
      const msg = String(
        (err as { message?: string }).message ??
          (err as { error?: string }).error ??
          "",
      ).toLowerCase();
      if (
        msg.includes("already exists") ||
        msg.includes("key exists") ||
        msg.includes("conflict")
      ) {
        return true;
      }
    }
    return false;
  }, []);

  const handleGenerateApiKey = useCallback(async () => {
    if (!orgName || !providerId || endpoints.length === 0) return;
    setApiKeyError(null);
    setGeneratedApiKey(null);
    const randomSuffix = Math.random().toString(36).slice(2, 10);
    const keyName = `provider-${providerData?.id ?? "unknown"}-${randomSuffix}`;
    try {
      const res = await createApiKey.mutateAsync({
        params: { orgName, providerId },
        body: {
          name: keyName,
          displayName: keyName,
        },
      });
      if (res.apiKey) setGeneratedApiKey(res.apiKey);
    } catch (createErr) {
      if (isApiKeyConflictError(createErr)) {
        try {
          const res = await rotateApiKey.mutateAsync({
            params: { orgName, providerId, keyName },
            body: {},
          });
          if (res.apiKey) setGeneratedApiKey(res.apiKey);
        } catch (rotateErr) {
          setApiKeyError(
            rotateErr instanceof Error
              ? rotateErr.message
              : "Failed to rotate API key",
          );
        }
      } else {
        setApiKeyError(
          createErr instanceof Error
            ? createErr.message
            : "Failed to generate API key",
        );
      }
    }
  }, [
    orgName,
    providerData?.id,
    providerId,
    endpoints.length,
    createApiKey,
    rotateApiKey,
    isApiKeyConflictError,
  ]);

  if (!providerData) return null;

  return (
    <Stack spacing={3}>
      <Grid container spacing={2}>
        {providerData.context && (
          <Grid size={{ xs: 12, sm: 6, md: 4 }}>
            <Card variant="outlined" sx={{ p: 2, height: "100%" }}>
              <Stack spacing={0.5}>
                <Typography
                  variant="caption"
                  color="text.secondary"
                  sx={{ fontWeight: 500 }}
                >
                  Context
                </Typography>
                <Typography
                  variant="body2"
                  sx={{
                    fontFamily:
                      (theme.typography as { fontFamilyMonospace?: string })
                        ?.fontFamilyMonospace ?? "monospace",
                  }}
                >
                  {providerData.context}
                </Typography>
              </Stack>
            </Card>
          </Grid>
        )}
        {providerData.accessControl?.mode && (
          <Grid size={{ xs: 12, sm: 6, md: 4 }}>
            <Card variant="outlined" sx={{ p: 2, height: "100%" }}>
              <Stack spacing={0.5}>
                <Typography
                  variant="caption"
                  color="text.secondary"
                  sx={{ fontWeight: 500 }}
                >
                  Access Control
                </Typography>
                <Chip
                  label={providerData.accessControl.mode}
                  size="small"
                  variant="outlined"
                  sx={{
                    width: "fit-content",
                    textTransform: "capitalize",
                  }}
                />
              </Stack>
            </Card>
          </Grid>
        )}
        <Grid size={{ xs: 12, sm: 6, md: 4 }}>
          <Card variant="outlined" sx={{ p: 2, height: "100%" }}>
            <Stack spacing={0.5}>
              <Typography
                variant="caption"
                color="text.secondary"
                sx={{ fontWeight: 500 }}
              >
                In Catalog
              </Typography>
              <Chip
                label={providerData.inCatalog ? "Yes" : "No"}
                size="small"
                color={providerData.inCatalog ? "success" : "default"}
                variant="outlined"
                sx={{ width: "fit-content" }}
              />
            </Stack>
          </Card>
        </Grid>
        <Grid size={{ xs: 12, sm: 6, md: 4 }}>
          <Card variant="outlined" sx={{ p: 2, height: "100%" }}>
            <Stack spacing={0.5}>
              <Typography
                variant="caption"
                color="text.secondary"
                sx={{ fontWeight: 500 }}
              >
                Deployment
              </Typography>
              {/* Until the gateway list arrives, every deployed handle would
                  wrongly render as "Unmapped"; until the deployments list
                  arrives, every gateway would read as deploying. */}
              {(providerData.gateways ?? []).length > 0 &&
                (isLoadingGateways || isLoadingDeployments) && (
                  <Skeleton variant="rounded" width={120} height={24} />
                )}
              {(providerData.gateways ?? []).length > 0 &&
                !isLoadingGateways &&
                !isLoadingDeployments && (
                <Stack direction="row" spacing={1} flexWrap="wrap" useFlexGap>
                  {deployedPlacement.environmentChips.map(([name, chip]) => (
                    <Tooltip key={name} title={chip.reason ?? ""}>
                      <Chip
                        label={chip.label}
                        size="small"
                        variant="outlined"
                        color={chip.color}
                      />
                    </Tooltip>
                  ))}
                  {deployedPlacement.unmappedGateways.map((handle) => (
                    <Chip
                      key={handle}
                      label="Unmapped"
                      size="small"
                      variant="outlined"
                    />
                  ))}
                </Stack>
              )}
              {(providerData.gateways ?? []).length === 0 && (
                <>
                  <Typography variant="body2" color="text.secondary">
                    Not deployed
                  </Typography>
                  {onGoToDeploymentTab && !providerData.managed && (
                    <Link
                      component="button"
                      variant="body2"
                      onClick={onGoToDeploymentTab}
                      sx={{ width: "fit-content" }}
                    >
                      Deploy to a gateway
                    </Link>
                  )}
                </>
              )}
            </Stack>
          </Card>
        </Grid>
      </Grid>
      {/* Invoke URLs & API Key section */}
      {orgName && providerId && (
        <InvokeEndpoints
          endpoints={endpoints}
          onGenerateApiKey={handleGenerateApiKey}
          isGeneratingApiKey={createApiKey.isPending || rotateApiKey.isPending}
          apiKeyError={apiKeyError}
          generatedApiKey={generatedApiKey}
          onClearApiKeyError={() => setApiKeyError(null)}
          emptyMessage="No invoke URLs available. Deploy this provider to an AI gateway to see invoke URLs and generate API keys."
          readOnly={!canManageKeys}
          locked={!!providerData.managed}
        />
      )}
    </Stack>
  );
}

export default LLMProviderGatewaySummary;
