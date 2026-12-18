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
import { Unplug } from "@wso2/oxygen-ui-icons-react";
import { StateNotice } from "@agent-management-platform/views";

interface PlaneUnavailableNoticeProps {
  onRetry?: () => void;
  compact?: boolean;
}

/** Shown in place of runs and scores while observability-controller doesn't answer. */
export function PlaneUnavailableNotice({ onRetry, compact }: PlaneUnavailableNoticeProps) {
  return (
    <StateNotice
      icon={Unplug}
      tone="warning"
      compact={compact}
      title="The observability data plane isn't answering"
      description="Runs and scores show again once it answers, and you can still create and edit evaluators and monitors."
      actions={
        onRetry && (
          <Button variant="contained" onClick={onRetry}>
            Try again
          </Button>
        )
      }
    />
  );
}
