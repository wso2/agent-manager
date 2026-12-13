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

import {
  Suspense,
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import {
  OverviewPanels,
  parseOpenApiSpecContent,
  SwaggerSpecViewer,
  managedLockReason,
  useUnsavedChangesGuard,
} from "@agent-management-platform/shared-component";
import {
  Accordion,
  AccordionDetails,
  AccordionSummary,
  Alert,
  Button,
  Card,
  Divider,
  Grid,
  useTheme,
  Skeleton,
  Stack,
  TextField,
  Typography,
} from "@wso2/oxygen-ui";
import {
  ChevronDown,
  Download,
  Save,
} from "@wso2/oxygen-ui-icons-react";
import {
  type LLMProviderResponse,
  type UpdateLLMProviderRequest,
  INPUT_LIMITS,
  PLUGIN_MOUNT_POINTS,
} from "@agent-management-platform/types";
import { useResourceAccess } from "@agent-management-platform/feature-management";

export type LLMProviderOverviewTabProps = {
  providerData: LLMProviderResponse | null | undefined;
  openapiSpecUrl: string | undefined;
  orgName: string | undefined;
  providerId: string | undefined;
  isLoading?: boolean;
  error?: Error | null;
  onUpdate: (fields: UpdateLLMProviderRequest) => Promise<LLMProviderResponse>;
  isUpdating: boolean;
  /** Opens another tab of the provider's page, by id; passed to the panels modules add. */
  onSelectTab?: (tabId: string) => void;
};

export function LLMProviderOverviewTab({
  providerData,
  openapiSpecUrl,
  orgName,
  providerId,
  isLoading = false,
  error: providerError = null,
  onUpdate,
  isUpdating,
  onSelectTab,
}: LLMProviderOverviewTabProps) {
  const theme = useTheme();
  // A module manages the provider: its OpenAPI resources are read-only here.
  const canWrite = useResourceAccess("llm_provider").canWrite && !providerData?.managed;
  const [isDownloading, setIsDownloading] = useState(false);
  const [downloadError, setDownloadError] = useState<string | null>(null);

  const initialOpenapi = providerData?.openapi?.trim() ?? openapiSpecUrl ?? "";
  const [openapiValue, setOpenapiValue] = useState(initialOpenapi);
  const [saveError, setSaveError] = useState<string | null>(null);
  const hasInitializedRef = useRef(false);

  useEffect(() => {
    const saved = (
      providerData?.openapi?.trim() ??
      openapiSpecUrl ??
      ""
    ).trim();
    const current = openapiValue.trim();
    const isUnchanged = current === saved;
    if (isUnchanged) {
      setOpenapiValue(providerData?.openapi?.trim() ?? openapiSpecUrl ?? "");
    } else if (!hasInitializedRef.current && saved) {
      setOpenapiValue(providerData?.openapi?.trim() ?? openapiSpecUrl ?? "");
      hasInitializedRef.current = true;
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps -- openapiValue excluded
  }, [providerData?.openapi, openapiSpecUrl]);

  const handleSaveOpenapi = useCallback(async () => {
    setSaveError(null);
    try {
      await onUpdate({ openapi: openapiValue.trim() || undefined });
    } catch (err) {
      setSaveError(
        err instanceof Error ? err.message : "Failed to save OpenAPI spec",
      );
    }
  }, [openapiValue, onUpdate]);

  const hasOpenapiChanged =
    openapiValue.trim() !==
    (providerData?.openapi?.trim() ?? openapiSpecUrl ?? "").trim();

  useUnsavedChangesGuard(hasOpenapiChanged);

  const swaggerSource = useMemo(() => {
    const v = openapiValue.trim();
    if (!v) return null;
    if (v.startsWith("http://") || v.startsWith("https://")) {
      return { type: "url" as const, value: v };
    }
    const spec = parseOpenApiSpecContent(v) ?? null;
    return spec ? { type: "spec" as const, value: spec } : null;
  }, [openapiValue]);

  const handleDownload = useCallback(async () => {
    const urlToFetch = openapiValue.trim().startsWith("http")
      ? openapiValue.trim()
      : null;
    if (!urlToFetch) return;
    setIsDownloading(true);
    setDownloadError(null);
    try {
      const res = await fetch(urlToFetch);
      if (!res.ok) {
        throw new Error(
          `Failed to download spec: ${res.status} ${res.statusText}`,
        );
      }
      const text = await res.text();
      const ext = urlToFetch.endsWith(".json") ? "json" : "yaml";
      const blob = new Blob([text], {
        type: ext === "json" ? "application/json" : "text/yaml",
      });
      const url = URL.createObjectURL(blob);
      const a = document.createElement("a");
      a.href = url;
      a.download = `openapi-spec.${ext}`;
      a.click();
      URL.revokeObjectURL(url);
    } catch (err) {
      setDownloadError(
        err instanceof Error ? err.message : "Failed to download spec.",
      );
    } finally {
      setIsDownloading(false);
    }
  }, [openapiValue]);

  if (isLoading) {
    return (
      <Stack spacing={2}>
        <Grid container spacing={2}>
          {[1, 2, 3, 4, 5].map((i) => (
            <Grid key={i} size={{ xs: 12, sm: 6, md: 4 }}>
              <Card variant="outlined" sx={{ p: 2, height: "100%" }}>
                <Stack spacing={1}>
                  <Skeleton variant="text" width="40%" height={16} />
                  <Skeleton variant="text" width="80%" height={20} />
                </Stack>
              </Card>
            </Grid>
          ))}
        </Grid>
        <Divider />
        <Stack spacing={1.5} sx={{ mt: 3 }}>
          <Skeleton variant="text" width={140} height={20} />
          <Stack direction="row" spacing={1} alignItems="center">
            <Skeleton variant="rounded" height={40} sx={{ flex: 1 }} />
            <Skeleton variant="rounded" width={120} height={40} />
          </Stack>
          <Skeleton variant="rounded" height={400} />
        </Stack>
      </Stack>
    );
  }

  if (!providerData && !providerError) {
    return null;
  }

  if (providerError && !isLoading) {
    return (
      <Alert severity="error" sx={{ width: "100%" }}>
        {providerError instanceof Error
          ? providerError.message
          : "Failed to load provider."}
      </Alert>
    );
  }

  if (!providerData) {
    return null;
  }

  return (
    <Stack spacing={3}>
      <Grid container spacing={2}>
        {providerData.upstream?.main?.url && (
          <Grid size={{ xs: 12, sm: 6, md: 4 }}>
            <Card variant="outlined" sx={{ p: 2, height: "100%" }}>
              <Stack spacing={0.5}>
                <Typography
                  variant="caption"
                  color="text.secondary"
                  sx={{ fontWeight: 500 }}
                >
                  Upstream URL
                </Typography>
                <Typography
                  variant="body2"
                  sx={{
                    fontFamily:
                      (theme.typography as { fontFamilyMonospace?: string })
                        ?.fontFamilyMonospace ?? "monospace",
                    wordBreak: "break-all",
                  }}
                >
                  {providerData.upstream.main.url}
                </Typography>
              </Stack>
            </Card>
          </Grid>
        )}
        {providerData.upstream?.main?.auth?.type && (
          <Grid size={{ xs: 12, sm: 6, md: 4 }}>
            <Card variant="outlined" sx={{ p: 2, height: "100%" }}>
              <Stack spacing={0.5}>
                <Typography
                  variant="caption"
                  color="text.secondary"
                  sx={{ fontWeight: 500 }}
                >
                  Auth Type
                </Typography>
                <Typography variant="body2">
                  {providerData.upstream.main.auth.type}
                </Typography>
              </Stack>
            </Card>
          </Grid>
        )}
      </Grid>
      <OverviewPanels
        mountPoint={PLUGIN_MOUNT_POINTS.llmProviderOverview}
        props={{ orgName: orgName ?? "", providerId: providerId ?? "", onSelectTab }}
      />
      <Divider />
      {/* OpenAPI Resources section */}
      <Stack spacing={1.5} sx={{ mt: 3 }}>
        <Typography
          variant="subtitle2"
          color="text.secondary"
          sx={{ fontWeight: 600 }}
        >
          OpenAPI Resources
        </Typography>
        {providerData?.managed ? (
          <Alert severity="info">{managedLockReason(providerData.managed)}</Alert>
        ) : (
          <Typography variant="body2" color="text.secondary">
            Enter a URL and Click Save to
            persist changes to the provider.
          </Typography>
        )}
        <Stack direction="row" spacing={1} alignItems="flex-start">
          <TextField
            slotProps={{ htmlInput: { maxLength: INPUT_LIMITS.URL } }}
            size="small"
            fullWidth
            value={openapiValue}
            disabled={!canWrite}
            onChange={(e) => {
              setOpenapiValue(e.target.value);
              setSaveError(null);
            }}
            placeholder="https://example.com/openapi.json"
            sx={{
              "& .MuiInputBase-input": {
                fontFamily:
                  (theme.typography as { fontFamilyMonospace?: string })
                    ?.fontFamilyMonospace ?? "monospace",
                fontSize: theme.typography.body2?.fontSize,
              },
            }}
          />
          <Stack direction="row" spacing={1} flexShrink={0}>
            {canWrite && (
            <Button
              variant="contained"
              size="medium"
              startIcon={<Save size={16} />}
              onClick={handleSaveOpenapi}
              disabled={
                !hasOpenapiChanged ||
                isUpdating ||
                !orgName ||
                !providerId
              }
            >
              {isUpdating ? "Saving..." : "Save"}
            </Button>
            )}
            <Button
              variant="outlined"
              size="medium"
              startIcon={<Download size={16} />}
              onClick={handleDownload}
              disabled={
                isDownloading || !openapiValue.trim().startsWith("http")
              }
            >
              {isDownloading ? "Downloading..." : "Download"}
            </Button>
          </Stack>
        </Stack>
        {saveError && (
          <Alert severity="error" onClose={() => setSaveError(null)}>
            {saveError}
          </Alert>
        )}
        {downloadError && (
          <Alert severity="error" onClose={() => setDownloadError(null)}>
            {downloadError}
          </Alert>
        )}
        {swaggerSource ? (
          <Stack spacing={1}>
            <Accordion disableGutters>
              <AccordionSummary expandIcon={<ChevronDown size={18} />}>
                <Typography variant="subtitle2" color="text.secondary">
                  API Preview
                </Typography>
              </AccordionSummary>
              <AccordionDetails>
                <Suspense
                  fallback={
                    <Stack spacing={1} sx={{ py: 3 }}>
                      <Skeleton variant="rounded" height={48} />
                      <Skeleton variant="rounded" height={200} />
                      <Skeleton variant="rounded" height={400} />
                    </Stack>
                  }
                >
                  <SwaggerSpecViewer
                    {...(swaggerSource.type === "url"
                      ? { url: swaggerSource.value }
                      : { spec: swaggerSource.value as Record<string, unknown> })}
                    docExpansion="list"
                    hideInfoSection
                    hideServers
                    hideAuthorizeButton
                    hideOperationHeader
                  />
                </Suspense>
              </AccordionDetails>
            </Accordion>
          </Stack>
        ) : (
          <Alert severity="info">
            Enter a URL or paste an OpenAPI spec above to preview it here.
          </Alert>
        )}
      </Stack>
    </Stack>
  );
}
