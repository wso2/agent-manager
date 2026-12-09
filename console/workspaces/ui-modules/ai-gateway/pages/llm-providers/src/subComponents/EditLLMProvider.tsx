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

import React, { useCallback, useMemo, useState } from "react";
import {
  Alert,
  Box,
  Button,
  Collapse,
  Form,
  Grid,
  Skeleton,
  Stack,
  Typography,
} from "@wso2/oxygen-ui";
import {
  getErrorMessage,
  useUnsavedChangesGuard,
  editLLMProviderSchema,
  type EditLLMProviderFormValues,
  LLM_PROVIDER_NAME_MAX_LENGTH,
  LLM_PROVIDER_DESCRIPTION_MAX_LENGTH,
  ModelsOnlyCheckbox,
  RESERVED_CONTEXT_MESSAGE,
  isReservedModelContext,
} from "@agent-management-platform/shared-component";
import {
  GatewayManagedNotice,
  PageLayout,
  TextInput,
  useFormValidation,
  LoadErrorNotice,
} from "@agent-management-platform/views";
import {
  modelErrorFromError,
  useGetLLMProvider,
  useUpdateLLMProvider,
} from "@agent-management-platform/api-client";
import {
  absoluteRouteMap,
  INPUT_LIMITS,
  type LLMProviderExposure,
  type LLMProviderResponse,
} from "@agent-management-platform/types";
import { useModelsFeatureOn } from "../hooks/useModelsPageAvailable";
import {
  isModelsOnly,
  PROVIDER_ROUTE_IN_USE,
  RESERVED_CONTEXT,
} from "../utils/modelUsage";

const CONTEXT_PATTERN = /^\/([a-zA-Z0-9_\-/]*[^/])?$/;

/** A provider's own route needs a real context: not empty, not the root. */
const hasRouteContext = (context: string | undefined) =>
  !!context && context !== "/" && CONTEXT_PATTERN.test(context);

function toContextPath(name: string): string {
  const slug = name
    .toLowerCase()
    .trim()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "");
  return slug ? `/${slug}` : "";
}

/** Checks a context path for a provider's own route; null when it is fine. */
export function validateRouteContext(context: string): string | null {
  const v = context.trim();
  if (!v) return "Context path is required for a provider with its own route";
  if (v === "/" || !CONTEXT_PATTERN.test(v)) {
    return "Context must start with / and have no trailing slash (e.g. /my-provider)";
  }
  if (isReservedModelContext(v)) return RESERVED_CONTEXT_MESSAGE;
  return null;
}
import { generatePath, useNavigate, useParams } from "react-router-dom";
import { GATEWAY_MANAGED_MESSAGES } from "../utils/gatewayManaged";

interface EditLLMProviderFormProps {
  provider: LLMProviderResponse;
  orgId: string;
  providerId: string;
  viewHref: string;
}

function EditLLMProviderForm({
  provider,
  orgId,
  providerId,
  viewHref,
}: EditLLMProviderFormProps) {
  const navigate = useNavigate();
  const modelsFeatureOn = useModelsFeatureOn();
  const savedExposure: LLMProviderExposure = provider.exposure ?? "route";
  // Offered while Models are on, and always for a models-only provider so it can get a route back.
  const showExposure = modelsFeatureOn || isModelsOnly(provider.exposure);
  const [formData, setFormData] = useState<EditLLMProviderFormValues>({
    name: provider.name ?? "",
    description: provider.description ?? "",
  });
  const [exposure, setExposure] = useState<LLMProviderExposure>(savedExposure);
  // A provider gaining a route needs a context; a models-only one may have none.
  const needsContext = exposure === "route" && !hasRouteContext(provider.context);
  const [initialContext] = useState(() =>
    hasRouteContext(provider.context) ? provider.context : toContextPath(provider.name ?? ""),
  );
  const [context, setContext] = useState(initialContext);
  const [contextError, setContextError] = useState<string | null>(null);
  const [saveError, setSaveError] = useState<string | null>(null);
  const [initialSnapshot] = useState(() =>
    JSON.stringify({
      formData,
      exposure: savedExposure,
      context:
        savedExposure === "route" && !hasRouteContext(provider.context) ? initialContext : "",
    }),
  );

  const { errors, validateForm, setFieldError, validateField } =
    useFormValidation<EditLLMProviderFormValues>(editLLMProviderSchema);

  const [lastSubmittedValidationErrors, setLastSubmittedValidationErrors] =
    useState<Partial<Record<keyof EditLLMProviderFormValues, string>>>({});

  const { mutateAsync: updateProvider, isPending: isUpdating } =
    useUpdateLLMProvider({ quietCodes: [PROVIDER_ROUTE_IN_USE, RESERVED_CONTEXT] });

  const isDirty = useMemo(
    () =>
      JSON.stringify({ formData, exposure, context: needsContext ? context : "" }) !==
      initialSnapshot,
    [initialSnapshot, formData, exposure, context, needsContext],
  );
  const { allowNavigation } = useUnsavedChangesGuard(isDirty);

  const handleFieldChange = useCallback(
    (field: keyof EditLLMProviderFormValues, value: string) => {
      setFormData((prev) => {
        const next = { ...prev, [field]: value };
        const fieldError = validateField(field, next[field], next);
        setFieldError(field, fieldError);
        return next;
      });
    },
    [setFieldError, validateField],
  );

  const handleCancel = () => allowNavigation(() => navigate(viewHref));

  const handleSubmit = useCallback(
    async (e: React.FormEvent) => {
      e.preventDefault();
      // A gateway's provider keeps the name the gateway gave it, which this form's rules may
      // not accept.
      const schema = provider.readOnly
        ? editLLMProviderSchema.omit({ name: true })
        : editLLMProviderSchema;
      const result = schema.safeParse(formData);
      if (!result.success) {
        const fieldErrors: Partial<Record<keyof EditLLMProviderFormValues, string>> = {};
        result.error.issues.forEach((issue) => {
          if (issue.path[0]) {
            fieldErrors[issue.path[0] as keyof EditLLMProviderFormValues] =
              issue.message;
          }
        });
        setLastSubmittedValidationErrors(fieldErrors);
        validateForm(formData); // syncs errors to form fields
        return;
      }
      if (needsContext) {
        const err = validateRouteContext(context);
        setContextError(err);
        if (err) return;
      }
      setLastSubmittedValidationErrors({});
      setSaveError(null);

      try {
        await updateProvider({
          params: { orgName: orgId, providerId },
          body: {
            ...provider,
            name: provider.readOnly ? provider.name : formData.name.trim(),
            // Sent even when empty: an omitted description keeps the stored one.
            description: formData.description?.trim() ?? "",
            ...(exposure !== savedExposure ? { exposure } : {}),
            ...(needsContext ? { context: context.trim() } : {}),
          },
        });
        allowNavigation(() => navigate(viewHref));
      } catch (err) {
        const refused = modelErrorFromError(err);
        if (refused?.code === PROVIDER_ROUTE_IN_USE) {
          setSaveError(
            "LLM proxies use this provider's route, so it can't become Models only. " +
              "Remove it from those proxies and agent LLM configurations first, then try again.",
          );
        } else if (refused?.code === RESERVED_CONTEXT) {
          setContextError(refused.message || RESERVED_CONTEXT_MESSAGE);
        } else {
          setSaveError(getErrorMessage(err) || "Failed to update LLM provider");
        }
      }
    },
    [formData, validateForm, updateProvider, orgId, providerId, provider,
      allowNavigation, navigate, viewHref, needsContext, context, savedExposure, exposure],
  );

  const validationErrorsList = Object.values(lastSubmittedValidationErrors).filter(
    Boolean,
  );
  const hasValidationErrors = validationErrorsList.length > 0;

  return (
    <form onSubmit={handleSubmit}>
      <Stack spacing={3}>
        {provider.readOnly && (
          <GatewayManagedNotice message={GATEWAY_MANAGED_MESSAGES.providerEditable} />
        )}
        {saveError && (
          <Alert severity="error">
            <Typography variant="body2">{saveError}</Typography>
          </Alert>
        )}

        <Collapse in={hasValidationErrors} timeout="auto" unmountOnExit>
          <Alert severity="error" sx={{ mb: 2 }}>
            {validationErrorsList.map((error, index) => (
              <Box key={index}>{error}</Box>
            ))}
          </Alert>
        </Collapse>

        <Form.Stack spacing={3}>
          <Grid container spacing={2}>
            <Grid size={{ xs: 12, md: 12, xl: 8 }}>
              <TextInput
                label="Name"
                maxLength={LLM_PROVIDER_NAME_MAX_LENGTH}
                hideCharacterCount={
                  formData.name.length < LLM_PROVIDER_NAME_MAX_LENGTH
                }
                value={formData.name}
                onChange={(e) => handleFieldChange("name", e.target.value)}
                placeholder="e.g., Production OpenAI"
                error={Boolean(errors.name)}
                helperText={errors.name}
                disabled={isUpdating || provider.readOnly}
              />
            </Grid>
            <Grid size={{ xs: 12, md: 12, xl: 8 }}>
              <TextInput
                label="Description (optional)"
                multiline
                minRows={2}
                maxLength={LLM_PROVIDER_DESCRIPTION_MAX_LENGTH}
                hideCharacterCount={
                  (formData.description?.length ?? 0) <
                  LLM_PROVIDER_DESCRIPTION_MAX_LENGTH
                }
                value={formData.description}
                onChange={(e) =>
                  handleFieldChange("description", e.target.value)
                }
                placeholder="Optional description"
                error={Boolean(errors.description)}
                helperText={errors.description}
                disabled={isUpdating}
              />
            </Grid>
          </Grid>
        </Form.Stack>

        {showExposure && (
          <Form.Stack spacing={1.5}>
            <ModelsOnlyCheckbox
              checked={exposure === "none"}
              onChange={(checked) => setExposure(checked ? "none" : "route")}
              disabled={isUpdating}
              note={
                exposure === "none" && savedExposure === "route"
                  ? "A provider that LLM proxies or agent configurations use can't switch."
                  : undefined
              }
            />
            {needsContext && (
              <Grid container spacing={2}>
                <Grid size={{ xs: 12, md: 12, xl: 8 }}>
                  <TextInput
                    label="Context path"
                    maxLength={INPUT_LIMITS.PATH}
                    hideCharacterCount={context.length < INPUT_LIMITS.PATH}
                    value={context}
                    onChange={(e) => {
                      setContext(e.target.value);
                      if (contextError) setContextError(validateRouteContext(e.target.value));
                    }}
                    placeholder="e.g. /my-provider"
                    error={Boolean(contextError)}
                    helperText={
                      contextError ??
                      "The provider's own route. Can't be /openai/v1: the default model endpoint uses it."
                    }
                    disabled={isUpdating}
                  />
                </Grid>
              </Grid>
            )}
          </Form.Stack>
        )}

        <Box display="flex" gap={1} mt={2}>
          <Button
            variant="outlined"
            color="inherit"
            onClick={handleCancel}
            disabled={isUpdating}
          >
            Cancel
          </Button>
          <Button
            type="submit"
            variant="contained"
            color="primary"
            disabled={isUpdating}
          >
            {isUpdating ? "Saving..." : "Save"}
          </Button>
        </Box>
      </Stack>
    </form>
  );
}

export function EditLLMProvider() {
  const { orgId = "", providerId = "" } = useParams<{
    orgId: string;
    providerId: string;
  }>();
  const { data: provider, isLoading, error, refetch } = useGetLLMProvider({
    orgName: orgId,
    providerId,
  });
  const viewHref = generatePath(
    absoluteRouteMap.children.org.children.llmProviders.children.view.path,
    { orgId, providerId },
  );

  return (
    <PageLayout
      title="Edit LLM Provider"
      disableIcon
      backHref={viewHref}
      backLabel="Back to LLM provider"
    >
      {isLoading ? (
        <Skeleton variant="rounded" width="100%" height={300} />
      ) : !provider ? (
        <LoadErrorNotice
          entityLabel="LLM provider"
          error={error}
          onRetry={() => refetch()}
          backHref={generatePath(
            absoluteRouteMap.children.org.children.llmProviders.path,
            { orgId },
          )}
          backLabel="Back to LLM providers"
        />
      ) : (
        <EditLLMProviderForm
          provider={provider}
          orgId={orgId}
          providerId={providerId}
          viewHref={viewHref}
        />
      )}
    </PageLayout>
  );
}

export default EditLLMProvider;
