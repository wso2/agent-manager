/**
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs licenses this file to you under the Apache License,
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

import { Chip } from "@wso2/oxygen-ui";
import type { AgentRegistryDeploymentStatus } from "@agent-management-platform/types";
import { DEPLOYMENT_STATUS_LABELS } from "../agentRegistryFilters";

const STATUS_COLORS: Record<
  AgentRegistryDeploymentStatus,
  "default" | "success" | "warning" | "error"
> = {
  active: "success",
  suspended: "default",
  failed: "error",
  "in-progress": "warning",
  "not-deployed": "default",
};

/** The agent's deployment status in one environment. */
export function DeploymentStatusChip({ status }: { status: AgentRegistryDeploymentStatus }) {
  return (
    <Chip
      size="small"
      variant="outlined"
      color={STATUS_COLORS[status]}
      label={DEPLOYMENT_STATUS_LABELS[status]}
    />
  );
}
