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
  Box,
  Checkbox,
  Form,
  FormControlLabel,
  Skeleton,
  Stack,
  Typography,
} from "@wso2/oxygen-ui";
import type { ModelEndpointDocument } from "@agent-management-platform/types";
import { isReservedEndpoint } from "../../hooks/useModelsData";
import { placementViews } from "../../utils/deploymentStatus";
import { clientFormat } from "../../utils/endpointForm";

export interface EndpointsSectionProps {
  endpoints: ModelEndpointDocument[];
  isLoading: boolean;
  selected: string[];
  error?: string;
  disabled?: boolean;
  onChange: (selected: string[]) => void;
}

function whereServed(endpoint: ModelEndpointDocument): string {
  if (isReservedEndpoint(endpoint)) return "on every gateway";
  const on = placementViews(endpoint.status)
    .filter((v) => v.serving || v.inFlight)
    .map((v) => v.gatewayName);
  return on.length ? on.join(", ") : "not deployed";
}

/** The endpoints that serve the Model; the reserved openai is the default. */
export function EndpointsSection({
  endpoints,
  isLoading,
  selected,
  error,
  disabled = false,
  onChange,
}: EndpointsSectionProps) {
  // A saved Model may name an endpoint the list no longer has; keep it visible.
  const missing = selected.filter((name) => !endpoints.some((e) => e.metadata.name === name));
  const toggle = (name: string, on: boolean) =>
    onChange(on ? [...selected, name] : selected.filter((n) => n !== name));

  return (
    <Form.Section>
      <Form.Header>Endpoints</Form.Header>
      <Typography variant="body2" color="text.secondary">
        You can start with the default endpoint, which every gateway serves. Add another for a
        different client format or policies.
      </Typography>
      {isLoading ? (
        <Skeleton variant="rectangular" height={96} sx={{ mt: 1 }} />
      ) : (
        <Stack spacing={1} sx={{ mt: 1 }} role="group" aria-label="Serve on endpoints">
          {endpoints.map((e) => {
            const name = e.metadata.name;
            const checked = selected.includes(name);
            return (
              <Box
                key={name}
                sx={{
                  border: 1,
                  borderColor: checked ? "primary.main" : "divider",
                  bgcolor: checked ? "action.hover" : "transparent",
                  borderRadius: 1,
                  px: 1.5,
                  py: 1,
                }}
              >
                <FormControlLabel
                  sx={{ alignItems: "flex-start", m: 0, width: "100%" }}
                  control={
                    <Checkbox
                      checked={checked}
                      onChange={(ev) => toggle(name, ev.target.checked)}
                      disabled={disabled}
                      sx={{ mt: -0.5 }}
                    />
                  }
                  label={
                    <Stack spacing={0.25}>
                      <Typography variant="subtitle2">
                        {name}
                        {isReservedEndpoint(e) && (
                          <Typography component="span" variant="body2" color="text.secondary">
                            {" (default)"}
                          </Typography>
                        )}
                      </Typography>
                      <Typography variant="caption" component="code">
                        {e.spec.context}
                      </Typography>
                      <Typography variant="caption" color="text.secondary">
                        {`${clientFormat(e.spec.inboundFormat).label} format · ${whereServed(e)}`}
                      </Typography>
                    </Stack>
                  }
                />
              </Box>
            );
          })}
          {missing.map((name) => (
            <FormControlLabel
              key={name}
              control={
                <Checkbox checked onChange={() => toggle(name, false)} disabled={disabled} />
              }
              label={`${name} (no longer exists)`}
            />
          ))}
          {error && (
            <Typography variant="caption" color="error">
              {error}
            </Typography>
          )}
        </Stack>
      )}
    </Form.Section>
  );
}
