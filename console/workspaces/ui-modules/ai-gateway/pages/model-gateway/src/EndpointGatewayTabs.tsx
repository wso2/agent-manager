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

// The AI Gateway's tabs and Overview panel on a model endpoint's page. Each reads the endpoint
// with its gateway config; the page passes only which endpoint (ModelEndpointTabProps).
import { useRef, useState } from "react";
import { Alert, AlertTitle, Grid, MenuItem, Stack, Typography } from "@wso2/oxygen-ui";
import { TextInput } from "@agent-management-platform/views";
import { useListAllModels } from "@agent-management-platform/api-client";
import {
  currentGatewayIds,
  defaultEndpointGateways,
  FactCard,
  FactGrid,
  gatewayHandles,
  isGatewayManaged,
  isReservedEndpoint,
  ManagedNotice,
  placementOf,
  type Refusal,
  RefusalAlert,
  refusalFromError,
  refusalTitle,
  useConfirmationDialog,
  useModelsAccess,
  usePlacementGateways,
} from "@agent-management-platform/shared-component";
import type { ModelEndpointTabProps } from "@agent-management-platform/types";
import { useEndpointWithGatewayConfig } from "./useWithGatewayConfig";
import { GatewayTabFrame } from "./ModelGatewayTabs";
import { BaseUrlsCard, type EndpointGatewayAction } from "./subComponents/BaseUrlsCard";
import { EndpointKeysCard } from "./subComponents/EndpointKeysCard";
import { TransformersCard } from "./subComponents/TransformersCard";

/** Where clients call the endpoint, with deploy and undeploy for one AMP places. */
export function EndpointDeploymentTab({ orgName, endpointId }: ModelEndpointTabProps) {
  const tab = useEndpointWithGatewayConfig(orgName, endpointId);
  const { canDeploy } = useModelsAccess();
  const { addConfirmation } = useConfirmationDialog();
  const placement = usePlacementGateways(orgName);
  const modelsQuery = useListAllModels(
    { orgName },
    { endpoint: endpointId },
    { enabled: Boolean(tab.endpoint) },
  );
  const [refusal, setRefusal] = useState<{ title: string; refusal: Refusal }>();
  const { endpoint, config } = tab;
  // What apply reads when it runs, which may be after a confirmation was open for a while.
  const latest = useRef({ gateways: placement.gateways, onUpdate: tab.onUpdate });
  latest.current = { gateways: placement.gateways, onUpdate: tab.onUpdate };

  if (!endpoint) return <GatewayTabFrame tab={tab}>{null}</GatewayTabFrame>;

  const builtIn = isReservedEndpoint(endpoint);
  // Created on a gateway and reported to AMP: the gateway decides where it runs.
  const managed = !builtIn && isGatewayManaged(endpoint);
  const name = endpoint.metadata.name;
  const where = placementOf(config);
  const current = currentGatewayIds(config?.gateways, where, placement.gateways);
  const displayNames = Object.fromEntries(
    (modelsQuery.data?.list ?? []).map((m) => [m.metadata.name, m.spec.displayName]),
  );

  const apply = async (
    action: EndpointGatewayAction,
    gatewayId: string,
    gatewayName: string,
    reread = false,
  ) => {
    setRefusal(undefined);
    try {
      // A confirmed change reads the stored config again, so it doesn't undo one made meanwhile.
      const stored = reread ? await tab.refresh() : config;
      const known = latest.current.gateways;
      const at = placementOf(stored);
      const now = currentGatewayIds(stored?.gateways, at, known);
      const gateways =
        action === "undeploy"
          ? now.filter((id) => id !== gatewayId)
          : [...new Set([...now, gatewayId])];
      await latest.current.onUpdate({ gateways: gatewayHandles(gateways, known, at) });
    } catch (err) {
      const r = refusalFromError(err);
      const fallback =
        action === "undeploy"
          ? `Can't undeploy ${name} from ${gatewayName}`
          : `Can't deploy ${name} to ${gatewayName}`;
      setRefusal({
        title: r.kind === "message" ? refusalTitle(r.code, fallback) : fallback,
        refusal: r,
      });
    }
  };

  const onAction = (action: EndpointGatewayAction, gatewayId: string, gatewayName: string) => {
    if (action === "deploy") {
      void apply(action, gatewayId, gatewayName);
      return;
    }
    addConfirmation({
      analytics: { entity: "model-endpoint", action: "undeploy" },
      title: `Undeploy ${name} from ${gatewayName}?`,
      description:
        "Clients calling this endpoint on that gateway get no answer. Undeploying is refused " +
        "while models that use it are deployed there.",
      confirmButtonText: "Undeploy",
      confirmButtonColor: "error",
      onConfirm: () => void apply(action, gatewayId, gatewayName, true),
    });
  };

  return (
    <GatewayTabFrame tab={tab}>
      {managed && <ManagedNotice managed={endpoint.status?.managed} />}
      <BaseUrlsCard
        config={config}
        gateways={placement.gateways}
        reserved={builtIn}
        current={current}
        onAction={!builtIn && !managed && canDeploy ? onAction : undefined}
        isPending={tab.isUpdating}
        refusal={
          refusal && (
            <RefusalAlert
              title={refusal.title}
              refusal={refusal.refusal}
              displayNames={displayNames}
              footer={
                refusal.refusal.kind === "models"
                  ? `Undeploy them from that gateway, or remove ${name} from their endpoints, first.`
                  : undefined
              }
              onClose={() => setRefusal(undefined)}
            />
          )
        }
      />
    </GatewayTabFrame>
  );
}

/** What requests become for each kind of provider the endpoint reaches. */
export function EndpointTransformersTab({ orgName, endpointId }: ModelEndpointTabProps) {
  const tab = useEndpointWithGatewayConfig(orgName, endpointId);
  const builtIn = isReservedEndpoint(tab.endpoint);
  const inEffect = defaultEndpointGateways(tab.config).length > 0;
  return (
    <GatewayTabFrame tab={tab}>
      {/* Until a gateway reports the default endpoint, AMP doesn't know its transformers. */}
      {builtIn && !inEffect ? (
        <Alert severity="info">
          Its transformers show once a connected gateway reports the default endpoint.
        </Alert>
      ) : (
        <TransformersCard transformers={tab.config?.transformers} />
      )}
    </GatewayTabFrame>
  );
}

/**
 * How clients authenticate to the endpoint. Read only: an endpoint checks API keys sent as
 * `Authorization: Bearer <key>`, what OpenAI SDKs send, unless its gateway turned that off.
 */
export function EndpointSecurityTab({ orgName, endpointId }: ModelEndpointTabProps) {
  const tab = useEndpointWithGatewayConfig(orgName, endpointId);
  const keysOn = tab.config?.security?.enabled !== false;
  return (
    <GatewayTabFrame tab={tab}>
      <Typography variant="h6">Authentication</Typography>
      <Grid container spacing={2}>
        <Grid size={{ xs: 12, md: 6, xl: 4 }}>
          <TextInput
            select
            label="Method"
            size="small"
            value={keysOn ? "apiKey" : "none"}
            disabled
            slotProps={{ select: { SelectDisplayProps: { "aria-label": "Method" } } }}
            helperText={
              keysOn ? "Clients send an API key as Authorization: Bearer <key>." : undefined
            }
          >
            <MenuItem value="apiKey">API key</MenuItem>
            <MenuItem value="none">None</MenuItem>
          </TextInput>
        </Grid>
      </Grid>
      {!keysOn && (
        <Alert severity="warning">
          Anyone who can reach the gateway can call the models this endpoint serves.
        </Alert>
      )}
    </GatewayTabFrame>
  );
}

/** Keys clients send to this endpoint. */
export function EndpointAPIKeysTab({ orgName, endpointId }: ModelEndpointTabProps) {
  const tab = useEndpointWithGatewayConfig(orgName, endpointId);
  const builtIn = isReservedEndpoint(tab.endpoint);
  const inEffect = defaultEndpointGateways(tab.config).length > 0;
  const keysOn = tab.config?.security?.enabled !== false;
  let body;
  if (!keysOn) {
    body = (
      <Alert severity="info">
        This endpoint doesn&apos;t check API keys: anyone who can reach the gateway can call the
        models it serves.
      </Alert>
    );
  } else if (builtIn && !inEffect) {
    body = (
      <Alert severity="warning">
        No AI gateway has provisioned the default endpoint yet, so it can&apos;t take keys. Keys can
        be generated once a connected gateway reports it.
      </Alert>
    );
  } else {
    body = <EndpointKeysCard orgId={orgName} endpointId={endpointId} />;
  }
  return <GatewayTabFrame tab={tab}>{body}</GatewayTabFrame>;
}

/** The endpoint's Overview: whether it is in effect, and whether it checks keys. */
export function EndpointGatewaySummary({ orgName, endpointId }: ModelEndpointTabProps) {
  const tab = useEndpointWithGatewayConfig(orgName, endpointId);
  if (tab.isLoading || !tab.endpoint) return null;
  // Without the gateway config, nothing here is known: say so rather than guess.
  if (tab.error || !tab.config) {
    return (
      <Alert severity="error">
        The endpoint&apos;s gateway settings could not be loaded, so whether it checks API keys
        and where it is served are unknown. Reload the page to try again.
      </Alert>
    );
  }
  const builtIn = isReservedEndpoint(tab.endpoint);
  const servedOn = defaultEndpointGateways(tab.config);
  const keysOn = tab.config?.security?.enabled !== false;
  return (
    <Stack spacing={2}>
      {builtIn && servedOn.length === 0 && (
        <Alert severity="warning">
          <AlertTitle>Not in effect yet</AlertTitle>
          No AI gateway has provisioned this endpoint, so clients can&apos;t call it and models
          served on it aren&apos;t reachable. Each gateway provisions it when it starts; it takes
          effect once a connected gateway reports it to AMP.
        </Alert>
      )}
      <FactGrid>
        <FactCard
          label="API keys"
          value={keysOn ? "Required · Authorization: Bearer" : "Off · open to anyone"}
        />
        <FactCard
          label="Served on"
          value={servedOn.length ? servedOn.join(", ") : "No gateway yet"}
        />
      </FactGrid>
    </Stack>
  );
}
