/**
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

import type { GetSettingsPathParams, Settings } from "@agent-management-platform/types";
import { encodeRequired, httpGET, SERVICE_BASE } from "../utils";

/** The platform's settings: the static options the console builds its forms from. */
export async function getSettings(
  params: GetSettingsPathParams,
  getToken?: () => Promise<string>,
): Promise<Settings> {
  const org = encodeRequired(params.orgName, "orgName");
  const token = getToken ? await getToken() : undefined;
  const res = await httpGET(`${SERVICE_BASE}/orgs/${org}/settings`, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}
