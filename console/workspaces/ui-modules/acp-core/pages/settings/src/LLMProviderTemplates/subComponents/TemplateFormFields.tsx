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

import React, { useRef, useState } from "react";
import { Box, Button, Form, Grid, MenuItem, Stack, Typography } from "@wso2/oxygen-ui";
import { Upload } from "@wso2/oxygen-ui-icons-react";
import { FormGridSpacer, TextInput, useSnackBar } from "@agent-management-platform/views";
import { parseOpenApiSpecContent } from "@agent-management-platform/shared-component";
import {
  TEMPLATE_DESCRIPTION_MAX_LENGTH,
  TEMPLATE_HANDLE_MAX_LENGTH,
  TEMPLATE_NAME_MAX_LENGTH,
  TEMPLATE_SPEC_MAX_BYTES,
  isHttpUrl,
  isOpenApiSpec,
  specServerUrl,
  type AuthType,
  type TemplateFormValues,
} from "../form/templateForm";

const SHORT = { xs: 12, md: 6, xl: 4 } as const;
const LONG = { xs: 12, xl: 8 } as const;

interface TemplateFormFieldsProps {
  values: TemplateFormValues;
  errors: Partial<Record<keyof TemplateFormValues, string>>;
  /** The handle is chosen once, at create time. */
  handleEditable: boolean;
  /** Locks every field; descriptionEditable reopens the description (a managed template's). */
  readOnly?: boolean;
  descriptionEditable?: boolean;
  specReady: boolean;
  /** The file uploaded since the template was loaded, if any. */
  specFileName: string;
  onSpecApplied: (source: { endpointUrl?: string; fileName?: string; text?: string }) => void;
  onSpecRemoved: () => void;
  onFieldChange: (field: keyof TemplateFormValues, value: string) => void;
}

export const TemplateFormFields: React.FC<TemplateFormFieldsProps> = ({
  values,
  errors,
  handleEditable,
  readOnly = false,
  descriptionEditable = false,
  specReady,
  specFileName,
  onSpecApplied,
  onSpecRemoved,
  onFieldChange,
}) => {
  const { pushSnackBar } = useSnackBar();
  const fileInputRef = useRef<HTMLInputElement | null>(null);
  const [isFetchingSpec, setIsFetchingSpec] = useState(false);
  const [specUrlTouched, setSpecUrlTouched] = useState(false);

  const specUrl = values.openapiSpecUrl.trim();
  let specUrlError: string | undefined;
  if (specUrlTouched && specUrl) {
    if (!isHttpUrl(specUrl)) specUrlError = "Enter a valid http or https URL";
    else if (!specReady) specUrlError = "Fetch the specification to check the URL";
  }

  /** Applies a fetched or uploaded spec; false when the text is not an OpenAPI specification. */
  const applySpecText = (text: string, fileName?: string): boolean => {
    const spec = parseOpenApiSpecContent(text);
    if (!spec || !isOpenApiSpec(spec)) return false;
    const endpointUrl = specServerUrl(spec);
    onSpecApplied({ endpointUrl, fileName, text: fileName ? text : undefined });
    const what = fileName ? "uploaded" : "fetched";
    pushSnackBar(
      endpointUrl
        ? { message: `Specification ${what} and endpoint URL added.`, type: "success" }
        : { message: `Specification ${what}. Add the endpoint URL manually.`, type: "info" },
    );
    return true;
  };

  const fetchSpec = async () => {
    if (!specUrl || !isHttpUrl(specUrl)) return;
    setIsFetchingSpec(true);
    try {
      const response = await fetch(specUrl);
      if (!response.ok) throw new Error(response.statusText);
      if (!applySpecText(await response.text())) {
        pushSnackBar({
          message: "That URL did not return a valid OpenAPI specification.",
          type: "error",
        });
      }
    } catch {
      pushSnackBar({ message: "Could not fetch a specification from that URL.", type: "error" });
    } finally {
      setIsFetchingSpec(false);
      setSpecUrlTouched(true);
    }
  };

  const uploadSpec = async (event: React.ChangeEvent<HTMLInputElement>) => {
    const file = event.target.files?.[0];
    event.target.value = "";
    if (!file) return;
    if (file.size > TEMPLATE_SPEC_MAX_BYTES) {
      pushSnackBar({ message: "That file is larger than 10 MB.", type: "error" });
      return;
    }
    try {
      if (!applySpecText(await file.text(), file.name)) {
        pushSnackBar({
          message: "That file is not a valid OpenAPI specification (JSON or YAML).",
          type: "error",
        });
      }
    } catch {
      pushSnackBar({ message: "Failed to read the specification file.", type: "error" });
    }
  };

  const hasUpload = values.openapiSpec.trim() !== "";
  const uploadStatus = specFileName
    ? `Uploaded ${specFileName}. It replaces the specification URL.`
    : "An uploaded specification is saved with this template.";

  return (
    <Form.Stack spacing={3}>
      <Form.Section>
        <Form.Subheader>General</Form.Subheader>
        <Grid container spacing={2}>
          <Grid size={SHORT}>
            <TextInput
              label="Name"
              id="template-name"
              value={values.name}
              onChange={(e) => onFieldChange("name", e.target.value)}
              placeholder="e.g. Acme Inference"
              maxLength={TEMPLATE_NAME_MAX_LENGTH}
              hideCharacterCount={values.name.length < TEMPLATE_NAME_MAX_LENGTH - 20}
              disabled={readOnly}
              error={!!errors.name}
              helperText={errors.name}
            />
          </Grid>
          <Grid size={SHORT}>
            <TextInput
              label="Handle"
              id="template-handle"
              value={values.id}
              onChange={(e) => onFieldChange("id", e.target.value)}
              placeholder="e.g. acme-llm"
              maxLength={TEMPLATE_HANDLE_MAX_LENGTH}
              hideCharacterCount={values.id.length < TEMPLATE_HANDLE_MAX_LENGTH - 20}
              disabled={readOnly || !handleEditable}
              error={!!errors.id}
              helperText={
                errors.id ??
                (handleEditable ? "Providers refer to this handle. It can't be changed later." : undefined)
              }
            />
          </Grid>
          <FormGridSpacer />
          <Grid size={LONG}>
            <TextInput
              label="Description (optional)"
              id="template-description"
              value={values.description}
              onChange={(e) => onFieldChange("description", e.target.value)}
              placeholder="e.g. Acme's OpenAI-compatible inference API"
              maxLength={TEMPLATE_DESCRIPTION_MAX_LENGTH}
              hideCharacterCount={values.description.length < TEMPLATE_DESCRIPTION_MAX_LENGTH - 50}
              multiline
              minRows={3}
              maxRows={6}
              disabled={readOnly && !descriptionEditable}
              error={!!errors.description}
              helperText={errors.description}
            />
          </Grid>
        </Grid>
      </Form.Section>

      <Form.Section>
        <Form.Subheader>Connection</Form.Subheader>
        <Grid container spacing={2}>
          <Grid size={LONG}>
            <Stack
              direction={{ xs: "column", md: "row" }}
              spacing={1.5}
              alignItems={{ xs: "flex-start", md: "flex-end" }}
            >
              <Box sx={{ flexGrow: 1, width: "100%" }}>
                <TextInput
                  label="OpenAPI specification URL (optional)"
                  id="template-openapi"
                  value={values.openapiSpecUrl}
                  onChange={(e) => {
                    onFieldChange("openapiSpecUrl", e.target.value);
                    setSpecUrlTouched(false);
                  }}
                  onBlur={() => setSpecUrlTouched(true)}
                  placeholder="e.g. https://api.acme.example/openapi.json"
                  disabled={readOnly}
                  error={!!specUrlError || !!errors.openapiSpecUrl}
                  helperText={specUrlError ?? errors.openapiSpecUrl}
                />
              </Box>
              {!readOnly && (
                <Button
                  variant="outlined"
                  onClick={() => void fetchSpec()}
                  disabled={isFetchingSpec || !specUrl || !isHttpUrl(specUrl)}
                  sx={{
                    whiteSpace: { md: "nowrap" },
                    flexShrink: 0,
                    mb: { md: specUrlError ? 3 : 0 },
                  }}
                >
                  {isFetchingSpec ? "Fetching…" : "Fetch specification"}
                </Button>
              )}
            </Stack>
          </Grid>
          {(!readOnly || hasUpload) && (
            <Grid size={LONG}>
              <Stack
                direction={{ xs: "column", md: "row" }}
                spacing={1.5}
                alignItems={{ xs: "flex-start", md: "center" }}
              >
                {!readOnly && (
                  <Button
                    variant="outlined"
                    startIcon={<Upload size={16} />}
                    onClick={() => fileInputRef.current?.click()}
                    sx={{ whiteSpace: { md: "nowrap" }, flexShrink: 0 }}
                  >
                    {hasUpload ? "Replace specification file" : "Upload specification file"}
                  </Button>
                )}
                <Typography variant="body2" color="text.secondary" sx={{ flexGrow: 1 }}>
                  {hasUpload ? uploadStatus : "Or upload a JSON or YAML file, up to 10 MB."}
                </Typography>
                {!readOnly && hasUpload && (
                  <Button variant="text" color="error" onClick={onSpecRemoved}>
                    Remove
                  </Button>
                )}
              </Stack>
              <input
                ref={fileInputRef}
                type="file"
                hidden
                accept=".json,.yaml,.yml,application/json,application/yaml"
                aria-label="Specification file"
                onChange={(e) => void uploadSpec(e)}
              />
            </Grid>
          )}
          <Grid size={LONG}>
            <TextInput
              label="Endpoint URL"
              id="template-endpoint"
              value={values.endpointUrl}
              onChange={(e) => onFieldChange("endpointUrl", e.target.value)}
              placeholder="e.g. https://api.acme.example/v1"
              disabled={readOnly}
              error={!!errors.endpointUrl}
              helperText={errors.endpointUrl ?? "A new provider on this template starts with this URL."}
            />
          </Grid>
        </Grid>
      </Form.Section>

      <Form.Section>
        <Form.Subheader>Authentication</Form.Subheader>
        <Grid container spacing={2}>
          <Grid size={SHORT}>
            <TextInput
              select
              label="Type"
              id="template-auth-type"
              value={values.authType}
              onChange={(e) => onFieldChange("authType", e.target.value as AuthType)}
              disabled={readOnly}
            >
              <MenuItem value="api-key">API key</MenuItem>
              <MenuItem value="none">None</MenuItem>
            </TextInput>
          </Grid>
          <FormGridSpacer columns={8} />
          {values.authType === "api-key" && (
            <>
              <Grid size={SHORT}>
                <TextInput
                  label="Header (optional)"
                  id="template-auth-header"
                  value={values.authHeader}
                  onChange={(e) => onFieldChange("authHeader", e.target.value)}
                  placeholder="e.g. Authorization"
                  disabled={readOnly}
                />
              </Grid>
              <Grid size={SHORT}>
                <TextInput
                  label="Value prefix (optional)"
                  id="template-auth-prefix"
                  value={values.authValuePrefix}
                  onChange={(e) => onFieldChange("authValuePrefix", e.target.value)}
                  placeholder="e.g. Bearer "
                  disabled={readOnly}
                />
              </Grid>
            </>
          )}
        </Grid>
      </Form.Section>

      <Form.Section>
        <Form.Subheader>Appearance</Form.Subheader>
        <Grid container spacing={2}>
          <Grid size={LONG}>
            <TextInput
              label="Logo URL (optional)"
              id="template-logo"
              value={values.logoUrl}
              onChange={(e) => onFieldChange("logoUrl", e.target.value)}
              placeholder="e.g. https://acme.example/logo.png"
              disabled={readOnly}
              error={!!errors.logoUrl}
              helperText={errors.logoUrl}
            />
          </Grid>
        </Grid>
      </Form.Section>
    </Form.Stack>
  );
};

export default TemplateFormFields;
