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

import { useState } from "react";
import { Box } from "@wso2/oxygen-ui";
import { Settings } from "@wso2/oxygen-ui-icons-react";
import { DrawerWrapper, DrawerHeader, DrawerContent } from "@agent-management-platform/views";
import {
  OverviewPanels,
  type SetupAgentStepsPanelProps,
} from "@agent-management-platform/shared-component";
import { PLUGIN_MOUNT_POINTS } from "@agent-management-platform/types";
import { TokenGenerationStep } from "./TokenGenerationStep";

interface SetupAgentDrawerProps {
  open: boolean;
  onClose: () => void;
  orgName: string;
  projName: string;
  agentName: string;
  environment?: string;
  // Mint a token automatically on first open (post-creation convenience). Guarded per session.
  autoGenerate?: boolean;
}

type SetupAgentStepsProps = Omit<SetupAgentDrawerProps, "open" | "onClose">;

// The drawer's steps for one agent and environment: the key, then the steps
// modules contribute for using it.
const SetupAgentSteps = ({
  orgName,
  projName,
  agentName,
  environment,
  autoGenerate = false,
}: SetupAgentStepsProps) => {
  // Kept in memory only, never in browser storage.
  const [apiKey, setApiKey] = useState<string | null>(null);

  // The key step comes first, so panels loading never remount it.
  return (
    <Box sx={{ display: "flex", flexDirection: "column", gap: 3, width: "100%" }}>
      <TokenGenerationStep
        stepNumber={1}
        orgName={orgName}
        projName={projName}
        agentName={agentName}
        environment={environment}
        onTokenGenerated={setApiKey}
        autoGenerate={autoGenerate}
      />
      <OverviewPanels<SetupAgentStepsPanelProps>
        mountPoint={PLUGIN_MOUNT_POINTS.setupAgentSteps}
        props={{ orgName, projName, agentName, environment, apiKey, firstStep: 2 }}
      />
    </Box>
  );
};

// Issues an external agent's API key, and shows the steps active modules
// contribute for using it.
export const SetupAgentDrawer = ({ open, onClose, ...steps }: SetupAgentDrawerProps) => (
  <DrawerWrapper open={open} onClose={onClose} maxWidth={700}>
    <DrawerHeader icon={<Settings size={24} />} title="Configure instrumentation" onClose={onClose} />
    <DrawerContent>
      {/* Keyed so a key generated for one agent or environment never shows for another. */}
      <SetupAgentSteps
        key={[steps.orgName, steps.projName, steps.agentName, steps.environment ?? ""].join("/")}
        {...steps}
      />
    </DrawerContent>
  </DrawerWrapper>
);
