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

import { Box, Skeleton } from "@wso2/oxygen-ui";
import { useParams } from "react-router-dom";
import {
  EnvironmentCard,
  useOrgEnvironmentsState,
  useSetupAgentDrawer,
  UppercaseCaptionLabel,
} from "@agent-management-platform/shared-component";
import { SetupAgentDrawer } from "./SetupAgentDrawer";
import {
  NoDataFound,
  useExternalComponentModulesByMountPoint,
} from "@agent-management-platform/views";
import { PLUGIN_MOUNT_POINTS } from "@agent-management-platform/types";
import { EnvironmentSectionsContent } from "./EnvironmentSectionsContent";
import { EnvironmentTabsBar } from "./EnvironmentTabsBar";
import { useSelectedEnvironmentParam } from "./useSelectedEnvironmentParam";

export const ExternalAgentOverview = () => {
  const { agentId, orgId, projectId } = useParams();
  // Opened by modules' overview actions, such as observability's "Configure instrumentation".
  const setupDrawer = useSetupAgentDrawer();
  // The drawer is only the key without the steps a module adds for using it, such as
  // observability's; with none active, it is left out, even after registration.
  const hasSetupSteps =
    useExternalComponentModulesByMountPoint(PLUGIN_MOUNT_POINTS.setupAgentSteps).length > 0;

  const {
    environments: sortedEnvironmentList,
    isLoading: isEnvironmentsLoading,
  } = useOrgEnvironmentsState(orgId);
  const { selectedEnvironment, selectEnvironment } =
    useSelectedEnvironmentParam(sortedEnvironmentList);
  const selectedEnvironmentId = selectedEnvironment?.id ?? "";

  // Once loaded, a single environment doesn't need a "which environment" tab
  // strip or section label — only shown when there's more than one, or while
  // still loading (before we know how many there are).
  const showEnvironmentsHeader =
    isEnvironmentsLoading || sortedEnvironmentList.length !== 1;
  const hasMultipleEnvironments = sortedEnvironmentList.length > 1;

  return (
    <>
      <Box display="flex" flexDirection="column" gap={2}>
        {showEnvironmentsHeader && (
          <UppercaseCaptionLabel>Environments</UppercaseCaptionLabel>
        )}
        {isEnvironmentsLoading ? (
          <Box display="flex" flexDirection="column" gap={2}>
            <Skeleton variant="rounded" height={100} />
            <Skeleton variant="rounded" height={100} />
          </Box>
        ) : sortedEnvironmentList.length === 0 ? (
          <NoDataFound
            message="No environments found"
            subtitle="Environments will appear here once they are created"
          />
        ) : (
          selectedEnvironment &&
          orgId &&
          projectId &&
          agentId && (
            <EnvironmentCard
              key={selectedEnvironment.name}
              orgId={orgId}
              projectId={projectId}
              agentId={agentId}
              environment={selectedEnvironment}
              tabsHeader={
                hasMultipleEnvironments ? (
                  <EnvironmentTabsBar
                    environments={sortedEnvironmentList}
                    selectedName={selectedEnvironment.name}
                    onSelect={selectEnvironment}
                    dotColor={() => "success.main"}
                  />
                ) : undefined
              }
              hideEnvTitle={!hasMultipleEnvironments}
              bottomContent={
                <EnvironmentSectionsContent
                  orgId={orgId}
                  projectId={projectId}
                  agentId={agentId}
                  envId={selectedEnvironment.name}
                  external
                  showDivider={hasMultipleEnvironments}
                />
              }
            />
          )
        )}
      </Box>
      {hasSetupSteps && (
      <SetupAgentDrawer
        open={setupDrawer.isOpen && selectedEnvironmentId !== ""}
        onClose={setupDrawer.close}
        orgName={orgId ?? "default"}
        projName={projectId ?? "default"}
        agentName={agentId ?? ""}
        environment={selectedEnvironment?.name}
        autoGenerate
      />
      )}
    </>
  );
};
