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

import type { OrgPathParams } from "./common";
import type { KeyManagerConfiguration } from "./key-managers";

/** The platform's settings (`GET /orgs/{orgName}/settings`), as the API Portal's admin settings. */
export interface Settings {
  /** The key manager types the platform registers applications on. */
  keyManagerConfiguration: KeyManagerConfiguration[];
}

export type GetSettingsPathParams = OrgPathParams;
