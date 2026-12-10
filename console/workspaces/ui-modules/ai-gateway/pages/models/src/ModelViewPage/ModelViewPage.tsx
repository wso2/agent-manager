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

import { Box, Button, Card, Divider, Tab, Tabs, Typography } from "@wso2/oxygen-ui";
import { Edit } from "@wso2/oxygen-ui-icons-react";
import { Link, Navigate, useLocation, useMatch, useParams } from "react-router-dom";
import { useGetModel } from "@agent-management-platform/api-client";
import { PageLayout, returnToState } from "@agent-management-platform/views";
import { absoluteRouteMap } from "@agent-management-platform/types";
import { useEndpoints, useModelsAccess } from "../hooks/useModelsData";
import { overallStatus } from "../utils/deploymentStatus";
import {
  editModelPath,
  modelDeploymentsPath,
  modelEndpointsPath,
  modelKeysPath,
  modelPath,
  modelPoliciesPath,
  modelRoutingPath,
  modelsPath,
} from "../utils/paths";
import { ResourceLoadState } from "../subComponents/ResourceLoadState";
import { StatusChip } from "../subComponents/PlacementStatus";
import { DeploymentsTab } from "./subComponents/DeploymentsTab";
import { ModelEndpointsTab } from "./subComponents/ModelEndpointsTab";
import { ModelKeysTab } from "./subComponents/ModelKeysTab";
import { OverviewTab } from "./subComponents/OverviewTab";
import { PoliciesTab } from "./subComponents/PoliciesTab";
import { RoutingTab } from "./subComponents/RoutingTab";

const viewRoutes = absoluteRouteMap.children.org.children.models.children.view.children;

type ModelTab = "overview" | "routing" | "policies" | "deployments" | "endpoints" | "keys";

/**
 * A Model's page: Overview, Routing, Policies, Deployments, Model endpoints when the org has more
 * than one (others are created on a gateway), and API keys for users who manage them. Routing,
 * Policies and Model endpoints edit in place for users who can change Models. Keys are issued on
 * the endpoints the Model is served on: clients authenticate at the endpoint they call.
 */
export function ModelViewPage() {
  const { orgId = "", modelId = "" } = useParams<{ orgId: string; modelId: string }>();
  const location = useLocation();
  const onKeys = useMatch(viewRoutes.keys.path) !== null;
  const onRouting = useMatch(viewRoutes.routing.path) !== null;
  const onPolicies = useMatch(viewRoutes.policies.path) !== null;
  const onDeployments = useMatch(viewRoutes.deployments.path) !== null;
  const onEndpoints = useMatch(viewRoutes.endpoints.path) !== null;
  let tab: ModelTab = "overview";
  if (onKeys) tab = "keys";
  else if (onEndpoints) tab = "endpoints";
  else if (onRouting) tab = "routing";
  else if (onPolicies) tab = "policies";
  else if (onDeployments) tab = "deployments";
  const { canWrite, canManageKeys } = useModelsAccess();
  const { data: model, isLoading, error } = useGetModel({ orgName: orgId, modelId });
  const { endpoints, isLoading: endpointsLoading } = useEndpoints(orgId);
  // Only the default endpoint: nothing to choose, so no tab.
  const hasEndpointChoice = endpoints.length > 1;

  if (onKeys && !canManageKeys) return <Navigate to={modelPath(orgId, modelId)} replace />;
  if (onEndpoints && !endpointsLoading && !hasEndpointChoice) {
    return <Navigate to={modelPath(orgId, modelId)} replace />;
  }
  if (isLoading || !model) {
    return (
      <ResourceLoadState
        title="Model"
        backHref={modelsPath(orgId)}
        backLabel="Back to models"
        isLoading={isLoading}
        error={error}
      />
    );
  }

  const { spec, metadata } = model;
  const head = overallStatus(model.status);

  return (
    <PageLayout
      title={spec.displayName}
      backHref={modelsPath(orgId)}
      backLabel="Back to models"
      titleTail={
        <Box sx={{ ml: 1 }}>
          <StatusChip label={head.label} color={head.color} />
        </Box>
      }
      actions={
        canWrite ? (
          <Button
            variant="contained"
            startIcon={<Edit size={16} />}
            component={Link}
            to={editModelPath(orgId, metadata.name)}
            state={returnToState(location)}
          >
            Edit model
          </Button>
        ) : undefined
      }
    >
      {spec.description && (
        <Typography variant="body2" color="text.secondary" sx={{ mb: 2 }}>
          {spec.description}
        </Typography>
      )}
      <Card variant="outlined">
        <Tabs value={tab} aria-label="Model sections">
          <Tab
            label="Overview"
            value="overview"
            component={Link}
            to={modelPath(orgId, metadata.name)}
          />
          <Tab
            label="Routing"
            value="routing"
            component={Link}
            to={modelRoutingPath(orgId, metadata.name)}
          />
          <Tab
            label="Policies"
            value="policies"
            component={Link}
            to={modelPoliciesPath(orgId, metadata.name)}
          />
          <Tab
            label="Deployments"
            value="deployments"
            component={Link}
            to={modelDeploymentsPath(orgId, metadata.name)}
          />
          {hasEndpointChoice && (
            <Tab
              label="Model endpoints"
              value="endpoints"
              component={Link}
              to={modelEndpointsPath(orgId, metadata.name)}
            />
          )}
          {canManageKeys && (
            <Tab
              label="API keys"
              value="keys"
              component={Link}
              to={modelKeysPath(orgId, metadata.name)}
            />
          )}
        </Tabs>
        <Divider />
        <Box sx={{ p: { xs: 2, md: 3 } }}>
          {tab === "keys" && <ModelKeysTab orgId={orgId} model={model} />}
          {tab === "routing" && <RoutingTab orgId={orgId} model={model} />}
          {tab === "policies" && <PoliciesTab orgId={orgId} model={model} />}
          {tab === "deployments" && <DeploymentsTab orgId={orgId} model={model} />}
          {tab === "endpoints" && <ModelEndpointsTab orgId={orgId} model={model} />}
          {tab === "overview" && <OverviewTab orgId={orgId} model={model} />}
        </Box>
      </Card>
    </PageLayout>
  );
}

export default ModelViewPage;
