/**
 * Copyright (c) 2025, Choreo Labs LLC. (https://choreolabs.com).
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

import { CreateAgentRequest, OrgProjPathParams } from "@agent-management-platform/types";
import { agentExternalIdentitySchema, ConnectAgentFormValues } from "./schema";

/** The create request for an externally hosted agent. */
export const buildAgentCreationPayload = (
  data: ConnectAgentFormValues,
  params: OrgProjPathParams,
): { params: OrgProjPathParams; body: CreateAgentRequest } => {
  const labels =
    data.labels && Object.keys(data.labels).length > 0 ? data.labels : undefined;
  return {
    params,
    body: {
      name: data.name,
      ...(data.identity ? { identity: agentExternalIdentitySchema.parse(data.identity) } : {}),
      displayName: data.displayName,
      description: data.description,
      ...(labels ? { labels } : {}),
      provisioning: {
        type: "external",
      },
      agentType: { type: "external-agent-api" },
    },
  };
};
