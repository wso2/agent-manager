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
import { Alert, Box, CircularProgress, Grid, Link, MenuItem, Stack } from "@wso2/oxygen-ui";
import { Link as RouterLink } from "react-router-dom";
import { TextInput } from "@agent-management-platform/views";
import { useGetModelEndpointGatewayConfig } from "@agent-management-platform/api-client";
import { RESERVED_MODEL_ENDPOINT, type ModelDocument } from "@agent-management-platform/types";
import { EndpointKeysCard } from "./EndpointKeysCard";
import {
  defaultEndpointGateways,
  endpointPath,
  isReservedEndpoint,
  useEndpoints,
} from "@agent-management-platform/shared-component";

const DEFAULT_ENDPOINT = RESERVED_MODEL_ENDPOINT;

export interface ModelKeysTabProps {
  orgId: string;
  model: ModelDocument;
}

/**
 * A Model's API keys. Clients authenticate at the endpoint they call, so keys are issued on one
 * of the endpoints the Model is served on. The picker lists only those endpoints and starts on
 * the default endpoint when the Model is on it; it stays enabled even with a single endpoint.
 */
export function ModelKeysTab({ orgId, model }: ModelKeysTabProps) {
  const names = model.spec.endpoints?.length ? model.spec.endpoints : [DEFAULT_ENDPOINT];
  const initial = names.includes(DEFAULT_ENDPOINT) ? DEFAULT_ENDPOINT : names[0];
  const [picked, setPicked] = useState(initial);
  const selected = names.includes(picked) ? picked : names[0];
  const { byName, isLoading: endpointsLoading } = useEndpoints(orgId);
  const endpoint = byName.get(selected);
  const { data: endpointConfig, isLoading: configLoading } = useGetModelEndpointGatewayConfig({
    orgName: orgId,
    endpointId: selected,
  });
  const isLoading = endpointsLoading || configLoading;
  const reserved = selected === DEFAULT_ENDPOINT || isReservedEndpoint(endpoint);
  const label = (name: string) => {
    const doc = byName.get(name);
    const display = doc?.spec.displayName || name;
    return name === DEFAULT_ENDPOINT ? `${display} (default)` : display;
  };

  let body;
  if (isLoading) {
    body = (
      <Box sx={{ display: "flex", justifyContent: "center", alignItems: "center", minHeight: 120 }}>
        <CircularProgress aria-label="Loading the endpoint's API keys" />
      </Box>
    );
  } else if (!endpoint) {
    body = <Alert severity="warning">The {selected} endpoint could not be found.</Alert>;
  } else if (reserved && defaultEndpointGateways(endpointConfig).length === 0) {
    body = (
      <Alert severity="warning">
        No AI gateway has provisioned the default endpoint yet, so it can&apos;t take keys. Keys can
        be generated once a connected gateway reports it.
      </Alert>
    );
  } else if (endpointConfig?.security?.enabled === false) {
    body = (
      <Alert severity="info">
        This endpoint doesn&apos;t check API keys: anyone who can reach the gateway can call the
        models it serves.
      </Alert>
    );
  } else {
    // Keyed so another endpoint starts fresh: no key or notice from the last one stays on show.
    body = <EndpointKeysCard key={selected} orgId={orgId} endpointId={selected} />;
  }

  return (
    <Stack spacing={2}>
      <Alert severity="info">
        API keys are generated for the model endpoint this model is exposed on, not for the model
        itself: clients authenticate at the endpoint they call. A key works for every model that
        endpoint serves, including {model.spec.modelName}.
      </Alert>
      <Grid container spacing={2} alignItems="center">
        <Grid size={{ xs: 12, md: 6, xl: 4 }}>
          <TextInput
            select
            id="model-keys-endpoint"
            label="Model endpoint"
            size="small"
            slotProps={{ select: { SelectDisplayProps: { "aria-label": "Model endpoint" } } }}
            value={selected}
            onChange={(e) => setPicked(e.target.value)}
            helperText="The endpoints this model is exposed on."
          >
            {names.map((n) => (
              <MenuItem key={n} value={n}>
                {label(n)}
              </MenuItem>
            ))}
          </TextInput>
        </Grid>
        <Grid size={{ xs: 12, md: 6, xl: 8 }}>
          <Link component={RouterLink} to={endpointPath(orgId, selected)} variant="body2">
            View the {label(selected)} endpoint
          </Link>
        </Grid>
      </Grid>
      {body}
    </Stack>
  );
}
