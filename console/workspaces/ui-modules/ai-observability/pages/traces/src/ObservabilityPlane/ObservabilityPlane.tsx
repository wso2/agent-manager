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

import { generatePath, Navigate, Route, Routes, useParams } from "react-router-dom";
import { absoluteRouteMap, relativeRouteMap } from "@agent-management-platform/types";
import { useFeatureAccess } from "@agent-management-platform/feature-management";
import { ConnectPlane } from "./subComponents/ConnectPlane";
import { PlaneOverview } from "./subComponents/PlaneOverview";

const connectRoute = relativeRouteMap.children.org.children.observabilityPlane.children.connect;

/** The organization's observability plane: which one it uses, and connecting its own. */
export function ObservabilityPlane() {
  const { orgId = "" } = useParams();
  const canManage = useFeatureAccess("observability_plane_manage");
  const planeHref = generatePath(absoluteRouteMap.children.org.children.observabilityPlane.path, {
    orgId,
  });
  return (
    <Routes>
      <Route index element={<PlaneOverview />} />
      <Route
        path={connectRoute.path}
        element={canManage ? <ConnectPlane /> : <Navigate to={planeHref} replace />}
      />
      <Route path="*" element={<Navigate to={planeHref} replace />} />
    </Routes>
  );
}
