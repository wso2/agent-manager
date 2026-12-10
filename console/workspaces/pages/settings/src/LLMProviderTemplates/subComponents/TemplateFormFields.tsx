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

import React, { useRef, useState } from "react";
import {
  Accordion,
  AccordionDetails,
  AccordionSummary,
  Box,
  Button,
  Divider,
  Form,
  Grid,
  MenuItem,
  Stack,
  Typography,
} from "@wso2/oxygen-ui";
import { ChevronDown } from "@wso2/oxygen-ui-icons-react";
import { TextInput, useSnackBar } from "@agent-management-platform/views";
import { parseOpenApiSpecContent } from "@agent-management-platform/shared-component";
import type { ExtractionIdentifierLocation } from "@agent-management-platform/types";
import {
  EXTRACTION_FIELDS,
  EXTRACTION_LOCATIONS,
  TEMPLATE_DESCRIPTION_MAX_LENGTH,
  TEMPLATE_HANDLE_MAX_LENGTH,
  TEMPLATE_NAME_MAX_LENGTH,
  isHttpUrl,
  isOpenApiSpec,
  specServerUrl,
  type AuthType,
  type ExtractionKey,
  type TemplateFormValues,
} from "../form/templateForm";

type ScalarField = Exclude<keyof TemplateFormValues, "extraction">;

interface TemplateFormFieldsProps {
  values: TemplateFormValues;
  errors: Partial<Record<keyof TemplateFormValues, string>>;
  /** The handle is chosen once, at create time. */
  handleEditable: boolean;
  readOnly?: boolean;
  /** Opens the Advanced section on first render (detail pages show the saved mappings). */
  advancedDefaultExpanded?: boolean;
  specFileName: string;
  specReady: boolean;
  onSpecApplied: (source: { fileName?: string; text?: string; endpointUrl?: string }) => void;
  onFieldChange: (field: ScalarField, value: string) => void;
  onExtractionChange: (
    key: ExtractionKey,
    part: "location" | "identifier",
    value: string,
  ) => void;
}

const ADVANCED_FIELDS: (keyof TemplateFormValues)[] = ["logoUrl", "extraction"];

export const TemplateFormFields: React.FC<TemplateFormFieldsProps> = ({
  values,
  errors,
  handleEditable,
  readOnly = false,
  advancedDefaultExpanded = false,
  specFileName,
  specReady,
  onSpecApplied,
  onFieldChange,
  onExtractionChange,
}) => {
  const { pushSnackBar } = useSnackBar();
  const fileInputRef = useRef<HTMLInputElement | null>(null);
  const [isFetchingSpec, setIsFetchingSpec] = useState(false);
  const [specUrlTouched, setSpecUrlTouched] = useState(false);
  const [advancedOpen, setAdvancedOpen] = useState(advancedDefaultExpanded);
  // Keep the section open while a field inside it has an error, so the error is seen.
  const advancedHasError = ADVANCED_FIELDS.some((field) => !!errors[field]);

  const specUrl = values.openapiSpecUrl.trim();
  let specUrlError: string | undefined;
  if (specUrlTouched && specUrl) {
    if (!isHttpUrl(specUrl)) specUrlError = "Enter a valid http or https URL.";
    else if (!specReady) specUrlError = "Fetch the specification to check the URL.";
  }

  const applySpecText = (text: string, fileName?: string): boolean => {
    const spec = parseOpenApiSpecContent(text);
    if (!spec || !isOpenApiSpec(spec)) return false;
    const endpointUrl = specServerUrl(spec);
    onSpecApplied({ fileName, text: fileName ? text : undefined, endpointUrl });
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

  return (
    <Form.Stack spacing={3}>
      <Form.Section>
        <Form.Subheader>General</Form.Subheader>
        <Grid container spacing={2}>
          <Grid size={{ xs: 12, md: 8 }}>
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
          <Grid size={{ xs: 12, md: 4 }}>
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
                (handleEditable
                  ? "Providers use this handle. It can't be changed later."
                  : undefined)
              }
            />
          </Grid>
          <Grid size={{ xs: 12 }}>
            <TextInput
              label="Description (optional)"
              id="template-description"
              value={values.description}
              onChange={(e) => onFieldChange("description", e.target.value)}
              placeholder="e.g. Acme's OpenAI-compatible inference API"
              maxLength={TEMPLATE_DESCRIPTION_MAX_LENGTH}
              hideCharacterCount={
                values.description.length < TEMPLATE_DESCRIPTION_MAX_LENGTH - 50
              }
              multiline
              minRows={3}
              maxRows={6}
              disabled={readOnly}
              error={!!errors.description}
              helperText={errors.description}
            />
          </Grid>
        </Grid>
      </Form.Section>

      <Form.Section>
        <Form.Subheader>OpenAPI specification (optional)</Form.Subheader>
        <Stack spacing={1.5}>
          <Stack direction="row" spacing={1.5} alignItems="flex-start">
            <Box sx={{ flexGrow: 1 }}>
              <TextInput
                id="template-openapi"
                aria-label="OpenAPI specification URL"
                value={values.openapiSpecUrl}
                onChange={(e) => {
                  onFieldChange("openapiSpecUrl", e.target.value);
                  setSpecUrlTouched(false);
                }}
                onBlur={() => setSpecUrlTouched(true)}
                placeholder="e.g. https://api.openai.com/openapi.json"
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
                sx={{ whiteSpace: "nowrap", flexShrink: 0 }}
              >
                {isFetchingSpec ? "Fetching…" : "Fetch specification"}
              </Button>
            )}
          </Stack>
          {!readOnly && (
            <>
              <Divider>Or</Divider>
              <Button
                variant="outlined"
                fullWidth
                onClick={() => fileInputRef.current?.click()}
              >
                {specFileName
                  ? `Uploaded: ${specFileName}`
                  : values.openapiSpec.trim()
                    ? "Uploaded specification saved. Upload another to replace it"
                    : "Upload your specification"}
              </Button>
              <input
                ref={fileInputRef}
                type="file"
                hidden
                accept=".json,.yaml,.yml"
                onChange={(e) => void uploadSpec(e)}
              />
            </>
          )}
          <TextInput
            label="Endpoint URL"
            id="template-endpoint"
            required
            value={values.endpointUrl}
            onChange={(e) => onFieldChange("endpointUrl", e.target.value)}
            placeholder="e.g. https://api.openai.com/v1"
            disabled={readOnly}
            error={!!errors.endpointUrl}
            helperText={errors.endpointUrl}
          />
        </Stack>
      </Form.Section>

      <Accordion
        disableGutters
        expanded={advancedOpen || advancedHasError}
        onChange={(_, expanded) => setAdvancedOpen(expanded)}
        sx={{
          border: "1px solid",
          borderColor: "divider",
          borderRadius: 1,
          "&:before": { display: "none" },
        }}
      >
        <AccordionSummary expandIcon={<ChevronDown size={18} />}>
          <Box>
            <Typography variant="subtitle1">Advanced</Typography>
            <Typography variant="body2" color="text.secondary">
              Token and model mapping, authentication and logo. Defaults to OpenAI.
            </Typography>
          </Box>
        </AccordionSummary>
        <AccordionDetails>
          <Grid container spacing={2}>
            {EXTRACTION_FIELDS.map(({ key, label, defaultValue }) => (
              <React.Fragment key={key}>
                <Grid size={{ xs: 12, md: 8 }}>
                  <TextInput
                    label={`${label} identifier`}
                    id={`template-${key}-identifier`}
                    value={values.extraction[key].identifier}
                    onChange={(e) => onExtractionChange(key, "identifier", e.target.value)}
                    placeholder={`e.g. ${defaultValue.identifier}`}
                    disabled={readOnly}
                  />
                </Grid>
                <Grid size={{ xs: 12, md: 4 }}>
                  <TextInput
                    select
                    label={`${label} location`}
                    id={`template-${key}-location`}
                    value={values.extraction[key].location}
                    onChange={(e) =>
                      onExtractionChange(
                        key,
                        "location",
                        e.target.value as ExtractionIdentifierLocation,
                      )
                    }
                    disabled={readOnly}
                  >
                    {EXTRACTION_LOCATIONS.map((location) => (
                      <MenuItem key={location.value} value={location.value}>
                        {location.label}
                      </MenuItem>
                    ))}
                  </TextInput>
                </Grid>
              </React.Fragment>
            ))}

            <Grid size={{ xs: 12 }}>
              <Divider sx={{ my: 1 }} />
            </Grid>
            <Grid size={{ xs: 12, md: 4 }}>
              <TextInput
                select
                label="Authentication"
                id="template-auth-type"
                value={values.authType}
                onChange={(e) => onFieldChange("authType", e.target.value as AuthType)}
                disabled={readOnly}
              >
                <MenuItem value="api-key">API key</MenuItem>
                <MenuItem value="none">None</MenuItem>
              </TextInput>
            </Grid>
            {values.authType === "api-key" && (
              <>
                <Grid size={{ xs: 12, md: 4 }}>
                  <TextInput
                    label="Header (optional)"
                    id="template-auth-header"
                    value={values.authHeader}
                    onChange={(e) => onFieldChange("authHeader", e.target.value)}
                    placeholder="e.g. Authorization"
                    disabled={readOnly}
                  />
                </Grid>
                <Grid size={{ xs: 12, md: 4 }}>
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
            <Grid size={{ xs: 12 }}>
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
        </AccordionDetails>
      </Accordion>
    </Form.Stack>
  );
};

export default TemplateFormFields;
