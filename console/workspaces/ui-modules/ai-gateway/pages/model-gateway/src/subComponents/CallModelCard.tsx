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
import {
  Alert,
  Box,
  CircularProgress,
  Link,
  Stack,
  ToggleButton,
  ToggleButtonGroup,
  Typography,
} from "@wso2/oxygen-ui";
import { Rocket } from "@wso2/oxygen-ui-icons-react";
import { Link as RouterLink } from "react-router-dom";
import { StateNotice } from "@agent-management-platform/views";
import type { ModelDocument, ModelEndpointDocument } from "@agent-management-platform/types";
import { useGetModelEndpointGatewayConfig } from "@agent-management-platform/api-client";
import { buildCallSnippet, modelsListPath } from "../utils/callSnippet";
import { CopyableSnippet } from "./CopyableSnippet";
import {
  clientFormat,
  endpointPath,
  ViewSectionCard,
} from "@agent-management-platform/shared-component";

export interface CallModelGateway {
  id: string;
  name: string;
}

export interface CallModelCardProps {
  orgId: string;
  model: ModelDocument;
  endpointsByName: Map<string, ModelEndpointDocument>;
  /** The gateways the Model runs on: one per environment it is deployed in. */
  gateways: CallModelGateway[];
}

/** How to call the Model: pick an endpoint and gateway, get the base URL there and a curl. */
export function CallModelCard({ orgId, model, endpointsByName, gateways }: CallModelCardProps) {
  const names = model.spec.endpoints?.length ? model.spec.endpoints : ["openai"];
  const [selected, setSelected] = useState(names[0]);
  const current = names.includes(selected) ? selected : names[0];
  const [pickedGateway, setPickedGateway] = useState<string>();
  const gateway = gateways.find((g) => g.id === pickedGateway) ?? gateways[0];
  const gatewayId = gateway?.id;
  const gatewayName = gateway?.name;
  const endpoint = endpointsByName.get(current);
  const format = endpoint?.spec.inboundFormat;
  const {
    data: endpointConfig,
    isLoading: configLoading,
    error: configError,
  } = useGetModelEndpointGatewayConfig({
    orgName: orgId,
    endpointId: current,
  });
  const requiresKey = endpointConfig?.security?.enabled !== false;
  const baseUrl = gatewayId
    ? endpointConfig?.baseUrls?.find((u) => u.gatewayId === gatewayId)?.url
    : undefined;

  return (
    <ViewSectionCard
      title="Call this model"
      description={
        gatewayName
          ? `Base URL of the ${current} endpoint on ${gatewayName}, where the model runs. Use any ` +
            `${clientFormat(format).label} client library${requiresKey ? " and a model API key" : ""}. ` +
            "Every endpoint is on the gateway's own host; only the path differs."
          : undefined
      }
    >
      {(names.length > 1 || gateways.length > 1) && (
        <Stack direction="row" spacing={2} useFlexGap flexWrap="wrap">
          {names.length > 1 && (
            <ToggleButtonGroup
              exclusive
              size="small"
              value={current}
              onChange={(_e, value: string | null) => value && setSelected(value)}
              aria-label="Endpoint"
            >
              {names.map((n) => (
                <ToggleButton key={n} value={n}>
                  {n}
                </ToggleButton>
              ))}
            </ToggleButtonGroup>
          )}
          {gateways.length > 1 && (
            <ToggleButtonGroup
              exclusive
              size="small"
              value={gatewayId}
              onChange={(_e, value: string | null) => value && setPickedGateway(value)}
              aria-label="Gateway"
            >
              {gateways.map((g) => (
                <ToggleButton key={g.id} value={g.id}>
                  {g.name}
                </ToggleButton>
              ))}
            </ToggleButtonGroup>
          )}
        </Stack>
      )}
      {!gatewayId ? (
        <StateNotice
          compact
          icon={Rocket}
          title="This model isn't deployed"
          description="Deploy it to a gateway from Deployments above to get its URL."
        />
      ) : configLoading ? (
        <Box sx={{ display: "flex", justifyContent: "center", alignItems: "center", minHeight: 96 }}>
          <CircularProgress aria-label="Loading the endpoint's base URL" />
        </Box>
      ) : configError && !endpointConfig ? (
        <Alert severity="error">
          {`The ${current} endpoint's gateway settings could not be loaded, so its base URL is `}
          unknown. Reload the page to try again.
        </Alert>
      ) : !baseUrl ? (
        <Alert severity="warning">
          {`The ${current} endpoint isn't deployed on ${gatewayName ?? "this gateway"}, so the model `}
          can&apos;t be called there.{" "}
          <Link component={RouterLink} to={endpointPath(orgId, current)}>
            {`Open ${current}`}
          </Link>
        </Alert>
      ) : (
        <Stack spacing={1.5}>
          <CopyableSnippet
            copyLabel="Copy command"
            text={buildCallSnippet({
              baseUrl,
              format,
              modelName: model.spec.modelName,
              requiresKey,
            })}
          />
          <Typography variant="body2" color="text.secondary">
            <code>{`GET ${endpoint?.spec.context ?? ""}${modelsListPath(format)}`}</code>
            {requiresKey ? " with the same key" : ""} lists this model. Responses report{" "}
            <code>{model.spec.modelName}</code> as the model, whichever target served the request.
          </Typography>
        </Stack>
      )}
    </ViewSectionCard>
  );
}
