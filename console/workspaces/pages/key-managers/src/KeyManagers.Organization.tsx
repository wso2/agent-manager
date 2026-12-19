/**
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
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
import { useListKeyManagers } from "@agent-management-platform/api-client";
import { useKeyManagerFeatures } from "@agent-management-platform/feature-management";
import { PageLayout, returnToState } from "@agent-management-platform/views";
import { absoluteRouteMap, relativeRouteMap } from "@agent-management-platform/types";
import { KeyManagersTable } from "./subComponents/KeyManagersTable";
import { KeyManagerEditor } from "./subComponents/KeyManagerEditor";
import { ViewKeyManager } from "./subComponents/ViewKeyManager";

const keyManagerRoutes = relativeRouteMap.children.org.children.keyManagers.children;

function KeyManagersList() {
  const { orgId = "" } = useParams<{ orgId: string }>();
  const navigate = useNavigate();
  const location = useLocation();
  const { canCreate } = useKeyManagerFeatures();
  // Shares the table's query: an empty list offers the button in its empty state instead.
  const { data } = useListKeyManagers({ orgName: orgId });
  const hasKeyManagers = (data?.list.length ?? 0) > 0;

  const addButton = canCreate ? (
    <Button
      variant="contained"
      startIcon={<Plus size={16} />}
      onClick={() =>
        navigate(
          generatePath(absoluteRouteMap.children.org.children.keyManagers.children.add.path, {
            orgId,
          }),
          { state: returnToState(location) },
        )
      }
    >
      Add key manager
    </Button>
  ) : undefined;

  return (
    <PageLayout
      title="Key Managers"
      disableIcon
      actions={hasKeyManagers ? addButton : undefined}
    >
      <KeyManagersTable addAction={addButton} />
    </PageLayout>
  );
}

export const KeyManagersOrganization: React.FC = () => {
  const { orgId = "" } = useParams<{ orgId: string }>();
  const { canCreate, canUpdate } = useKeyManagerFeatures();

  return (
    <Routes>
      <Route index element={<KeyManagersList />} />
      {canCreate && (
        <Route path={keyManagerRoutes.add.path} element={<KeyManagerEditor />} />
      )}
      <Route path={keyManagerRoutes.view.path} element={<ViewKeyManager />} />
      {canUpdate && (
        <Route
          path={`${keyManagerRoutes.view.path}/${keyManagerRoutes.view.children.edit.path}`}
          element={<KeyManagerEditor />}
        />
      )}
      <Route
        path="*"
        element={
          <Navigate
            replace
            to={generatePath(absoluteRouteMap.children.org.children.keyManagers.path, { orgId })}
          />
        }
      />
    </Routes>
  );
};

export default KeyManagersOrganization;
