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

import { useQueryClient } from "@tanstack/react-query";
import { useAuthHooks } from "@agent-management-platform/auth";
import type {
  JudgeConnectionRequest,
  JudgeConnectionResponse,
} from "@agent-management-platform/types";
import { useApiMutation, useApiQuery } from "../../shared/react-query-notifications";
import { useUIModulePresent } from "../../shared/useUIModulePresent";
import { getJudgeConnection, setJudgeConnection } from "../apis/judge";

/** The organization's judge connection, or null when none is set; enabled only for admins. */
export function useJudgeConnection(orgName: string | undefined, enabled = true) {
  const { getToken } = useAuthHooks();
  const present = useUIModulePresent("ai-observability");
  return useApiQuery<JudgeConnectionResponse | null>({
    // The API reads the organization from the token; the key keeps each one's cache apart.
    queryKey: ["judge-connection", orgName],
    queryFn: () => getJudgeConnection(getToken),
    enabled: present && enabled && !!orgName,
  });
}

export function useSetJudgeConnection() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<JudgeConnectionResponse, unknown, JudgeConnectionRequest>({
    action: { verb: 'update', target: 'judge connection' },
    // The judge connection drawer shows a failed save in place.
    showError: false,
    mutationFn: (body) => setJudgeConnection(body, getToken),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["judge-connection"] });
    },
  });
}
