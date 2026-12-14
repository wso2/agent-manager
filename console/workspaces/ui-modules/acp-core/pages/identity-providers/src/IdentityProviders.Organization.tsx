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
import { useListIdentityProviders } from "@agent-management-platform/api-client";
import { useIdentityProviderFeatures } from "@agent-management-platform/feature-management";
import { PageLayout, returnToState } from "@agent-management-platform/views";
import { absoluteRouteMap, relativeRouteMap } from "@agent-management-platform/types";
import { IdentityProvidersTable } from "./subComponents/IdentityProvidersTable";
import { IdentityProviderEditor } from "./subComponents/IdentityProviderEditor";
import { ViewIdentityProvider } from "./subComponents/ViewIdentityProvider";

const identityProviderRoutes = relativeRouteMap.children.org.children.idps.children;

function IdentityProvidersList() {
  const { orgId = "" } = useParams<{ orgId: string }>();
  const navigate = useNavigate();
  const location = useLocation();
  const { canCreate } = useIdentityProviderFeatures();
  // Shares the table's query: an empty list offers the button in its empty state instead.
  const { data } = useListIdentityProviders({ orgName: orgId });
  const hasIdentityProviders = (data?.list.length ?? 0) > 0;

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
      actions={hasIdentityProviders ? addButton : undefined}
    >
      <IdentityProvidersTable addAction={addButton} />
    </PageLayout>
  );
}

export const IdentityProvidersOrganization: React.FC = () => {
  const { orgId = "" } = useParams<{ orgId: string }>();
  const { canCreate, canUpdate } = useIdentityProviderFeatures();

  return (
    <Routes>
      <Route index element={<IdentityProvidersList />} />
      {canCreate && (
        <Route path={identityProviderRoutes.add.path} element={<IdentityProviderEditor />} />
      )}
      <Route path={identityProviderRoutes.view.path} element={<ViewIdentityProvider />} />
      {canUpdate && (
        <Route
          path={`${identityProviderRoutes.view.path}/${identityProviderRoutes.view.children.edit.path}`}
          element={<IdentityProviderEditor />}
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

export default IdentityProvidersOrganization;
