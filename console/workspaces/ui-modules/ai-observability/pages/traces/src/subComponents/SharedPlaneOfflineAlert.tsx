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

import { Alert } from "@wso2/oxygen-ui";
import { useAgentSetup } from "@agent-management-platform/api-client";

export const SHARED_PLANE_OFFLINE =
  "The shared plane's observability-controller hasn't connected to ACP, " +
  "so traces sent to it may not be kept.";

/** A warning while the organization's plane is the shared one and it isn't connected. */
export function SharedPlaneOfflineAlert() {
  const { data } = useAgentSetup(true);
  if (data?.plane !== "shared" || data.connected !== false) return null;
  return <Alert severity="warning">{SHARED_PLANE_OFFLINE}</Alert>;
}
