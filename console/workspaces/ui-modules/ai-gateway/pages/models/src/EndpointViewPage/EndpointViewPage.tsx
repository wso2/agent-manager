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
import { Alert, AlertTitle, Box, Chip, Stack } from "@wso2/oxygen-ui";
import { useParams } from "react-router-dom";
import {
  modelEndpointDocument,
  useGetModelEndpoint,
  useListModels,
  useUpdateModelEndpoint,
} from "@agent-management-platform/api-client";
import { useConfirmationDialog } from "@agent-management-platform/shared-component";
import { PageLayout } from "@agent-management-platform/views";
import {
  isReservedEndpoint,
  useModelsAccess,
  usePlacementGateways,
} from "../hooks/useModelsData";
import {
  currentGatewayIds,
  defaultEndpointGateways,
  gatewayHandles,
} from "../utils/deploymentStatus";
import { clientFormat } from "../utils/endpointForm";
import { refusalFromError, refusalTitle, type Refusal } from "../utils/refusals";
import { endpointsPath } from "../utils/paths";
import { RefusalAlert } from "../subComponents/RefusalAlert";
import { ResourceLoadState } from "../subComponents/ResourceLoadState";
import { FactCard, FactGrid } from "../subComponents/SectionCard";
import { BaseUrlsCard, type EndpointGatewayAction } from "./subComponents/BaseUrlsCard";
import { TransformersCard } from "./subComponents/TransformersCard";
import { EndpointKeysCard } from "./subComponents/EndpointKeysCard";
import { EndpointModelsCard } from "./subComponents/EndpointModelsCard";

/** A model endpoint's page: read-only for the reserved openai and for any a gateway created. */
export function EndpointViewPage() {
  const { orgId = "", endpointId = "" } = useParams<{ orgId: string; endpointId: string }>();
  const { canDeploy, canManageKeys } = useModelsAccess();
  const { addConfirmation } = useConfirmationDialog();
  const { data: endpoint, isLoading, error } = useGetModelEndpoint({
    orgName: orgId,
    endpointId,
  });
  const placement = usePlacementGateways(orgId);
  const modelsQuery = useListModels(
    { orgName: orgId },
    { endpoint: endpoint?.metadata.name, limit: 100 },
    { enabled: Boolean(endpoint) },
  );
  const { mutateAsync: updateEndpoint, isPending: updating } = useUpdateModelEndpoint({
    showError: false,
  });
  const [placementRefusal, setPlacementRefusal] = useState<{ title: string; refusal: Refusal }>();

  if (isLoading || !endpoint) {
    return (
      <ResourceLoadState
        title="Endpoint"
        backHref={endpointsPath(orgId)}
        backLabel="Back to endpoints"
        isLoading={isLoading}
        error={error}
      />
    );
  }

  const { spec, metadata } = endpoint;
  const reserved = isReservedEndpoint(endpoint);
  // Created on a gateway and reported to AMP: the gateway decides where it runs.
  const gatewayManaged = !reserved && Boolean(endpoint.status?.readOnly);
  const format = clientFormat(spec.inboundFormat);
  const keysOn = spec.security?.enabled !== false;
  const models = modelsQuery.data?.list ?? [];
  const displayNames = Object.fromEntries(models.map((m) => [m.metadata.name, m.spec.displayName]));
  const current = currentGatewayIds(spec.gateways, endpoint.status, placement.gateways);
  const inEffect = defaultEndpointGateways(endpoint).length > 0;

  const applyPlacement = async (
    action: EndpointGatewayAction,
    gatewayId: string,
    gatewayName: string,
  ) => {
    const gateways =
      action === "undeploy"
        ? current.filter((id) => id !== gatewayId)
        : [...new Set([...current, gatewayId])];
    setPlacementRefusal(undefined);
    try {
      await updateEndpoint({
        params: { orgName: orgId, endpointId: metadata.name },
        body: modelEndpointDocument(metadata.name, {
          ...spec,
          gateways: gatewayHandles(gateways, placement.gateways, endpoint.status),
        }),
      });
    } catch (err) {
      const r = refusalFromError(err);
      const fallback =
        action === "undeploy"
          ? `Can't undeploy ${metadata.name} from ${gatewayName}`
          : `Can't deploy ${metadata.name} to ${gatewayName}`;
      setPlacementRefusal({
        title: r.kind === "message" ? refusalTitle(r.code, fallback) : fallback,
        refusal: r,
      });
    }
  };

  const onPlacementAction = (
    action: EndpointGatewayAction,
    gatewayId: string,
    gatewayName: string,
  ) => {
    if (action === "deploy") {
      void applyPlacement(action, gatewayId, gatewayName);
      return;
    }
    addConfirmation({
      analytics: { entity: "model-endpoint", action: "undeploy" },
      title: `Undeploy ${metadata.name} from ${gatewayName}?`,
      description:
        "Clients calling this endpoint on that gateway get no answer. Undeploying is refused " +
        "while models that use it are deployed there.",
      confirmButtonText: "Undeploy",
      confirmButtonColor: "error",
      onConfirm: () => void applyPlacement(action, gatewayId, gatewayName),
    });
  };

  return (
    <PageLayout
      title={spec.displayName}
      backHref={endpointsPath(orgId)}
      backLabel="Back to endpoints"
      titleTail={
        reserved ? (
          <Box sx={{ ml: 1 }}>
            <Chip size="small" color="info" label="Default" />
          </Box>
        ) : undefined
      }
    >
      <Stack spacing={3}>
        {reserved && !inEffect && (
          <Alert severity="warning">
            <AlertTitle>Not in effect yet</AlertTitle>
            No AI gateway has provisioned this endpoint, so clients can&apos;t call it and models
            served on it aren&apos;t reachable. Each gateway provisions it when it starts; it
            takes effect once a connected gateway reports it to AMP.
          </Alert>
        )}
        {reserved && (
          <Alert severity="info">
            <AlertTitle>Managed on the gateway</AlertTitle>
            Each AI gateway provisions this endpoint itself, so it can&apos;t be edited or
            deleted here. Edit it on the gateway; AMP shows the change once the gateway syncs it.
          </Alert>
        )}
        {gatewayManaged && (
          <Alert severity="info">
            <AlertTitle>Managed on the gateway</AlertTitle>
            This endpoint was created on an AI gateway, so it can&apos;t be edited, deployed or
            deleted here. Change it on the gateway; AMP shows the change once the gateway syncs it.
          </Alert>
        )}
        <FactGrid>
          <FactCard label="Client format" value={`${format.label} · ${format.paths[0]}`} />
          <FactCard
            label="API keys"
            value={keysOn ? "Required · Authorization: Bearer" : "Off · open to anyone"}
          />
          <FactCard label="Models" value={String(endpoint.status?.modelCount ?? models.length)} />
        </FactGrid>
        <BaseUrlsCard
          endpoint={endpoint}
          gateways={placement.gateways}
          reserved={reserved}
          current={current}
          onAction={!reserved && !gatewayManaged && canDeploy ? onPlacementAction : undefined}
          isPending={updating}
          refusal={
            placementRefusal && (
              <RefusalAlert
                title={placementRefusal.title}
                refusal={placementRefusal.refusal}
                displayNames={displayNames}
                footer={
                  placementRefusal.refusal.kind === "models"
                    ? `Undeploy them from that gateway, or remove ${metadata.name} from their endpoints, first.`
                    : undefined
                }
                onClose={() => setPlacementRefusal(undefined)}
              />
            )
          }
        />
        {/* Clients authenticate here; the default endpoint takes keys once a gateway has it. */}
        {canManageKeys && keysOn && (!reserved || inEffect) && (
          <EndpointKeysCard orgId={orgId} endpointId={metadata.name} />
        )}
        {/* Until a gateway reports the default endpoint, AMP doesn't know its transformers. */}
        {(!reserved || inEffect) && <TransformersCard transformers={spec.transformers} />}
        <EndpointModelsCard
          orgId={orgId}
          endpointName={metadata.name}
          models={models}
          isLoading={modelsQuery.isLoading}
          isError={modelsQuery.isError}
        />
      </Stack>
    </PageLayout>
  );
}

export default EndpointViewPage;
