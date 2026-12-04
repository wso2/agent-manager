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
import { Alert, AlertTitle, Box, Button, Chip, Stack } from "@wso2/oxygen-ui";
import { Edit, Trash } from "@wso2/oxygen-ui-icons-react";
import { Link, useLocation, useNavigate, useParams } from "react-router-dom";
import {
  MODEL_DIALOG_REFUSAL_CODES,
  modelEndpointDocument,
  useDeleteModelEndpoint,
  useGetModelEndpoint,
  useListModels,
  useUpdateModelEndpoint,
} from "@agent-management-platform/api-client";
import { useConfirmationDialog } from "@agent-management-platform/shared-component";
import { PageLayout, returnToState } from "@agent-management-platform/views";
import {
  isReservedEndpoint,
  useModelsAccess,
  usePlacementGateways,
} from "../hooks/useModelsData";
import { currentGatewayIds } from "../utils/deploymentStatus";
import { clientFormat } from "../utils/endpointForm";
import { refusalFromError, refusalTitle, type Refusal } from "../utils/refusals";
import { editEndpointPath, endpointsPath } from "../utils/paths";
import { RefusalAlert } from "../subComponents/RefusalAlert";
import { ResourceLoadState } from "../subComponents/ResourceLoadState";
import { DangerZone, FactCard, FactGrid } from "../subComponents/SectionCard";
import { BaseUrlsCard, type EndpointGatewayAction } from "./subComponents/BaseUrlsCard";
import { EndpointModelsCard } from "./subComponents/EndpointModelsCard";

/** A model endpoint's page: read-only for the reserved openai, editable for the org's own. */
export function EndpointViewPage() {
  const { orgId = "", endpointId = "" } = useParams<{ orgId: string; endpointId: string }>();
  const location = useLocation();
  const navigate = useNavigate();
  const { canWrite, canDeploy } = useModelsAccess();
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
  const { mutateAsync: deleteEndpoint, isPending: deleting } = useDeleteModelEndpoint({
    quietCodes: MODEL_DIALOG_REFUSAL_CODES,
  });
  const [placementRefusal, setPlacementRefusal] = useState<{ title: string; refusal: Refusal }>();
  const [deleteRefusal, setDeleteRefusal] = useState<Refusal>();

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
  const format = clientFormat(spec.inboundFormat);
  const keysOn = spec.security?.enabled !== false;
  const models = modelsQuery.data?.list ?? [];
  const displayNames = Object.fromEntries(models.map((m) => [m.metadata.name, m.spec.displayName]));
  const current = currentGatewayIds(spec.gateways, endpoint.status);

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
        body: modelEndpointDocument(metadata.name, { ...spec, gateways }),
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

  const confirmDelete = () =>
    addConfirmation({
      analytics: { entity: "model-endpoint", action: "delete" },
      title: `Delete ${spec.displayName}?`,
      description: `Deleting removes ${metadata.name} from every gateway. This can't be undone.`,
      confirmButtonText: "Delete",
      confirmButtonColor: "error",
      confirmButtonIcon: <Trash size={16} />,
      onConfirm: () => {
        setDeleteRefusal(undefined);
        deleteEndpoint({ orgName: orgId, endpointId: metadata.name })
          .then(() => navigate(endpointsPath(orgId), { replace: true }))
          .catch((err: unknown) => {
            const r = refusalFromError(err);
            if (r.kind !== "message") setDeleteRefusal(r);
          });
      },
    });

  return (
    <PageLayout
      title={spec.displayName}
      backHref={endpointsPath(orgId)}
      backLabel="Back to endpoints"
      titleTail={
        reserved ? (
          <Box sx={{ ml: 1 }}>
            <Chip size="small" color="info" label="Default · on every gateway" />
          </Box>
        ) : undefined
      }
      actions={
        !reserved && canWrite ? (
          <Button
            variant="contained"
            startIcon={<Edit size={16} />}
            component={Link}
            to={editEndpointPath(orgId, metadata.name)}
            state={returnToState(location)}
          >
            Edit endpoint
          </Button>
        ) : undefined
      }
    >
      <Stack spacing={3}>
        {reserved && (
          <Alert severity="info">
            <AlertTitle>Read-only</AlertTitle>
            Each AI gateway creates this endpoint itself, so it can&apos;t be edited or deleted
            here. Its policies and transformers will show once gateways report them to AMP.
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
          onAction={!reserved && canDeploy ? onPlacementAction : undefined}
          isPending={updating}
          refusal={
            placementRefusal && (
              <RefusalAlert
                title={placementRefusal.title}
                refusal={placementRefusal.refusal}
                displayNames={displayNames}
                footer={
                  placementRefusal.refusal.kind === "models"
                    ? `Undeploy or move them, or remove ${metadata.name} from their endpoints, first.`
                    : undefined
                }
                onClose={() => setPlacementRefusal(undefined)}
              />
            )
          }
        />
        <EndpointModelsCard
          orgId={orgId}
          endpointName={metadata.name}
          models={models}
          isLoading={modelsQuery.isLoading}
          isError={modelsQuery.isError}
        />
        {!reserved && canWrite && (
          <DangerZone
            description={
              `Deleting undeploys ${spec.displayName} from its gateways. You can't delete it ` +
              "while any model is exposed through it."
            }
            buttonLabel="Delete endpoint"
            onClick={confirmDelete}
            disabled={deleting}
          >
            {deleteRefusal && (
              <RefusalAlert
                title={
                  deleteRefusal.kind === "message"
                    ? refusalTitle(deleteRefusal.code, `Can't delete ${spec.displayName}`)
                    : `Can't delete ${spec.displayName}`
                }
                refusal={deleteRefusal}
                displayNames={displayNames}
                onClose={() => setDeleteRefusal(undefined)}
              />
            )}
          </DangerZone>
        )}
      </Stack>
    </PageLayout>
  );
}

export default EndpointViewPage;
