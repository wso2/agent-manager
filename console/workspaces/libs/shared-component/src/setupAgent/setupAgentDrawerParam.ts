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

import { useSearchParams } from "react-router-dom";

/**
 * The search param that opens acp-core's Set up agent drawer on an external agent's
 * overview (`?setup=true`): its API key, then the steps modules contribute.
 */
export const SETUP_AGENT_SEARCH_PARAM = "setup";

/** Opens and closes the Set up agent drawer, keeping the rest of the URL. */
export function useSetupAgentDrawer() {
  const [searchParams, setSearchParams] = useSearchParams();
  const setOpen = (open: boolean) =>
    setSearchParams(
      (prev) => {
        const next = new URLSearchParams(prev);
        if (open) next.set(SETUP_AGENT_SEARCH_PARAM, "true");
        else next.delete(SETUP_AGENT_SEARCH_PARAM);
        return next;
      },
      { replace: true },
    );
  return {
    isOpen: searchParams.get(SETUP_AGENT_SEARCH_PARAM) === "true",
    open: () => setOpen(true),
    close: () => setOpen(false),
  };
}
