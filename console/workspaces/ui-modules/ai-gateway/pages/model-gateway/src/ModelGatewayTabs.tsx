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

// The AI Gateway's tabs and Overview panel on a Model's page. Each reads the Model with its
// gateway config; the page passes only which Model (ModelTabProps).
import type { ReactNode } from "react";
import {
  Alert,
  Box,
  Card,
  CardContent,
  CircularProgress,
  Grid,
  Stack,
  Typography,
} from "@wso2/oxygen-ui";
import {
  gatewayLabel,
  getErrorMessage,
  overallStatus,
  placementOf,
  placementViews,
  PoliciesSummary,
  StatusChip,
  usePlacementGateways,
} from "@agent-management-platform/shared-component";
import type { ModelTabProps } from "@agent-management-platform/types";
import { useModelWithGatewayConfig } from "./useWithGatewayConfig";
import { DeploymentsTab } from "./subComponents/DeploymentsTab";
import { ModelKeysTab } from "./subComponents/ModelKeysTab";
import { PoliciesTab } from "./subComponents/PoliciesTab";

type ModelTab = ReturnType<typeof useModelWithGatewayConfig>;

/** Loading and errors, then the tab, with any gateways the last save could not update. */
export function GatewayTabFrame({
  tab,
  children,
}: {
  tab: Pick<ModelTab, "isLoading" | "error" | "warnings">;
  children: ReactNode;
}) {
  if (tab.isLoading) {
    return (
      <Box sx={{ display: "flex", justifyContent: "center", alignItems: "center", minHeight: 160 }}>
        <CircularProgress aria-label="Loading gateway settings" />
      </Box>
    );
  }
  if (tab.error) {
    return <Alert severity="error">{getErrorMessage(tab.error)}</Alert>;
  }
  return (
    <Stack spacing={2}>
      {tab.warnings.length > 0 && (
        <Alert severity="warning">
          The settings were saved, but these gateways could not be updated:{" "}
          {tab.warnings.join(", ")}.
        </Alert>
      )}
      {children}
    </Stack>
  );
}

export function ModelPoliciesTab({ orgName, modelId }: ModelTabProps) {
  const tab = useModelWithGatewayConfig(orgName, modelId);
  return (
    <GatewayTabFrame tab={tab}>
      {tab.model && (
        <PoliciesTab
          orgId={orgName}
          model={tab.model}
          config={tab.config}
          onUpdate={tab.onUpdate}
          isUpdating={tab.isUpdating}
        />
      )}
    </GatewayTabFrame>
  );
}

export function ModelDeploymentsTab({ orgName, modelId }: ModelTabProps) {
  const tab = useModelWithGatewayConfig(orgName, modelId);
  return (
    <GatewayTabFrame tab={tab}>
      {tab.model && (
        <DeploymentsTab
          orgId={orgName}
          model={tab.model}
          config={tab.config}
          onUpdate={tab.onUpdate}
          refresh={tab.refresh}
          isUpdating={tab.isUpdating}
        />
      )}
    </GatewayTabFrame>
  );
}

export function ModelAPIKeysTab({ orgName, modelId }: ModelTabProps) {
  const tab = useModelWithGatewayConfig(orgName, modelId);
  return (
    <GatewayTabFrame tab={tab}>
      {tab.model && <ModelKeysTab orgId={orgName} model={tab.model} />}
    </GatewayTabFrame>
  );
}

/** The Model's Overview: where it is deployed and its gateway policies. */
export function ModelGatewaySummary({ orgName, modelId }: ModelTabProps) {
  const tab = useModelWithGatewayConfig(orgName, modelId);
  const { byId } = usePlacementGateways(orgName);
  if (tab.isLoading || !tab.config) return null;
  const placement = placementOf(tab.config);
  const head = overallStatus(placement);
  const views = placementViews(placement);
  return (
    <Card variant="outlined">
      <CardContent>
        <Stack direction="row" spacing={1} alignItems="center" sx={{ mb: 2 }}>
          <Typography variant="h6" component="h2">
            AI gateway
          </Typography>
          <StatusChip label={head.label} color={head.color} />
        </Stack>
        <Grid container spacing={3}>
          <Grid size={{ xs: 12, md: 4 }}>
            <Typography variant="subtitle2" sx={{ mb: 1 }}>
              Deployed on
            </Typography>
            {views.length === 0 ? (
              <Typography variant="body2" color="text.secondary">
                No gateway yet.
              </Typography>
            ) : (
              <Stack spacing={0.5} alignItems="flex-start">
                {views.map((v) => (
                  <StatusChip
                    key={v.gatewayId}
                    label={`${gatewayLabel(byId.get(v.gatewayId), v.gatewayName)} · ${v.label}`}
                    color={v.color}
                  />
                ))}
              </Stack>
            )}
          </Grid>
          <Grid size={{ xs: 12, md: 4 }}>
            <PoliciesSummary title="Model policies" policies={tab.config.policies} />
          </Grid>
          <Grid size={{ xs: 12, md: 4 }}>
            <PoliciesSummary title="Fault policies" policies={tab.config.faultPolicies} />
          </Grid>
        </Grid>
      </CardContent>
    </Card>
  );
}

// [agent-model-binding] Agents calling Models is held for the next cut. Uncomment to restore.
// // The agents bound to the Model, as a panel on its Overview (mount point modelOverview).
// export function ModelUsedByPanel({ orgName, modelId }: ModelTabProps) {
//   const consumers = useListModelConsumers({ orgName, modelId });
//   return (
//     <UsedByCard
//       orgId={orgName ?? ""}
//       consumers={consumers.data?.consumers ?? []}
//       isLoading={consumers.isLoading}
//       isError={consumers.isError}
//     />
//   );
// }
