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

import { Button } from "@wso2/oxygen-ui";
import { Activity } from "@wso2/oxygen-ui-icons-react";
import {
  type AgentOverviewActionProps,
  useSetupAgentDrawer,
} from "@agent-management-platform/shared-component";

/**
 * On an external agent's overview: opens the Set up agent drawer, which issues the
 * agent's key and shows how to send traces with it (this module's setup steps). A
 * platform-hosted agent is traced by the platform, so it gets no button.
 */
export function ConfigureInstrumentationButton({ external, variant }: AgentOverviewActionProps) {
  const setupDrawer = useSetupAgentDrawer();
  if (!external) return null;
  return (
    <Button
      variant={variant}
      size="small"
      startIcon={<Activity size={16} />}
      onClick={setupDrawer.open}
      sx={variant === "outlined" ? { borderRadius: 999 } : undefined}
    >
      Configure instrumentation
    </Button>
  );
}
