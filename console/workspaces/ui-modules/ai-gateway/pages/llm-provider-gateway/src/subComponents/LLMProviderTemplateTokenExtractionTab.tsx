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

import React, { useCallback, useEffect, useMemo, useState } from "react";
import { Alert, Box, Button, CircularProgress, Form, Grid, MenuItem, Stack } from "@wso2/oxygen-ui";
import {
  useGetLLMProviderTemplateGatewayConfig,
  useUpdateLLMProviderTemplateGatewayConfig,
} from "@agent-management-platform/api-client";
import { useFeatureManagement } from "@agent-management-platform/feature-management";
import { getErrorMessage } from "@agent-management-platform/shared-component";
import { FormGridSpacer, TextInput } from "@agent-management-platform/views";
import type {
  ExtractionIdentifierLocation,
  LLMProviderTemplateGatewayConfig,
  LLMProviderTemplateTabProps,
} from "@agent-management-platform/types";

// OpenAI's mappings: what a template with none saved yet is offered.
export const EXTRACTION_FIELDS = [
  { key: "promptTokens", label: "Prompt tokens", openai: { location: "payload", identifier: "$.usage.prompt_tokens" } },
  { key: "completionTokens", label: "Completion tokens", openai: { location: "payload", identifier: "$.usage.completion_tokens" } },
  { key: "totalTokens", label: "Total tokens", openai: { location: "payload", identifier: "$.usage.total_tokens" } },
  { key: "remainingTokens", label: "Remaining tokens", openai: { location: "header", identifier: "x-ratelimit-remaining-tokens" } },
  { key: "requestModel", label: "Request model", openai: { location: "payload", identifier: "$.model" } },
  { key: "responseModel", label: "Response model", openai: { location: "payload", identifier: "$.model" } },
] as const satisfies readonly {
  key: keyof LLMProviderTemplateGatewayConfig;
  label: string;
  openai: { location: ExtractionIdentifierLocation; identifier: string };
}[];

type ExtractionKey = (typeof EXTRACTION_FIELDS)[number]["key"];
type Mapping = { location: ExtractionIdentifierLocation; identifier: string };
type Mappings = Record<ExtractionKey, Mapping>;

const LOCATIONS: { value: ExtractionIdentifierLocation; label: string }[] = [
  { value: "payload", label: "Payload" },
  { value: "header", label: "Header" },
  { value: "queryParam", label: "Query parameter" },
  { value: "pathParam", label: "Path parameter" },
];

const hasMappings = (config: LLMProviderTemplateGatewayConfig | undefined): boolean =>
  EXTRACTION_FIELDS.some(({ key }) => !!config?.[key]?.identifier);

export const mappingsFromConfig = (
  config: LLMProviderTemplateGatewayConfig | undefined,
): Mappings =>
  Object.fromEntries(
    EXTRACTION_FIELDS.map(({ key, openai }) => {
      const saved = config?.[key];
      if (!hasMappings(config)) return [key, { ...openai }];
      const mapping = saved
        ? { location: saved.location, identifier: saved.identifier }
        : { location: "payload", identifier: "" };
      return [key, mapping];
    }),
  ) as Mappings;

/** The config to save: a mapping without an identifier is left out, which clears it. */
export const configFromMappings = (mappings: Mappings): LLMProviderTemplateGatewayConfig => {
  const config: LLMProviderTemplateGatewayConfig = {};
  for (const { key } of EXTRACTION_FIELDS) {
    const identifier = mappings[key].identifier.trim();
    if (identifier) config[key] = { location: mappings[key].location, identifier };
  }
  return config;
};

const sameMappings = (a: Mappings, b: Mappings): boolean =>
  EXTRACTION_FIELDS.every(
    ({ key }) =>
      a[key].location === b[key].location &&
      a[key].identifier.trim() === b[key].identifier.trim(),
  );

/**
 * Where the AI Gateway reads token counts and model names in the traffic of providers on a
 * template, which its cost tracking and token-based rate limits use.
 */
export const LLMProviderTemplateTokenExtractionTab: React.FC<LLMProviderTemplateTabProps> = ({
  orgName,
  template,
  lockReason,
}) => {
  const canWrite = useFeatureManagement().hasAccess("llm_provider_gateway_write");
  const params = { orgName, templateId: template.id };
  const { data: config, isLoading, error } = useGetLLMProviderTemplateGatewayConfig(params);
  const { mutateAsync: save, isPending, error: saveError } =
    useUpdateLLMProviderTemplateGatewayConfig();

  const saved = useMemo(() => mappingsFromConfig(config), [config]);
  const [mappings, setMappings] = useState<Mappings>(saved);
  useEffect(() => setMappings(saved), [saved]);

  const editable = canWrite && !lockReason;
  // OpenAI's mappings stand in until the template has its own; they still need saving.
  const unsavedDefaults = !isLoading && !hasMappings(config);
  const isDirty = !sameMappings(mappings, saved);

  const setMapping = useCallback((key: ExtractionKey, part: keyof Mapping, value: string) => {
    setMappings((current) => ({ ...current, [key]: { ...current[key], [part]: value } }));
  }, []);

  if (isLoading) {
    return (
      <Box sx={{ display: "flex", justifyContent: "center", alignItems: "center", minHeight: 240 }}>
        <CircularProgress aria-label="Loading token extraction" />
      </Box>
    );
  }
  if (error != null) {
    return (
      <Alert severity="error">
        Failed to load the token extraction settings. Refresh the page to try again.
      </Alert>
    );
  }

  return (
    <Stack spacing={3}>
      {lockReason ? (
        <Alert severity="info">{lockReason}</Alert>
      ) : unsavedDefaults ? (
        <Alert severity="info">
          This template has no token mappings yet. The fields show OpenAI&apos;s; save them, or
          change them to match the provider&apos;s responses.
        </Alert>
      ) : (
        <Alert severity="info">
          The AI Gateway reads token usage and model names with these mappings, for cost tracking
          and token-based rate limits. Gateways get a change when you save it.
        </Alert>
      )}
      {saveError != null && (
        <Alert severity="error">
          {getErrorMessage(saveError) || "Failed to save the token extraction settings."}
        </Alert>
      )}
      <Form.Section>
        <Form.Subheader>Token and model mappings</Form.Subheader>
        <Grid container spacing={2}>
          {EXTRACTION_FIELDS.map(({ key, label, openai }) => (
            <React.Fragment key={key}>
              <Grid size={{ xs: 12, md: 6, xl: 4 }}>
                <TextInput
                  label={`${label} identifier (optional)`}
                  id={`template-${key}-identifier`}
                  value={mappings[key].identifier}
                  onChange={(e) => setMapping(key, "identifier", e.target.value)}
                  placeholder={`e.g. ${openai.identifier}`}
                  disabled={!editable}
                />
              </Grid>
              <Grid size={{ xs: 12, md: 6, xl: 4 }}>
                <TextInput
                  select
                  label={`${label} location`}
                  id={`template-${key}-location`}
                  value={mappings[key].location}
                  onChange={(e) => setMapping(key, "location", e.target.value)}
                  disabled={!editable}
                >
                  {LOCATIONS.map((location) => (
                    <MenuItem key={location.value} value={location.value}>
                      {location.label}
                    </MenuItem>
                  ))}
                </TextInput>
              </Grid>
              <FormGridSpacer />
            </React.Fragment>
          ))}
        </Grid>
      </Form.Section>
      {editable && (
        <Box display="flex" gap={1} justifyContent="flex-start">
          <Button
            variant="outlined"
            disabled={!isDirty || isPending}
            onClick={() => setMappings(saved)}
          >
            Discard changes
          </Button>
          <Button
            variant="contained"
            disabled={(!isDirty && !unsavedDefaults) || isPending}
            onClick={() =>
              void save({ params, body: configFromMappings(mappings) }).catch(() => {
                // The mutation's error is shown above the form.
              })
            }
          >
            Save changes
          </Button>
        </Box>
      )}
    </Stack>
  );
};

export default LLMProviderTemplateTokenExtractionTab;
