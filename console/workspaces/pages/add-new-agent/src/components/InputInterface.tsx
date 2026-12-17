/**
 * Copyright (c) (2025-2026), Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs licenses this file to you under the Apache License,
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
  Alert,
  Box,
  Typography,
  Form,
  Grid,
  Stack,
} from "@wso2/oxygen-ui";
import { useCallback } from "react";
import { SelectionDetails } from "./SelectionDetails";
import type { CreateAgentFormValues } from "../form/schema";
import {
  type InputInterfaceType,
  INPUT_LIMITS,
  a2aTransportPaths,
  READINESS_CHECK_DEFAULTS,
  suggestedHealthCheckPath,
} from "@agent-management-platform/types";
import { HealthCheckFields } from "@agent-management-platform/shared-component";
import { AgentTypeIcon, selectionGridSx, SelectionCard, TextInput, FormGridSpacer } from "@agent-management-platform/views";

const A2A_BASE_PATH_HELP =
  "Where your agent serves A2A. Leave empty for /rpc (JSON-RPC) and /rest (HTTP+JSON).";

/** Where the gateway will publish the agent's bindings, followed by where its card is served. */
const A2ATransportSummary = ({ basePath }: { basePath?: string }) => {
  const { jsonrpc, httpJson } = a2aTransportPaths(basePath);
  return (
    <>
      {jsonrpc === httpJson ? (
        <>Both A2A transports at <strong>{jsonrpc}</strong>. </>
      ) : (
        <>
          The gateway exposes JSON-RPC at <strong>{jsonrpc}</strong> and HTTP+JSON at{" "}
          <strong>{httpJson}</strong>.{" "}
        </>
      )}
      The agent&apos;s own card is served at the well-known path.
    </>
  );
};

interface InputInterfaceProps {
  formData: CreateAgentFormValues;
  setFormData: React.Dispatch<React.SetStateAction<CreateAgentFormValues>>;
  errors: Record<string, string | undefined>;
  setFieldError: (
    field: keyof CreateAgentFormValues,
    error: string | undefined
  ) => void;
  validateField: (
    field: keyof CreateAgentFormValues,
    value: unknown,
    fullData?: CreateAgentFormValues
  ) => string | undefined;
}

const inputInterfaces: Array<{
  label: string;
  /** One line shown on the card. */
  description: string;
  /** The full explanation, shown as the description's tooltip. */
  fullDescription: string;
  value: InputInterfaceType;
}> = [
  {
    label: "Chat agent",
    description: "/chat endpoint, port 8000",
    fullDescription: "Standard chat interface with /chat endpoint on port 8000",
    value: "DEFAULT",
  },
  {
    label: "Custom API agent",
    description: "Your OpenAPI spec and port",
    fullDescription:
      "Custom HTTP API with user-specified OpenAPI specification and port configuration",
    value: "CUSTOM",
  },
  {
    label: "A2A agent",
    description: "Serves its own agent card",
    fullDescription:
      "Speaks the A2A protocol. The agent serves its own agent card; the gateway exposes both A2A transports.",
    value: "A2A",
  },
];

export const InputInterface = ({
  formData,
  setFormData,
  errors,
  setFieldError,
  validateField,
}: InputInterfaceProps) => {
  const handleFieldChange = useCallback(
    (field: keyof CreateAgentFormValues, value: unknown) => {
      // First update the form data
      let newData: CreateAgentFormValues | null = null;
      setFormData(prevData => {
        newData = { ...prevData, [field]: value } as CreateAgentFormValues;
        return newData;
      });
      // Then validate with the full updated data and set error (side effect outside updater)
      if (newData) {
        const error = validateField(field, value, newData);
        setFieldError(field, error);
      }
    },
    [setFormData, validateField, setFieldError]
  );

  const handleSelect = useCallback(
    (value: InputInterfaceType) => {
      // Compute new data outside the updater
      setFormData(prevData => {
        const newData = {
          ...prevData,
          interfaceType: value,
          ...(value === "DEFAULT" ? {
            openApiPath: "",
            port: "" as unknown as number,
            basePath: "/",
          } : {}),
          // "/" is the custom API default; for A2A it would publish both bindings at the
          // root, so an A2A agent starts with no base path: /rpc and /rest.
          // Clicking the selected card again keeps what was typed.
          ...(value === "A2A" && prevData.interfaceType !== "A2A" ? { basePath: "" } : {}),
        };
        return newData;
      });

      // Perform all validations outside the updater
      setFormData(currentData => {
        const error = validateField('interfaceType', value, currentData);
        setFieldError('interfaceType', error);
        
        switch (value) {
          case 'CUSTOM': {
            const portError = validateField('port', currentData.port, currentData);
            setFieldError('port', portError);

            const openApiError = validateField('openApiPath', currentData.openApiPath, currentData);
            setFieldError('openApiPath', openApiError);

            const basePathError = validateField('basePath', currentData.basePath, currentData);
            setFieldError('basePath', basePathError);
            break;
          }
          case 'A2A': {
            // An A2A agent declares a port like a custom API and serves its own
            // agent card, so it has no OpenAPI document. Its base path is optional.
            const portError = validateField('port', currentData.port, currentData);
            setFieldError('port', portError);

            setFieldError('openApiPath', undefined);
            setFieldError('basePath', undefined);
            break;
          }
          default:
            // DEFAULT: the platform fixes the port and paths.
            setFieldError('port', undefined);
            setFieldError('openApiPath', undefined);
            setFieldError('basePath', undefined);
        }
        
        return currentData;
      });
    },
    [setFormData, validateField, setFieldError]
  );

  const handlePortChange = useCallback(
    (e: React.ChangeEvent<HTMLInputElement>) => {
      const next = e.target.value;
      if (/^\d*$/.test(next)) {
        handleFieldChange('port', next === "" ? ("" as unknown as number) : Number(next));
      }
    },
    [handleFieldChange]
  );

  return (
    <Stack spacing={2}>
      <Typography variant="subtitle1">Agent Type</Typography>
      <Typography variant="body2" color="text.secondary">
        How your agent receives requests
      </Typography>
      <Form.Stack spacing={2}>
        <Box role="radiogroup" aria-label="Agent type" sx={selectionGridSx()}>
          {inputInterfaces.map(({ label, description, fullDescription, value }) => (
            <SelectionCard
              key={value}
              icon={<AgentTypeIcon type={value} size={18} />}
              title={label}
              description={description}
              fullDescription={fullDescription}
              selected={formData.interfaceType === value}
              onSelect={() => handleSelect(value)}
            />
          ))}
        </Box>
        {formData.interfaceType === "DEFAULT" && (
          <Alert severity="info">
            Uses the standard chat interface: <strong>POST /chat</strong> on
            port <strong>8000</strong>
            <br />
            Request:{" "}
            <code>{`{message: string, session_id: string, context: JSON}`}</code>
            <br />
            Response: <code>{`{response: string}`}</code>
          </Alert>
        )}
        <SelectionDetails open={formData.interfaceType === "CUSTOM"} title="Custom API configuration">
          <Grid container spacing={2}>
            <Grid size={{ xs: 12, md: 6, xl: 4 }}>
              <TextInput
                label="OpenAPI Spec Path"
                id="openApiPath"
                maxLength={INPUT_LIMITS.PATH}
                hideCharacterCount={(formData.openApiPath?.length ?? 0) < INPUT_LIMITS.PATH}
                placeholder="/openapi.yaml"
                value={formData.openApiPath || ''}
                onChange={(e) => handleFieldChange('openApiPath', e.target.value)}
                error={!!errors.openApiPath}
                helperText={
                  errors.openApiPath ||
                  "Path to OpenAPI schema file in your repository"
                }
              />
            </Grid>
            <Grid size={{ xs: 12, md: 6, xl: 4 }}>
              <TextInput
                label="Port"
                id="port"
                placeholder="8080"
                value={formData.port ?? ''}
                onChange={handlePortChange}
                type="number"
                error={!!errors.port}
                helperText={
                  errors.port ||
                  (formData.port ? undefined : "Port is required")
                }
              />
            </Grid>
            <FormGridSpacer />
            <Grid size={{ xs: 12, md: 6, xl: 4 }}>
              <TextInput
                label="Base Path"
                id="basePath"
                maxLength={INPUT_LIMITS.PATH}
                hideCharacterCount={(formData.basePath?.length ?? 0) < INPUT_LIMITS.PATH}
                placeholder="/"
                value={formData.basePath || ''}
                onChange={(e) => handleFieldChange('basePath', e.target.value)}
                error={!!errors.basePath}
                helperText={
                  errors.basePath ||
                  "API base path (e.g., / or /api/v1)"
                }
              />
            </Grid>
          </Grid>
        </SelectionDetails>
        <SelectionDetails open={formData.interfaceType === "A2A"} title="A2A configuration">
          <Form.Stack spacing={2}>
            <Alert severity="info">
              <A2ATransportSummary basePath={formData.basePath} />
            </Alert>
            <Grid container spacing={2}>
              <Grid size={{ xs: 12, md: 6, xl: 4 }}>
                <TextInput
                  label="Port"
                  id="port"
                  placeholder="9099"
                  value={formData.port ?? ''}
                  onChange={handlePortChange}
                  type="number"
                  error={!!errors.port}
                  helperText={
                    errors.port ||
                    (formData.port ? undefined : "Port is required")
                  }
                />
              </Grid>
              <Grid size={{ xs: 12, md: 6, xl: 4 }}>
                <TextInput
                  label="Base Path (optional)"
                  id="a2aBasePath"
                  maxLength={INPUT_LIMITS.PATH}
                  hideCharacterCount={(formData.basePath?.length ?? 0) < INPUT_LIMITS.PATH}
                  placeholder="/rpc and /rest"
                  value={formData.basePath || ''}
                  onChange={(e) => handleFieldChange('basePath', e.target.value)}
                  error={!!errors.basePath}
                  helperText={errors.basePath || A2A_BASE_PATH_HELP}
                />
              </Grid>
            </Grid>
          </Form.Stack>
        </SelectionDetails>
        {/* Only readiness is set here, with today's wait times; Configure Build has the
            startup and liveness checks and the wait times. */}
        <HealthCheckFields
          checkName="readiness"
          title="Readiness check"
          description="How Kubernetes decides the agent is ready for traffic. TCP checks the port is open."
          value={formData.healthChecks?.readiness}
          onChange={(readiness) =>
            handleFieldChange('healthChecks', readiness ? { readiness } : undefined)
          }
          defaults={READINESS_CHECK_DEFAULTS}
          suggestedPath={suggestedHealthCheckPath(formData.interfaceType, formData.basePath)}
          // A chat agent always listens on 8000; the others on the port set above.
          agentPort={formData.interfaceType === "DEFAULT" ? 8000 : formData.port}
          showEnabledSwitch={false}
          showWaitTimes={false}
        />
      </Form.Stack>
    </Stack>
  );
};
