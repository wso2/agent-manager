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

import React from "react";
import { ResilienceTimeoutFields } from "@agent-management-platform/shared-component";
import { Stack } from "@wso2/oxygen-ui";
import type { LLMConfigDraftState } from "./useLLMConfigDraft";

export interface ResilienceSectionProps {
  draft: LLMConfigDraftState;
  selectedEnvName: string;
}

/** The request and idle timeouts of the selected environment, as edited. */
export const ResilienceSection: React.FC<ResilienceSectionProps> = ({ draft, selectedEnvName }) => {
  const {
    resilienceByEnv,
    resilienceErrorsByEnv,
    handleResilienceTimeoutChange,
    handleResilienceTimeoutBlur,
    handleResilienceIdleTimeoutChange,
    handleResilienceIdleTimeoutBlur,
  } = draft;

  return (
    <Stack spacing={1}>
      <ResilienceTimeoutFields
        requestTimeout={resilienceByEnv[selectedEnvName]?.timeout ?? ""}
        onRequestTimeoutChange={handleResilienceTimeoutChange}
        onRequestTimeoutBlur={handleResilienceTimeoutBlur}
        requestTimeoutError={resilienceErrorsByEnv[selectedEnvName]?.timeout}
        idleTimeout={resilienceByEnv[selectedEnvName]?.idleTimeout ?? ""}
        onIdleTimeoutChange={handleResilienceIdleTimeoutChange}
        onIdleTimeoutBlur={handleResilienceIdleTimeoutBlur}
        idleTimeoutError={resilienceErrorsByEnv[selectedEnvName]?.idleTimeout}
      />
    </Stack>
  );
};
