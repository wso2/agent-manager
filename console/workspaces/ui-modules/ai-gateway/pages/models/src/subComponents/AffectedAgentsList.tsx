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

import { Box, Link, Typography } from "@wso2/oxygen-ui";
import { Link as RouterLink, useParams } from "react-router-dom";
import type { AffectedBinding } from "@agent-management-platform/types";
import { agentConfigurePath } from "../utils/paths";

export interface AffectedAgentsListProps {
  bindings: AffectedBinding[];
  /** Adds what changes for each agent, e.g. its new URL. */
  describe?: (binding: AffectedBinding) => string | undefined;
}

/** Agents a change would break, each linking to the agent's configuration page. */
export function AffectedAgentsList({ bindings, describe }: AffectedAgentsListProps) {
  const { orgId = "" } = useParams<{ orgId: string }>();
  return (
    <Box component="ul" sx={{ m: 0, pl: 2.5 }}>
      {bindings.map((b) => {
        const change = describe?.(b);
        return (
          <Box
            component="li"
            key={`${b.projectName}/${b.agentName}/${b.configurationName}/${b.endpoint}`}
            sx={{ py: 0.25 }}
          >
            <Typography variant="body2" component="span">
              <Link
                component={RouterLink}
                to={agentConfigurePath(orgId, b.projectName, b.agentName)}
              >
                {b.agentName}
              </Link>
              {` · project ${b.projectName} · configuration ${b.configurationName}`}
              {b.endpoint ? ` · endpoint ${b.endpoint}` : ""}
            </Typography>
            {change && (
              <Typography variant="caption" color="text.secondary" component="div">
                {change}
              </Typography>
            )}
          </Box>
        );
      })}
    </Box>
  );
}
