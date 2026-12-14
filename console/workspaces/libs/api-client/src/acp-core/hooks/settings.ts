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

import { useAuthHooks } from "@agent-management-platform/auth";
import type { Settings } from "@agent-management-platform/types";
import { useApiQuery } from "../../shared/react-query-notifications";
import { getSettings } from "../apis/settings";

/**
 * The platform's settings. They change only with a deployment, so they are cached.
 * `silent` drops the error snackbar where they only decorate a page.
 */
export function useGetSettings({ silent = false }: { silent?: boolean } = {}) {
  const { getToken } = useAuthHooks();
  return useApiQuery<Settings>({
    queryKey: ["settings"],
    queryFn: () => getSettings(getToken),
    staleTime: 5 * 60 * 1000,
    silent,
  });
}
