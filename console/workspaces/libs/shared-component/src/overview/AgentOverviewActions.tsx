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

import { type ComponentType } from "react";
import { Stack } from "@wso2/oxygen-ui";
import { useExternalComponentModulesByMountPoint } from "@agent-management-platform/views";
import { PLUGIN_MOUNT_POINTS } from "@agent-management-platform/types";
import type { AgentOverviewActionProps } from "./panelProps";

/**
 * The buttons modules contribute at agentOverviewActions for an externally hosted
 * agent's overview headers, in a row, such as observability's Configure instrumentation.
 * Null for a platform-hosted agent, or when no module contributes one, so a header
 * can leave its actions slot out.
 */
export function useAgentOverviewActions(props: AgentOverviewActionProps) {
  const actions = useExternalComponentModulesByMountPoint(PLUGIN_MOUNT_POINTS.agentOverviewActions);
  if (!props.external || actions.length === 0) return null;
  return (
    <Stack direction="row" spacing={1} alignItems="center">
      {actions.map((action) => {
        const Action = action.component as unknown as ComponentType<AgentOverviewActionProps>;
        return <Action key={action.moduleName} {...props} />;
      })}
    </Stack>
  );
}
