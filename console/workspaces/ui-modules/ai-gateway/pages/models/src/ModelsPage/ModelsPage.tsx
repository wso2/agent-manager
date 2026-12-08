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

import { Button, Stack, Tab, Tabs } from "@wso2/oxygen-ui";
import { Plus } from "@wso2/oxygen-ui-icons-react";
import { Link, useLocation, useMatch, useParams } from "react-router-dom";
import { useListModels } from "@agent-management-platform/api-client";
import { PageLayout, returnToState } from "@agent-management-platform/views";
import { useModelsAccess } from "../hooks/useModelsData";
import {
  addEndpointPath,
  addModelPath,
  endpointsPath,
  endpointsRoute,
  modelsPath,
} from "../utils/paths";
import { EndpointsTab } from "./subComponents/EndpointsTab";
import { ModelsTab } from "./subComponents/ModelsTab";

const MODELS_PAGE_SIZE = 100;

/**
 * The Models section: Models and Model Endpoints tabs, each at its own route with its own add
 * button. Model Endpoints shows once a Model exists, or when its route is opened directly.
 */
export function ModelsPage() {
  const { orgId = "" } = useParams<{ orgId: string }>();
  const location = useLocation();
  const onEndpoints = useMatch(endpointsRoute.path) !== null;
  const { canWrite } = useModelsAccess();

  // Fetched on both tabs: the Model Endpoints tab stays hidden until the first Model exists.
  const modelsQuery = useListModels({ orgName: orgId }, { limit: MODELS_PAGE_SIZE });
  const hasModels = (modelsQuery.data?.list?.length ?? 0) > 0;

  const addModel = (
    <Button
      variant="contained"
      component={Link}
      to={addModelPath(orgId)}
      state={returnToState(location)}
      startIcon={<Plus size={16} />}
    >
      Add model
    </Button>
  );
  const addEndpoint = (
    <Button
      variant="contained"
      component={Link}
      to={addEndpointPath(orgId)}
      state={returnToState(location)}
      startIcon={<Plus size={16} />}
    >
      Add endpoint
    </Button>
  );

  return (
    <PageLayout title="Models" avatar={null}>
      <Stack spacing={3}>
        <Tabs value={onEndpoints ? "endpoints" : "models"} aria-label="Models section">
          <Tab label="Models" value="models" component={Link} to={modelsPath(orgId)} />
          {(hasModels || onEndpoints) && (
            <Tab
              label="Model Endpoints"
              value="endpoints"
              component={Link}
              to={endpointsPath(orgId)}
            />
          )}
        </Tabs>
        {onEndpoints ? (
          <EndpointsTab orgId={orgId} createAction={canWrite ? addEndpoint : undefined} />
        ) : (
          <ModelsTab
            orgId={orgId}
            query={modelsQuery}
            createAction={canWrite ? addModel : undefined}
          />
        )}
      </Stack>
    </PageLayout>
  );
}

export default ModelsPage;
