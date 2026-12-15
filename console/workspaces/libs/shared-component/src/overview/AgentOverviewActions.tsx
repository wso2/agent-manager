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
import { Button, Stack } from "@wso2/oxygen-ui";
import { KeyRound } from "@wso2/oxygen-ui-icons-react";
import { useExternalComponentModulesByMountPoint } from "@agent-management-platform/views";
import { PLUGIN_MOUNT_POINTS } from "@agent-management-platform/types";
import { useSetupAgentDrawer } from "../setupAgent/setupAgentDrawerParam";
import type { AgentOverviewActionProps } from "./panelProps";

/**
 * Opens the Set up agent drawer, where the agent's key is issued. Shown when no
 * module contributes an action, so the key stays reachable without observability.
 */
function SetupAgentButton({ variant }: AgentOverviewActionProps) {
  const setupDrawer = useSetupAgentDrawer();
  return (
    <Button
      variant={variant}
      size="small"
      startIcon={<KeyRound size={16} />}
      onClick={setupDrawer.open}
      sx={variant === "outlined" ? { borderRadius: 999 } : undefined}
    >
      Set up agent
    </Button>
  );
}

/**
 * The buttons for an externally hosted agent's overview headers, in a row: those
 * modules contribute at agentOverviewActions, or the core Set up agent button when
 * none does. Null for a platform-hosted agent, so a header can leave its actions
 * slot out.
 */
export function useAgentOverviewActions(props: AgentOverviewActionProps) {
  const actions = useExternalComponentModulesByMountPoint(PLUGIN_MOUNT_POINTS.agentOverviewActions);
  if (!props.external) return null;
  return (
    <Stack direction="row" spacing={1} alignItems="center">
      {actions.length === 0 ? (
        <SetupAgentButton {...props} />
      ) : (
        actions.map((action) => {
          const Action = action.component as unknown as ComponentType<AgentOverviewActionProps>;
          return <Action key={action.moduleName} {...props} />;
        })
      )}
    </Stack>
  );
}
