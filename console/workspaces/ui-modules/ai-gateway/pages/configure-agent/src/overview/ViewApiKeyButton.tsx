/**
 * Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
 *
 * WSO2 LLC. licenses this file to you under the Apache License,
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

import { Box, Button } from "@wso2/oxygen-ui";
import { KeyRound } from "@wso2/oxygen-ui-icons-react";
import { useSearchParams } from "react-router-dom";
import { SETUP_SEARCH_PARAM, useAgentSetupState } from "./useAgentSetupState";

/** Opens the agent setup drawer, which the agent overview shows for `?setup=true`. */
export function ViewApiKeyButton() {
  const [, setSearchParams] = useSearchParams();
  const open = () =>
    setSearchParams(
      (prev) => {
        const next = new URLSearchParams(prev);
        next.set(SETUP_SEARCH_PARAM, "true");
        return next;
      },
      { replace: true },
    );
  return (
    <Button variant="text" size="small" startIcon={<KeyRound size={16} />} onClick={open}>
      View API key
    </Button>
  );
}

interface AgentApiKeyActionProps {
  orgId: string;
  projectId: string;
  agentId: string;
  envId: string;
  external?: boolean;
}

/**
 * Overview panel: "View API key" at the top right, above the agent's sections. Only for
 * externally hosted agents, and only once the first-run checklist is gone (the checklist
 * carries its own button in its title row), so there is one button at a time.
 */
export function AgentApiKeyAction({
  orgId, projectId, agentId, envId, external,
}: AgentApiKeyActionProps) {
  const { status } = useAgentSetupState(orgId, projectId, agentId, envId);
  if (!external || status !== "done") {
    return null;
  }
  return (
    <Box display="flex" justifyContent="flex-end" sx={{ mb: 1.5 }}>
      <ViewApiKeyButton />
    </Box>
  );
}
