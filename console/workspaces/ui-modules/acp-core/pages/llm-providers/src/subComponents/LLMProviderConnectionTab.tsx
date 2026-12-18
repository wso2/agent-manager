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
import { z } from "zod";
import {
  type LLMProviderResponse,
  type UpdateLLMProviderRequest,
  type UpstreamAuthType,
  INPUT_LIMITS,
} from "@agent-management-platform/types";
import {
  Alert,
  Button,
  Collapse,
  Grid,
  MenuItem,
  Skeleton,
  Stack,
} from "@wso2/oxygen-ui";
import { useParams } from "react-router-dom";
import { useLLMProvidersModelsOnly } from "@agent-management-platform/api-client";
import { FormGridSpacer, TextInput } from "@agent-management-platform/views";
import {
  useFeatureAccess,
  useResourceAccess,
} from "@agent-management-platform/feature-management";
import {
  LLM_PROVIDER_API_VERSION_MAX_LENGTH,
  managedLockReason,
  templateRequiresApiVersion,
  useUnsavedChangesGuard,
} from "@agent-management-platform/shared-component";

const MASKED_CREDENTIAL_VALUE = "••••••••••••";

const providerEndpointSchema = z
  .string()
  .min(1, "Provider Endpoint is required")
  .url("Please enter a valid URL");

const AUTH_TYPE_API_KEY = "api-key";

// "bearer" and "basic" are absent from the gateway's upstream auth enum, so they never deploy.
const AUTH_TYPE_OPTIONS: { value: UpstreamAuthType; label: string }[] = [
  { value: "api-key", label: "API Key" },
  { value: "none", label: "None" },
];

export type LLMProviderConnectionTabProps = {
  providerData: LLMProviderResponse | null | undefined;
  valuePrefix?: string;
  isLoading?: boolean;
  onUpdate: (fields: UpdateLLMProviderRequest) => Promise<LLMProviderResponse>;
  isUpdating: boolean;
};

export function LLMProviderConnectionTab({
  providerData,
  valuePrefix = "",
  isLoading = false,
  onUpdate,
  isUpdating,
}: LLMProviderConnectionTabProps) {
  // A module manages the provider: its connection is read-only here.
  const canWrite = useResourceAccess("llm_provider").canWrite && !providerData?.managed;
  const initializedProviderIdRef = useRef<string | null>(null);

  const [providerEndpoint, setProviderEndpoint] = useState("");
  const [authenticationType, setAuthenticationType] =
    useState<UpstreamAuthType>(AUTH_TYPE_API_KEY);
  const [authenticationHeader, setAuthenticationHeader] = useState("");
  const [credentialValue, setCredentialValue] = useState("");
  const [isCredentialMasked, setIsCredentialMasked] = useState(false);
  const [status, setStatus] = useState<{
    message: string;
    severity: "success" | "error";
  } | null>(null);
  const [endpointError, setEndpointError] = useState<string | null>(null);
  const [apiVersion, setApiVersion] = useState("");

  // Azure OpenAI needs an api-version on every request a Model makes through the provider. A
  // provider with its own route works without one, so the field is required only while the
  // provider is Models only, as on create. A provider that already has one keeps the field.
  const { orgId = "" } = useParams<{ orgId: string }>();
  const { modelsOnly } = useLLMProvidersModelsOnly(
    { orgName: orgId },
    { enabled: useFeatureAccess("llm_provider_gateway_read") },
  );
  const requiresApiVersion = templateRequiresApiVersion(providerData?.template);
  const apiVersionRequired =
    requiresApiVersion && !!providerData?.id && modelsOnly.has(providerData.id);
  const showApiVersion = requiresApiVersion || !!providerData?.upstream?.main?.apiVersion;
  const apiVersionError =
    apiVersionRequired && !apiVersion.trim()
      ? "API version is required while this provider serves Models only."
      : undefined;

  useEffect(() => {
    if (!providerData) return;
    const providerUuid = providerData.uuid;
    if (initializedProviderIdRef.current === providerUuid) return;
    initializedProviderIdRef.current = providerUuid;
    setProviderEndpoint(providerData.upstream?.main?.url ?? "");
    setAuthenticationType(
      (providerData.upstream?.main?.auth?.type as UpstreamAuthType) ?? AUTH_TYPE_API_KEY,
    );
    setAuthenticationHeader(providerData.upstream?.main?.auth?.header ?? "");
    setCredentialValue(MASKED_CREDENTIAL_VALUE);
    setIsCredentialMasked(true);
    setEndpointError(null);
    setApiVersion(providerData.upstream?.main?.apiVersion ?? "");
  }, [providerData]);

  const isDirty = useMemo(() => {
    if (!providerData) return false;
    const main = providerData.upstream?.main;
    const savedUrl = (main?.url ?? "").trim();
    const savedAuthType = (main?.auth?.type as UpstreamAuthType) ?? AUTH_TYPE_API_KEY;
    const savedAuthHeader = (main?.auth?.header ?? "").trim();

    if (providerEndpoint.trim() !== savedUrl) return true;
    if ((authenticationType || AUTH_TYPE_API_KEY) !== savedAuthType) return true;
    if (authenticationHeader.trim() !== savedAuthHeader) return true;
    if (apiVersion.trim() !== (main?.apiVersion ?? "").trim()) return true;

    if (
      !isCredentialMasked &&
      credentialValue.trim() !== MASKED_CREDENTIAL_VALUE
    ) {
      return true;
    }
    return false;
  }, [
    providerData,
    providerEndpoint,
    authenticationType,
    authenticationHeader,
    credentialValue,
    isCredentialMasked,
    apiVersion,
  ]);

  const validateEndpoint = useCallback((value: string): string | null => {
    const result = providerEndpointSchema.safeParse(value.trim());
    if (result.success) {
      setEndpointError(null);
      return null;
    }
    const err = result.error.flatten().formErrors[0] ?? "Invalid URL";
    setEndpointError(err);
    return err;
  }, []);

  const handleDiscard = useCallback(() => {
    if (!providerData) return;
    setProviderEndpoint(providerData.upstream?.main?.url ?? "");
    setAuthenticationType(
      (providerData.upstream?.main?.auth?.type as UpstreamAuthType) ?? AUTH_TYPE_API_KEY,
    );
    setAuthenticationHeader(providerData.upstream?.main?.auth?.header ?? "");
    setCredentialValue(MASKED_CREDENTIAL_VALUE);
    setIsCredentialMasked(true);
    setEndpointError(null);
    setApiVersion(providerData.upstream?.main?.apiVersion ?? "");
    setStatus(null);
  }, [providerData]);

  // Read-only users have no Save/Discard, so their edits must never trap navigation.
  useUnsavedChangesGuard(canWrite && isDirty);

  const handleSave = useCallback(async () => {
    if (!providerData) return;
    if (apiVersionError) {
      setStatus({ message: apiVersionError, severity: "error" });
      return;
    }

    const nextUrl = providerEndpoint.trim();
    const endpointValidationError = validateEndpoint(providerEndpoint);
    if (endpointValidationError) {
      setStatus({ message: endpointValidationError, severity: "error" });
      return;
    }

    // An empty field keeps the stored credential (its redacted value goes back, or no value when
    // there is none); the server refuses an empty value. Removing it is choosing None.
    let authValue = providerData.upstream?.main?.auth?.value || undefined;
    const nextValue = credentialValue.trim();
    if (
      !isCredentialMasked &&
      nextValue !== MASKED_CREDENTIAL_VALUE &&
      nextValue !== ""
    ) {
      authValue = valuePrefix
        ? nextValue.startsWith(valuePrefix)
          ? nextValue
          : `${valuePrefix}${nextValue}`
        : nextValue;
    }

    const authPayload =
      authenticationType === "none"
        ? { type: "none" as const, header: "", value: "" }
        : {
            type: (authenticationType || AUTH_TYPE_API_KEY) as UpstreamAuthType,
            header: authenticationHeader.trim() || "",
            ...(authValue !== undefined && { value: authValue }),
          };

    try {
      await onUpdate({
        upstream: {
          main: {
            url: nextUrl,
            // The whole upstream is replaced, so an unchanged API version goes back too.
            ...(apiVersion.trim() ? { apiVersion: apiVersion.trim() } : {}),
            auth: authPayload,
          },
        },
      });
      setStatus({
        message: "Connection updated successfully.",
        severity: "success",
      });
      if (
        !isCredentialMasked &&
        credentialValue.trim() !== MASKED_CREDENTIAL_VALUE
      ) {
        setCredentialValue(MASKED_CREDENTIAL_VALUE);
        setIsCredentialMasked(true);
      }
    } catch {
      setStatus({ message: "Failed to update connection.", severity: "error" });
    }
  }, [
    providerData,
    providerEndpoint,
    authenticationType,
    authenticationHeader,
    credentialValue,
    valuePrefix,
    isCredentialMasked,
    onUpdate,
    validateEndpoint,
    apiVersion,
    apiVersionError,
  ]);

  if (isLoading) {
    return (
      <Stack spacing={2}>
        <Stack spacing={2}>
          {[1, 2, 3, 4].map((i) => (
            <Stack key={i} spacing={0.5}>
              <Skeleton variant="text" width={120} height={16} />
              <Skeleton variant="rounded" height={40} />
            </Stack>
          ))}
        </Stack>
      </Stack>
    );
  }

  if (!providerData) {
    return null;
  }

  return (
    <>
      <Stack spacing={2}>
        {providerData?.managed && (
          <Alert severity="info">{managedLockReason(providerData.managed)}</Alert>
        )}
        <Grid container spacing={2}>
          <Grid size={{ xs: 12, md: 12, xl: 8 }}>
            <TextInput
              label="Provider Endpoint"
              disabled={!canWrite}
              maxLength={INPUT_LIMITS.URL}
              hideCharacterCount={providerEndpoint.length < INPUT_LIMITS.URL}
              size="small"
              value={providerEndpoint}
              onChange={(e) => {
                setProviderEndpoint(e.target.value);
                if (endpointError) validateEndpoint(e.target.value);
              }}
              onBlur={() => validateEndpoint(providerEndpoint)}
              error={!!endpointError}
              helperText={endpointError}
              sx={{
                "& .MuiInputBase-input": {
                  fontFamily: "monospace",
                  fontSize: "0.875rem",
                },
              }}
            />
          </Grid>
          <FormGridSpacer />
          {showApiVersion && (
            <>
              <Grid size={{ xs: 12, md: 6, xl: 4 }}>
                <TextInput
                  label={apiVersionRequired ? "API version" : "API version (optional)"}
                  disabled={!canWrite}
                  maxLength={LLM_PROVIDER_API_VERSION_MAX_LENGTH}
                  hideCharacterCount={apiVersion.length < LLM_PROVIDER_API_VERSION_MAX_LENGTH}
                  size="small"
                  value={apiVersion}
                  placeholder="e.g. 2024-10-21"
                  onChange={(e) => setApiVersion(e.target.value)}
                  error={!!apiVersionError && isDirty}
                  helperText={
                    (isDirty && apiVersionError) ||
                    (requiresApiVersion ? "Needed by Models that use this provider. " : "") +
                      "Sent with every request models make through this provider."
                  }
                />
              </Grid>
              <FormGridSpacer />
            </>
          )}
          <Grid size={{ xs: 12, md: 6, xl: 4 }}>
            <TextInput
              select
              label="Authentication"
                disabled={!canWrite}
                size="small"
                value={authenticationType || AUTH_TYPE_API_KEY}
                onChange={(e) =>
                  setAuthenticationType(e.target.value as UpstreamAuthType)
                }
            >
                {AUTH_TYPE_OPTIONS.map((opt) => (
                  <MenuItem key={opt.value} value={opt.value}>
                    {opt.label}
                  </MenuItem>
                ))}
            </TextInput>
          </Grid>
          <Grid size={{ xs: 12, md: 6, xl: 4 }}>
            <TextInput
              label="Authentication Header"
              disabled={!canWrite}
              maxLength={INPUT_LIMITS.KEY}
              hideCharacterCount={authenticationHeader.length < INPUT_LIMITS.KEY}
              size="small"
              value={authenticationHeader}
              onChange={(e) => setAuthenticationHeader(e.target.value)}
            />
          </Grid>
          <FormGridSpacer />
          <Grid size={{ xs: 12, md: 12, xl: 8 }}>
            <TextInput
              label="Credentials"
              disabled={!canWrite}
              maxLength={INPUT_LIMITS.SECRET}
              hideCharacterCount
              size="small"
              type="password"
              showPasswordToggle
              value={credentialValue}
              onFocus={() => {
                if (isCredentialMasked) {
                  setCredentialValue("");
                  setIsCredentialMasked(false);
                }
              }}
              onChange={(e) => setCredentialValue(e.target.value)}
              sx={{
                "& .MuiInputBase-input": {
                  fontFamily: "monospace",
                },
              }}
            />
          </Grid>
          <Grid size={{ xs: 12 }}>
            <Stack spacing={1.5} width="100%" >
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
                    !!apiVersionError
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
    </>
  );
}
