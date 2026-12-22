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
import { Box, Button, MenuItem, Skeleton, Stack, Typography } from "@wso2/oxygen-ui";
import { AlertTriangle } from "@wso2/oxygen-ui-icons-react";
import { StateNotice, TextInput } from "@agent-management-platform/views";
import { SetupStep, type SetupAgentStepsPanelProps } from "@agent-management-platform/shared-component";
import { useAgentSetup } from "@agent-management-platform/api-client";
import { SharedPlaneOfflineAlert } from "../subComponents/SharedPlaneOfflineAlert";

type Language = "python" | "other";

/**
 * The Set up agent drawer's steps for sending the agent's traces with its
 * key, through amp-instrumentation (Python) or any OpenTelemetry SDK, to the
 * endpoint the observability module serves.
 */
export const SetupAgentStepsPanel = ({ apiKey, firstStep }: SetupAgentStepsPanelProps) => {
  const [language, setLanguage] = useState<Language>("python");
  const { data: setup, error: setupError, refetch: refetchSetup } = useAgentSetup(true);
  const endpoint = setup?.otlpEndpoint ?? "";
  const key = apiKey ?? "<your-agent-key>";
  const python = language === "python";
  // The endpoint failed to load and none is cached: its steps give way to an error.
  const setupFailed = !setup && !!setupError;
  // The endpoint is loading: its step is a skeleton, never a value to copy.
  const endpointLoading = !setup && !setupError && (
    <Skeleton variant="rounded" height={112} data-testid="setup-endpoint-loading" />
  );

  return (
    <Box sx={{ display: "flex", flexDirection: "column", gap: 3, width: "100%" }}>
      <Stack direction="row" justifyContent="space-between" alignItems="flex-end" gap={2}>
        <Typography variant="h5">
          {python ? "Zero-code Instrumentation Guide" : "OpenTelemetry Export Guide"}
        </Typography>
        <Box sx={{ minWidth: 160 }}>
          <TextInput
            select
            size="small"
            id="setup-agent-language"
            label="Language"
            // The select's own name: its label doesn't reach MUI's combobox.
            slotProps={{ select: { inputProps: { "aria-label": "Language" } } }}
            value={language}
            onChange={(e) => setLanguage(e.target.value as Language)}
          >
            <MenuItem value="python">Python</MenuItem>
            <MenuItem value="other">Other</MenuItem>
          </TextInput>
        </Box>
      </Stack>
      <SharedPlaneOfflineAlert />
      {python && (
        <SetupStep
          stepNumber={firstStep}
          title="Install ACP Instrumentation Package"
          code="pip install --upgrade amp-instrumentation"
          fieldId="install"
          description="Instruments your agent and exports its traces."
        />
      )}
      {python && endpointLoading}
      {python && setup && (
        <SetupStep
          stepNumber={firstStep + 1}
          title="Set environment variables"
          code={`export AMP_OTEL_ENDPOINT="${endpoint}"
export AMP_AGENT_API_KEY="${key}"`}
          fieldId="env"
          description={`Sends the agent's traces to ${endpoint} over OTLP/HTTP, with its API key.`}
        />
      )}
      {python && !setupFailed && (
        <SetupStep
          stepNumber={firstStep + 2}
          title="Run Agent with Instrumentation Enabled"
          code="amp-instrument <run_command>"
          fieldId="run"
          description="Replace <run_command> with your agent's start command. For example: amp-instrument python app.py"
        />
      )}
      {!python && endpointLoading}
      {!python && setup && (
        <SetupStep
          stepNumber={firstStep}
          title="Configure Your OTLP Exporter"
          code={`export OTEL_EXPORTER_OTLP_ENDPOINT="${endpoint}"
export OTEL_EXPORTER_OTLP_PROTOCOL="http/protobuf"
export OTEL_EXPORTER_OTLP_HEADERS="Authorization=Bearer%20${key}"`}
          fieldId="otlp-env"
          description={`Points any OpenTelemetry SDK's OTLP/HTTP exporter at ${endpoint}, with the API key as a bearer token (the space percent-encoded, as the variable requires). Emit spans using the OpenTelemetry GenAI semantic conventions.`}
        />
      )}
      {setupFailed && (
        <StateNotice
          compact
          tone="error"
          icon={AlertTriangle}
          title="Couldn't load the trace endpoint"
          description="The steps for sending traces need the observability module's endpoint."
          actions={
            <Button variant="contained" onClick={() => void refetchSetup()}>
              Try again
            </Button>
          }
        />
      )}
    </Box>
  );
};
