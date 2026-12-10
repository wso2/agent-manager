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

import type { ModelDocument } from "@agent-management-platform/types";
import { placementViews } from "./deploymentStatus";

export const GATEWAY_MANAGED_MESSAGES = {
  routing:
    "Targets and routing are managed by the gateway that created this model and are read-only here.",
  policies:
    "Policies are managed by the gateway that created this model and are read-only here.",
  deployments:
    "This model was created on a gateway, which decides where it runs. It can't be deployed or undeployed here.",
  endpoints:
    "Model endpoints are managed by the gateway that created this model and are read-only here.",
  edit: "This model was created on a gateway. Its targets, endpoints, policies and deployments are managed there; only the description can be edited here.",
  deleteHint: "Remove it from the gateway that created it first.",
} as const;

/**
 * True for a Model a gateway created and pushed here: only its description and API keys change
 * here.
 */
export const isGatewayManaged = (model: ModelDocument): boolean => Boolean(model.status?.readOnly);

/** The service refuses to delete an import while a gateway still runs it. */
export const importDeleteBlocked = (model: ModelDocument): boolean =>
  isGatewayManaged(model) &&
  placementViews(model.status).some((v) => v.serving || v.inFlight);
