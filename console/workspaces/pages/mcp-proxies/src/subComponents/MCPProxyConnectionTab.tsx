/**
 * Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
 *
 * WSO2 LLC. licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License. You may obtain a copy of the License at
 *
 * http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied. See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { TextInput } from "@agent-management-platform/views";
import {
  type MCPEndpointConfig,
  INPUT_LIMITS,
} from "@agent-management-platform/types";
import {
  Accordion,
  AccordionDetails,
  AccordionSummary,
  Alert,
  Button,
  Collapse,
  Grid,
  Skeleton,
  Stack,
  Tooltip,
  Typography,
  useTheme,
} from "@wso2/oxygen-ui";
import { ChevronDown, HelpCircle } from "@wso2/oxygen-ui-icons-react";
import {
  getErrorMessage,
  ResilienceTimeoutFields,
  useUnsavedChangesGuard,
  validateEndpointUrl,
} from "@agent-management-platform/shared-component";
import { useResourceAccess } from "@agent-management-platform/feature-management";
import { AuthHeaderRow } from "./AuthHeaderRow";
import {
  getOriginChangeWarningMessage,
  getUpstreamAuthValidationError,
  hasUpstreamOriginChanged,
  MASKED_CREDENTIAL_VALUE,
  nextCredentialStateForUrlChange,
} from "./upstreamAuthOrigin";

const DURATION_PATTERN = /^\d+(\.\d+)?(ms|s|m|h)$/;

export type MCPProxyConnectionTabProps = {
  config: MCPEndpointConfig | undefined;
  selectedEndpointId: string;
  isLoading?: boolean;
  onUpdate: (fields: Partial<MCPEndpointConfig>) => Promise<unknown>;
  isUpdating: boolean;
  /**
   * Shown in place of an editable URL, for a server whose upstream is resolved rather than
   * entered (a project component's endpoint). Only the credential can be changed then.
   */
  readOnlyURLText?: string;
  /** Shown under the read-only URL, e.g. where it is changed instead. */
  readOnlyURLHelperText?: string;
};

export function MCPProxyConnectionTab({
  config,
  selectedEndpointId,
  isLoading = false,
  onUpdate,
  isUpdating,
  readOnlyURLText,
  readOnlyURLHelperText,
}: MCPProxyConnectionTabProps) {
  const { canWrite } = useResourceAccess("mcp_server");
  const theme = useTheme();
  const initializedEnvIdRef = useRef<string | null>(null);

  const [endpoint, setEndpoint] = useState("");
  const [authHeader, setAuthHeader] = useState("");
  // Mirrors Postman's per-header checkbox: unchecking excludes the header from
  // save without losing the typed key/value.
  const [authEnabled, setAuthEnabled] = useState(true);
  const [credentialValue, setCredentialValue] = useState("");
  const [isCredentialMasked, setIsCredentialMasked] = useState(false);
  const [isCredentialEdited, setIsCredentialEdited] = useState(false);
  const [showCredential, setShowCredential] = useState(false);
  const [advancedOpen, setAdvancedOpen] = useState(true);
  const [resilienceTimeout, setResilienceTimeout] = useState("");
  const [resilienceIdleTimeout, setResilienceIdleTimeout] = useState("");
  const [endpointError, setEndpointError] = useState<string | null>(null);
  const [resilienceTimeoutError, setResilienceTimeoutError] = useState<string | null>(
    null,
  );
  const [resilienceIdleTimeoutError, setResilienceIdleTimeoutError] = useState<
    string | null
  >(null);
  const [status, setStatus] = useState<{
    message: string;
    severity: "success" | "error";
  } | null>(null);

  // Header and credential are stored together, so an existing header implies a
  // stored credential (the value itself is never returned by the backend).
  const hasStoredCredential = useMemo(
    () => Boolean(config?.upstream?.main?.auth?.header),
    [config?.upstream?.main?.auth?.header],
  );

  const resetFromConfig = useCallback(() => {
    setEndpoint(config?.upstream?.main?.url ?? "");
    setAuthHeader(config?.upstream?.main?.auth?.header ?? "");
    setAuthEnabled(true);
    const hasCredential = Boolean(config?.upstream?.main?.auth?.header);
    setCredentialValue(hasCredential ? MASKED_CREDENTIAL_VALUE : "");
    setIsCredentialMasked(hasCredential);
    setIsCredentialEdited(false);
    setShowCredential(false);
    setResilienceTimeout(config?.resilience?.timeout ?? "");
    setResilienceIdleTimeout(config?.resilience?.idleTimeout ?? "");
    setEndpointError(null);
    setResilienceTimeoutError(null);
    setResilienceIdleTimeoutError(null);
  }, [config]);

  useEffect(() => {
    // Wait for config too, or the form seeds empty and reads as dirty.
    if (!selectedEndpointId || !config) return;
    if (initializedEnvIdRef.current === selectedEndpointId) return;
    initializedEnvIdRef.current = selectedEndpointId;
    resetFromConfig();
  }, [selectedEndpointId, config, resetFromConfig]);

  const validateEndpoint = useCallback((value: string): string | null => {
    const err = validateEndpointUrl(value, {
      requiredMessage: "MCP Server Endpoint URL is required",
    });
    setEndpointError(err);
    return err;
  }, []);

  const validateResilienceTimeout = useCallback((value: string): string | null => {
    const trimmed = value.trim();
    const err =
      trimmed && !DURATION_PATTERN.test(trimmed)
        ? "Enter a duration like 5s, 500ms, or 1m"
        : null;
    setResilienceTimeoutError(err);
    return err;
  }, []);

  const validateResilienceIdleTimeout = useCallback((value: string): string | null => {
    const trimmed = value.trim();
    const err =
      trimmed && !DURATION_PATTERN.test(trimmed)
        ? "Enter a duration like 5s, 500ms, or 1m"
        : null;
    setResilienceIdleTimeoutError(err);
    return err;
  }, []);

  // An empty field only differs from what's saved when a credential is stored.
  const typedCredential = credentialValue.trim();
  const effectiveCredential = isCredentialMasked ? "" : typedCredential;
  const credentialChanged =
    authEnabled &&
    isCredentialEdited &&
    typedCredential !== MASKED_CREDENTIAL_VALUE &&
    (typedCredential !== "" || hasStoredCredential);
  const effectiveAuthHeader = authEnabled ? authHeader.trim() : "";

  const savedUrl = (config?.upstream?.main?.url ?? "").trim();
  const originChanged = hasUpstreamOriginChanged({
    savedUrl,
    currentUrl: endpoint,
    hasStoredCredential,
    isEditable: readOnlyURLText === undefined,
  });
  const originWarningMessage = getOriginChangeWarningMessage({
    originChanged,
    effectiveAuthHeader,
    hasTypedCredential: Boolean(effectiveCredential),
  });
  const authValidationError = getUpstreamAuthValidationError({
    originChanged,
    hasStoredCredential,
    authEnabled,
    effectiveAuthHeader,
    typedCredential: effectiveCredential,
    isCredentialMasked,
    isCredentialEdited,
  });

  const isDirty = useMemo(() => {
    if (!config) return false;
    const savedHeader = (config.upstream?.main?.auth?.header ?? "").trim();
    const savedResilienceTimeout = (config.resilience?.timeout ?? "").trim();
    const savedResilienceIdleTimeout = (config.resilience?.idleTimeout ?? "").trim();
    if (endpoint.trim() !== savedUrl) return true;
    if (effectiveAuthHeader !== savedHeader) return true;
    if (resilienceTimeout.trim() !== savedResilienceTimeout) return true;
    if (resilienceIdleTimeout.trim() !== savedResilienceIdleTimeout) return true;
    if (credentialChanged) return true;
    return false;
  }, [
    config,
    savedUrl,
    endpoint,
    effectiveAuthHeader,
    resilienceTimeout,
    resilienceIdleTimeout,
    credentialChanged,
  ]);

  // Read-only users have no Save/Discard, so their edits must never trap navigation.
  useUnsavedChangesGuard(canWrite && isDirty);
  const handleDiscard = useCallback(() => {
    resetFromConfig();
    setStatus(null);
  }, [resetFromConfig]);

  const handleSave = useCallback(async () => {
    if (!config) return;

    const endpointValidationError =
      readOnlyURLText === undefined ? validateEndpoint(endpoint) : null;
    if (endpointValidationError) {
      setStatus({ message: endpointValidationError, severity: "error" });
      return;
    }

    const resilienceTimeoutValidationError = validateResilienceTimeout(resilienceTimeout);
    if (resilienceTimeoutValidationError) {
      setStatus({ message: resilienceTimeoutValidationError, severity: "error" });
      return;
    }

    const resilienceIdleTimeoutValidationError =
      validateResilienceIdleTimeout(resilienceIdleTimeout);
    if (resilienceIdleTimeoutValidationError) {
      setStatus({ message: resilienceIdleTimeoutValidationError, severity: "error" });
      return;
    }
    if (authValidationError) {
      setStatus({ message: authValidationError, severity: "error" });
      return;
    }
    const existingAuth = config.upstream?.main?.auth;
    // Preserve any existing auth (including its type); only override header,
    // and value when the user typed a new one — otherwise the backend keeps
    // the stored credential. Unchecking the header excludes it entirely.
    const auth = effectiveAuthHeader
      ? {
          type: "api-key" as const,
          ...existingAuth,
          header: effectiveAuthHeader,
          ...(credentialChanged ? { value: typedCredential } : {}),
        }
      : undefined;

    const trimmedResilienceTimeout = resilienceTimeout.trim();
    const trimmedResilienceIdleTimeout = resilienceIdleTimeout.trim();

    try {
      await onUpdate({
        upstream: {
          ...config.upstream,
          main: {
            ...config.upstream?.main,
            url: endpoint.trim(),
            auth,
          },
        },
        resilience:
          trimmedResilienceTimeout || trimmedResilienceIdleTimeout
            ? {
                timeout: trimmedResilienceTimeout || undefined,
                idleTimeout: trimmedResilienceIdleTimeout || undefined,
              }
            : undefined,
      });
      setStatus({
        message: "Connection updated successfully.",
        severity: "success",
      });
      if (effectiveAuthHeader) {
        setCredentialValue(MASKED_CREDENTIAL_VALUE);
        setIsCredentialMasked(true);
      } else {
        setAuthHeader("");
        setAuthEnabled(true);
        setCredentialValue("");
        setIsCredentialMasked(false);
      }
      setIsCredentialEdited(false);
      setShowCredential(false);
    } catch (err) {
      setStatus({ message: getErrorMessage(err), severity: "error" });
    }
  }, [
    authValidationError,
    config,
    endpoint,
    effectiveAuthHeader,
    resilienceTimeout,
    resilienceIdleTimeout,
    credentialChanged,
    typedCredential,
    onUpdate,
    readOnlyURLText,
    validateEndpoint,
    validateResilienceTimeout,
    validateResilienceIdleTimeout,
  ]);

  if (isLoading) {
    return (
      <Stack spacing={2}>
        {[1, 2, 3].map((i) => (
          <Stack key={i} spacing={0.5}>
            <Skeleton variant="text" width={160} height={16} />
            <Skeleton variant="rounded" height={40} />
          </Stack>
        ))}
      </Stack>
    );
  }

  if (!config) {
    return null;
  }

  return (
    <Stack spacing={2}>
      <Grid container spacing={2}>
        <Grid size={{ xs: 12, md: 12, xl: 8 }}>
          <TextInput
            label="MCP Server Endpoint URL"
            disabled={!canWrite || readOnlyURLText !== undefined}
            maxLength={INPUT_LIMITS.URL}
            hideCharacterCount={(endpoint?.length ?? 0) < INPUT_LIMITS.URL}
            size="small"
            value={readOnlyURLText ?? endpoint}
            onChange={(e) => {
              const nextUrl = e.target.value;
              setEndpoint(nextUrl);
              if (endpointError) validateEndpoint(nextUrl);
              const nextCredState = nextCredentialStateForUrlChange({
                savedUrl,
                nextUrl,
                hasStoredCredential,
                isEditable: readOnlyURLText === undefined,
                isCredentialMasked,
                isCredentialEdited,
                credentialValue,
              });
              if (nextCredState) {
                setCredentialValue(nextCredState.credentialValue);
                setIsCredentialMasked(nextCredState.isCredentialMasked);
                if (nextCredState.expandAdvanced) {
                  setAdvancedOpen(true);
                }
              }
            }}
            onBlur={() => validateEndpoint(endpoint)}
            error={!!endpointError}
            helperText={endpointError ?? readOnlyURLHelperText}
            placeholder="Enter URL of your MCP Server"
            sx={{
              "& .MuiInputBase-input": {
                fontFamily: "monospace",
                fontSize: theme.typography.body2?.fontSize,
              },
            }}
          />
        </Grid>

        <Grid size={{ xs: 12 }}>
          <Accordion
            expanded={advancedOpen}
            onChange={(_, expanded) => setAdvancedOpen(expanded)}
            disableGutters
            variant="outlined"
          >
            <AccordionSummary expandIcon={<ChevronDown size={18} />}>
              <Stack direction="row" alignItems="center" spacing={1}>
                <Typography variant="subtitle2" fontWeight={600}>
                  Advanced Configurations
                </Typography>
                <Tooltip title="Configure an optional authentication header sent to the MCP Server endpoint.">
                  <HelpCircle size={16} />
                </Tooltip>
              </Stack>
            </AccordionSummary>
            <AccordionDetails>
              <Stack spacing={2}>
                {originWarningMessage && (
                  <Alert severity="warning">{originWarningMessage}</Alert>
                )}
                <AuthHeaderRow
                  disabled={!canWrite || isUpdating}
                  enabled={authEnabled}
                  onEnabledChange={setAuthEnabled}
                  headerValue={authHeader}
                  onHeaderChange={setAuthHeader}
                  valueValue={credentialValue}
                  onValueFocus={() => {
                    if (isCredentialMasked) {
                      setCredentialValue("");
                      setIsCredentialMasked(false);
                    }
                  }}
                  onValueChange={(value) => {
                    setCredentialValue(value);
                    setIsCredentialEdited(true);
                  }}
                  showValue={showCredential}
                  onToggleShowValue={() => setShowCredential((p) => !p)}
                  error={Boolean(authValidationError)}
                  caption={
                    authValidationError ??
                    (hasStoredCredential && !originChanged
                      ? "The stored value is hidden. Leave it unchanged to keep the current credential, or enter a new value to replace it."
                      : null)
                  }
                  captionColor={authValidationError ? "error" : "text.secondary"}
                  monospaceValue
                  iconButtonSize="small"
                />
              </Stack>
            </AccordionDetails>
          </Accordion>
        </Grid>

        <Grid size={{ xs: 12 }}>
          <ResilienceTimeoutFields
            disabled={!canWrite}
            requestTimeout={resilienceTimeout}
            onRequestTimeoutChange={(value) => {
              setResilienceTimeout(value);
              if (resilienceTimeoutError) validateResilienceTimeout(value);
            }}
            onRequestTimeoutBlur={() => validateResilienceTimeout(resilienceTimeout)}
            requestTimeoutError={resilienceTimeoutError}
            idleTimeout={resilienceIdleTimeout}
            onIdleTimeoutChange={(value) => {
              setResilienceIdleTimeout(value);
              if (resilienceIdleTimeoutError) validateResilienceIdleTimeout(value);
            }}
            onIdleTimeoutBlur={() => validateResilienceIdleTimeout(resilienceIdleTimeout)}
            idleTimeoutError={resilienceIdleTimeoutError}
          />
        </Grid>

        <Grid size={{ xs: 12 }}>
          <Stack spacing={1.5} width="100%">
            <Collapse in={!!status} timeout={300}>
              {status && (
                <Alert
                  severity={status.severity}
                  onClose={() => setStatus(null)}
                  sx={{ width: "100%" }}
                >
                  {status.message}
                </Alert>
              )}
            </Collapse>
            {canWrite && (
            <Stack direction="row" spacing={1.5} justifyContent="flex-end">
              <Button
                variant="outlined"
                onClick={handleDiscard}
                disabled={!isDirty || isUpdating}
              >
                Discard
              </Button>
              <Button
                variant="contained"
                onClick={() => void handleSave()}
                disabled={
                  isUpdating ||
                  !isDirty ||
                  !!endpointError ||
                  !!authValidationError ||
                  !!resilienceTimeoutError ||
                  !!resilienceIdleTimeoutError
                }
              >
                {isUpdating ? "Saving..." : "Save"}
              </Button>
            </Stack>
            )}
          </Stack>
        </Grid>
      </Grid>
    </Stack>
  );
}

export default MCPProxyConnectionTab;
