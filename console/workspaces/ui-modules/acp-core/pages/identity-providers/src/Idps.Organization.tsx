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

import React from "react";
import { Button } from "@wso2/oxygen-ui";
import { Plus } from "@wso2/oxygen-ui-icons-react";
import {
  generatePath,
  Navigate,
  Route,
  Routes,
  useLocation,
  useNavigate,
  useParams,
} from "react-router-dom";
import { useListIdps } from "@agent-management-platform/api-client";
import { useIdpFeatures } from "@agent-management-platform/feature-management";
import { PageLayout, returnToState } from "@agent-management-platform/views";
import { absoluteRouteMap, relativeRouteMap } from "@agent-management-platform/types";
import { IdpsTable } from "./subComponents/IdpsTable";
import { IdpEditor } from "./subComponents/IdpEditor";
import { ViewIdp } from "./subComponents/ViewIdp";

const idpRoutes = relativeRouteMap.children.org.children.idps.children;

function IdpsList() {
  const { orgId = "" } = useParams<{ orgId: string }>();
  const navigate = useNavigate();
  const location = useLocation();
  const { canCreate } = useIdpFeatures();
  // Shares the table's query: an empty list offers the button in its empty state instead.
  const { data } = useListIdps({ orgName: orgId });
  const hasIdps = (data?.list.length ?? 0) > 0;

  const addButton = canCreate ? (
    <Button
      variant="contained"
      startIcon={<Plus size={16} />}
      onClick={() =>
        navigate(
          generatePath(absoluteRouteMap.children.org.children.idps.children.add.path, {
            orgId,
          }),
          { state: returnToState(location) },
        )
      }
    >
      Add identity provider
    </Button>
  ) : undefined;

  return (
    <PageLayout
      title="Identity Providers"
      disableIcon
      actions={hasIdps ? addButton : undefined}
    >
      <IdpsTable addAction={addButton} />
    </PageLayout>
  );
}

export const IdpsOrganization: React.FC = () => {
  const { orgId = "" } = useParams<{ orgId: string }>();
  const { canCreate, canUpdate } = useIdpFeatures();

  return (
    <Routes>
      <Route index element={<IdpsList />} />
      {canCreate && <Route path={idpRoutes.add.path} element={<IdpEditor />} />}
      <Route path={idpRoutes.view.path} element={<ViewIdp />} />
      {canUpdate && (
        <Route
          path={`${idpRoutes.view.path}/${idpRoutes.view.children.edit.path}`}
          element={<IdpEditor />}
        />
      )}
      <Route
        path="*"
        element={
          <Navigate
            replace
            to={generatePath(absoluteRouteMap.children.org.children.idps.path, { orgId })}
          />
        }
      />
    </Routes>
  );
};

export default IdpsOrganization;
